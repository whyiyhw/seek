package main

// c_ibzxbo — the tool card's image payload is a DISPLAY budget, capped
// independently of the model's copy. The wire is line-based (Paseo's
// createBoundedNdJsonStream, JSONL_PROVIDER_LINE_BYTES) and one oversized
// frame fails the whole stream, so a card frame must stay small no matter
// how big the screenshot was. The model's half is untouched: it still
// gets the stored asset exactly as imgfit capped it (≤ 2 MiB).

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"

	"github.com/whyiyhw/seek/internal/imgfit"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/assets"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// acpCardFrameBudget is the per-frame ceiling the card copy must respect
// (a 256 KiB payload plus envelope, comfortably under 300 KB).
const acpCardFrameBudget = 300 << 10

// noisePNG is an incompressible w×h PNG: the honest worst case for a
// screenshot re-encode, and big for a small pixel count.
func noisePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(1, 2))
	for i := range m.Pix {
		m.Pix[i] = byte(r.IntN(256))
	}
	for i := 3; i < len(m.Pix); i += 4 {
		m.Pix[i] = 255
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// soundWebP builds a RIFF/WebP whose header says w×h and whose body is
// pad filler — enough for imgfit's chunk parser and for assets.Store,
// which are all the card code walks (it cannot decode WebP at all).
func soundWebP(w, h, pad int) []byte {
	// Header: RIFF(4) size(4) WEBP(4) then the first chunk "VP8X": id(4)
	// size(4), payload flags(4) + canvas W-1(3) + H-1(3) — offsets 20..23
	// and 24..29 are exactly what imgfit.WebPSize reads.
	b := []byte("RIFF\x00\x00\x00\x00WEBPVP8X\x00\x00\x00\x00")
	le := func(n int) []byte { return []byte{byte(n), byte(n >> 8), byte(n >> 16)} }
	b = append(b, 0, 0, 0, 0) // VP8X flags (supports the extended canvas)
	b = append(b, le(w-1)...)
	b = append(b, le(h-1)...)
	b = append(b, make([]byte, pad)...)
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(b)-8))
	binary.LittleEndian.PutUint32(b[16:20], uint32(len(b)-20))
	return b
}

// storeWith loads from an assets dir the way the lane does.
func storeWith(t *testing.T, name string, data []byte) (string, deepseek.ImageLoader) {
	t.Helper()
	dir := t.TempDir()
	n, err := assets.Store(dir, name, data)
	if err != nil {
		t.Fatal(err)
	}
	return n, func(a string) (string, error) { return assets.Load(dir, a) }
}

// frameBytes renders an update the way the server puts it on the wire and
// returns its encoded length.
func frameBytes(t *testing.T, u acp.SessionUpdate) int {
	t.Helper()
	b, err := json.Marshal(struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  any    `json:"params"`
	}{"2.0", "session/update", u})
	if err != nil {
		t.Fatal(err)
	}
	return len(b)
}

// The acceptance ① case: a 2 MiB-grade image as the model sees it (run
// through imgfit exactly like the read tool does before storing), a
// ≤256 KiB base64 item on the card, and a single frame well under the
// client's line ceiling.
func TestACPCardItem_CapsTheCardCopyNotTheModelCopy(t *testing.T) {
	// A raw PNG well over 2 MiB: imgfit re-encodes it down to ≤2 MiB, so
	// the stored asset is a full-size screenshot — the worst case on the
	// wire, and the case imgfit lets through byte-for-byte.
	fitted, err := imgfit.Fit(context.Background(), noisePNG(t, 1568, 1568), imgfit.Default)
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	src := fitted.Data
	if len(src) <= 1<<20 || len(src) > 2<<20 {
		t.Fatalf("fixture is %d bytes; want the 1–2 MiB band imgfit passes through", len(src))
	}
	asset, load := storeWith(t, "big"+fitted.Ext, src)

	ci, err := acpCardItem(context.Background(), load, asset, acpCardMaxDataBytes)
	if err != nil {
		t.Fatalf("acpCardItem: %v", err)
	}
	if ci.meta != nil {
		t.Fatalf("an image over the cap must be refitted, not degraded to text: %v", ci.meta)
	}
	blk := ci.item["content"].(map[string]any)
	data := blk["data"].(string)
	if blk["type"] != "image" {
		t.Fatalf("card item = %v", blk)
	}
	if m := blk["mimeType"]; m != acpImageMime(fitted.Ext) {
		t.Fatalf("card mimeType %v, want the stored asset's %v", m, acpImageMime(fitted.Ext))
	}
	if len(data) > acpCardMaxDataBytes {
		t.Fatalf("card payload is %d bytes of base64, cap %d", len(data), acpCardMaxDataBytes)
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		t.Fatalf("card payload is not base64: %v", err)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("card payload is not a decodable image: %v", err)
	}
	b := img.Bounds()
	if b.Dx() > 1568 || b.Dy() > 1568 || b.Dx() < 200 {
		t.Fatalf("card copy is %dx%d — want a downscale of the 1568px source", b.Dx(), b.Dy())
	}

	// The model's copy is untouched: the loader still hands back the whole
	// stored asset, byte for byte.
	url, err := load(asset)
	if err != nil {
		t.Fatal(err)
	}
	if url != "data:"+acpImageMime(fitted.Ext)+";base64,"+base64.StdEncoding.EncodeToString(src) {
		t.Fatal("the model-side loader no longer returns the stored asset verbatim")
	}

	// A whole frame — content list, toolCallId and the JSON-RPC envelope.
	u := acpToolImageUpdate("s", "call_0", []map[string]any{ci.item}, nil)
	if n := frameBytes(t, u); n > acpCardFrameBudget {
		t.Fatalf("tool_call_update frame is %d bytes, budget %d", n, acpCardFrameBudget)
	}
}

// jpegOf re-encodes a PNG's pixels as JPEG at q90.
func jpegOf(t *testing.T, pngData []byte) []byte {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Every image the card shows goes through the same cap, JPEG sources too
// (imgfit re-encodes them at q90/q75 before the card tier sees them).
func TestACPCardItem_CapsAJPEG(t *testing.T) {
	src := jpegOf(t, noisePNG(t, 700, 700))
	asset, load := storeWith(t, "big.jpg", src)
	ci, err := acpCardItem(context.Background(), load, asset, acpCardMaxDataBytes)
	if err != nil {
		t.Fatalf("acpCardItem: %v", err)
	}
	blk := ci.item["content"].(map[string]any)
	if blk["type"] != "image" || len(blk["data"].(string)) > acpCardMaxDataBytes {
		t.Fatalf("JPEG card item = %v (%d bytes)", blk["type"], len(blk["data"].(string)))
	}
	if blk["mimeType"] != "image/jpeg" && blk["mimeType"] != "image/png" {
		t.Fatalf("mimeType %v", blk["mimeType"])
	}
}

// An image that already fits the budget rides as-is: no re-encode, same
// mime, same bytes the model got.
func TestACPCardItem_SmallImagePassesThrough(t *testing.T) {
	names, load := testAssets(t, "one")
	ci, err := acpCardItem(context.Background(), load, names[0], acpCardMaxDataBytes)
	if err != nil {
		t.Fatal(err)
	}
	blk := ci.item["content"].(map[string]any)
	if blk["type"] != "image" || blk["mimeType"] != "image/png" || blk["data"] != base64.StdEncoding.EncodeToString([]byte("one")) {
		t.Fatalf("pass-through item = %v", blk)
	}
}

// A WebP over the cap cannot be re-encoded with the stdlib: the card
// degrades to ONE nested text item plus `_meta.seek.images` with the
// original dimensions — never a blank card, never a stderr-only skip.
func TestACPCardItem_DegradesOversizeWebPWithMeta(t *testing.T) {
	src := soundWebP(640, 480, 300<<10)
	asset, load := storeWith(t, "big.webp", src)
	ci, err := acpCardItem(context.Background(), load, asset, acpCardMaxDataBytes)
	if err != nil {
		t.Fatalf("acpCardItem: %v", err)
	}
	if ci.meta == nil {
		t.Fatal("a WebP over the cap must degrade, not silently pass or vanish")
	}
	blk := ci.item["content"].(map[string]any)
	if ci.item["type"] != "content" || blk["type"] != "text" {
		t.Fatalf("placeholder item = %v", ci.item)
	}
	text := blk["text"].(string)
	if !strings.Contains(text, "640x480") || !strings.Contains(text, "the model received it in full") {
		t.Fatalf("placeholder %q must name the size and say the model got it", text)
	}
	if ci.meta["width"] != 640 || ci.meta["height"] != 480 || ci.meta["asset"] != asset {
		t.Fatalf("_meta.seek.images entry = %v", ci.meta)
	}

	// On the wire: the placeholder + the namespaced _meta, one frame.
	u := acpToolImageUpdate("s", "c", []map[string]any{ci.item}, []map[string]any{ci.meta})
	m := updateMap(t, u)
	meta, ok := m["_meta"].(map[string]any)
	if !ok {
		t.Fatalf("update has no _meta: %v", m)
	}
	seek := meta["seek"].(map[string]any)
	if _, ok := seek["images"]; !ok {
		t.Fatalf("_meta.seek = %v, want images", seek)
	}
	if n := frameBytes(t, u); n > acpCardFrameBudget {
		t.Fatalf("placeholder frame is %d bytes", n)
	}
}

// Cancellation: a cancelled turn's card image must not be built.
func TestACPCardItem_Cancelled(t *testing.T) {
	src := noisePNG(t, 800, 800)
	asset, load := storeWith(t, "big.png", src)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := acpCardItem(ctx, load, asset, acpCardMaxDataBytes); err == nil {
		t.Fatal("a cancelled fit produced a card item")
	}
}

// Determinism: same asset → same card bytes (a replay must match the live
// frame, and the client compares them).
func TestACPCardItem_Deterministic(t *testing.T) {
	src := noisePNG(t, 800, 800)
	asset, load := storeWith(t, "big.png", src)
	a, err := acpCardItem(context.Background(), load, asset, acpCardMaxDataBytes)
	if err != nil {
		t.Fatal(err)
	}
	b, err := acpCardItem(context.Background(), load, asset, acpCardMaxDataBytes)
	if err != nil {
		t.Fatal(err)
	}
	if aj, _ := json.Marshal(a.item); !bytes.Equal(aj, func() []byte { bj, _ := json.Marshal(b.item); return bj }()) {
		t.Fatal("the same asset produced different card bytes")
	}
}

// A card that already carries content (an edit's diff) keeps it, and the
// capped image rides after it — the whole re-sent list stays one frame.
func TestACPToolCards_CappedImageAfterDiff(t *testing.T) {
	src := noisePNG(t, 800, 800)
	asset, load := storeWith(t, "big.png", src)
	cards := acpToolCards{}
	ev := agent.ToolExecEnd{CallID: "e1", Name: "edit", Args: `{"path":"a.go","old_string":"x","new_string":"y"}`, Result: "ok"}
	u, ok := acpUpdate("s", "/p", ev, nil)
	cards.observe(ev, u, ok)
	iu, ok := cards.imageUpdate(context.Background(), "s", agent.ToolImageAttached{CallID: "e1", Asset: asset, Attached: true}, load)
	if !ok {
		t.Fatal("no image update")
	}
	content := updateMap(t, iu)["content"].([]map[string]any)
	if len(content) != 2 || content[0]["type"] != "diff" {
		t.Fatalf("content = %v, want the diff then the image", content)
	}
	if n := frameBytes(t, iu); n > acpCardFrameBudget {
		t.Fatalf("frame with a diff + image is %d bytes", n)
	}
}

// The update re-sends everything the card already shows, so a SECOND
// image does not get a fresh budget: the accumulated frame stays under
// the same ceiling, and the second one degrades when nothing readable
// fits in what is left.
func TestACPToolCards_SecondImageShrinksTheBudget(t *testing.T) {
	dir := t.TempDir()
	a1, err := assets.Store(dir, "big.png", noisePNG(t, 800, 800))
	if err != nil {
		t.Fatal(err)
	}
	src2 := noisePNG(t, 796, 800)
	a2, err := assets.Store(dir, "big2.png", src2)
	if err != nil {
		t.Fatal(err)
	}
	load := func(a string) (string, error) { return assets.Load(dir, a) }
	if len(base64.StdEncoding.EncodeToString(src2)) <= acpCardMinDataBytes {
		t.Fatalf("fixture %d bytes is too small to exercise the squeeze", len(src2))
	}
	cards := acpToolCards{}
	for _, asset := range []string{a1, a2} {
		u, ok := cards.imageUpdate(context.Background(), "s", agent.ToolImageAttached{CallID: "r1", Asset: asset, Attached: true}, load)
		if !ok {
			t.Fatalf("no image update for %s", asset)
		}
		if n := frameBytes(t, u); n > acpCardFrameBudget {
			t.Fatalf("accumulated frame is %d bytes after %s, budget %d", n, asset, acpCardFrameBudget)
		}
	}
	// Both items are present; the second is either a shrunk image or a
	// placeholder — never a full-size second payload.
	content := cards["r1"]
	if len(content) != 2 {
		t.Fatalf("card content = %d items, want 2", len(content))
	}
	blk := content[1]["content"].(map[string]any)
	if blk["type"] == "image" {
		if len(blk["data"].(string)) > acpCardMaxDataBytes {
			t.Fatalf("second image is %d bytes of base64", len(blk["data"].(string)))
		}
	}
}

// acpCardBudget is the room one more image gets on a card that already
// carries some.
func TestACPCardBudget(t *testing.T) {
	if got := acpCardBudget(nil); got != acpCardMaxDataBytes {
		t.Fatalf("empty card budget = %d, want the full cap", got)
	}
	content := []map[string]any{
		{"type": "diff", "path": "a.go"},
		acpImageItem("AAAA", "image/png"),
		acpTextItem("note"),
	}
	if got := acpCardBudget(content); got != acpCardMaxDataBytes-4 {
		t.Fatalf("budget with one 4-byte image = %d", got)
	}
	big := []map[string]any{acpImageItem(strings.Repeat("x", acpCardMaxDataBytes+10), "image/png")}
	if got := acpCardBudget(big); got != 0 {
		t.Fatalf("overfull card budget = %d, want 0 (never negative)", got)
	}
}
