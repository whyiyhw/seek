package main

// acp_toolimage.go — read-vision on ACP tool cards (card c_a4k65o). When
// the agent views an image it read, the read call's card carries that
// image as a protocol content item, live and on session/load:
//
//	{"type":"content","content":{"type":"image","data":<base64>,"mimeType":…}}
//
// Shape checked against the SDK Paseo 0.21.1 bundles (all three zod
// generations): zToolCallContent = zContent.and({type:"content"}) with
// zContent = {content: zContentBlock}, zContentBlock ∋ zImageContent
// {data, mimeType} and zTextContent {text}. Both NESTED variants
// validate; the 2026-11 "text blocks never validate" finding was about
// seek's own flat {type:"content", text} send (docs/pitfalls
// acp-editor-headless-lanes).
//
// Ordering. ToolExecEnd fires as each call finishes, so its closing
// tool_call_update (status, rawOutput, any diff/terminal) is already on
// the wire when the batch's ToolImageAttached verdicts arrive (after
// Wait, before the batch's tool MessageStart). The image therefore rides
// its OWN later tool_call_update for that toolCallId, carrying only
// content. Clients replace a card's content wholesale when an update
// has it (Paseo mergeToolCallSnapshot, Zed update_fields) and keep it
// when an update omits it, so the image update re-sends what the card
// already showed plus the image, and nothing after it touches content.
//
// Bytes — TWO channels, each capped on its own (card c_ibzxbo). The
// model's copy is the stored asset exactly as imgfit capped it at write
// time (≤ 2 MiB raw, ~2.8 MB of base64 in a request body); nothing here
// touches it. The CARD's copy has a display budget of at most
// acpCardMaxDataBytes of base64, because this wire is line-based and a
// client that bounds one line (Paseo's createBoundedNdJsonStream) fails
// the WHOLE stream on a single oversized frame — field evidence: 37
// tool-card frames over 200 KB, largest 1157786 B, ~19 MB of base64 in
// one session. An image whose stored base64 already fits passes through
// byte-for-byte (no re-encode, no second store). A larger one is fitted
// again for display only, through the same imgfit path at decreasing
// long edges. An image that cannot be fitted at all (a WebP over the
// cap: the stdlib cannot decode it) degrades to ONE nested text item
// plus `_meta.seek.images` carrying the original dimensions, so the card
// still says what the model saw instead of going blank. The budget is
// per FRAME, not per item: an update re-sends what the card already
// carries, so a second image only gets what the first left over
// (acpCardBudget) — that is what keeps the ceiling a ceiling.

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"os"
	"slices"
	"strings"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/imgfit"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// acpCardMaxDataBytes caps the base64 payload of the image items in ONE
// tool_call_update — the whole frame, not one item, because the update
// re-sends the card's accumulated content. It is the display budget,
// never the model's: the request still carries the stored asset in
// full. 256 KiB of payload leaves room under the ~300 KB per-frame
// ceiling the client's line limit implies.
const acpCardMaxDataBytes = 256 << 10

// acpCardMinDataBytes is the smallest payload worth spending a frame's
// budget on. When less than this is left (a card that already carries an
// image), the next image degrades to a placeholder instead of squeezing
// a thumbnail nobody can read.
const acpCardMinDataBytes = 48 << 10

// acpCardEdges are the long edges the card copy is refitted at, tried in
// order until a tier's encoded payload fits its budget. 1024 first: a
// screenshot fits whole there, and only a photo needs a smaller tier.
var acpCardEdges = []int{1024, 768, 512, 320, 224}

// cardItem is one ToolCallContent item built for a card. meta is non-nil
// only when the image had to degrade to text — it is then the
// `_meta.seek.images` entry carrying what the placeholder cannot.
type cardItem struct {
	item map[string]any
	meta map[string]any
}

// acpCardItem loads one stored asset as the content item its card
// should send, fitting it into budget bytes of base64 (the room its
// frame has left after what the card already carries). The asset itself
// is never modified or re-stored.
func acpCardItem(ctx context.Context, load deepseek.ImageLoader, asset string, budget int) (cardItem, error) {
	if load == nil {
		return cardItem{}, errors.New("no image store on this lane")
	}
	url, err := load(asset)
	if err != nil {
		return cardItem{}, err
	}
	rest, ok := strings.CutPrefix(url, "data:")
	mime, data, ok2 := strings.Cut(rest, ";base64,")
	if !ok || !ok2 || mime == "" || data == "" {
		return cardItem{}, fmt.Errorf("asset %s did not load as a base64 data URL", asset)
	}
	if len(data) <= budget {
		return cardItem{item: acpImageItem(data, mime)}, nil
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return cardItem{}, fmt.Errorf("asset %s carries a bad base64 payload: %w", asset, err)
	}
	// Nothing readable fits in what is left → do not spend a frame on a
	// thumbnail: degrade like an unfittable format.
	if budget >= acpCardMinDataBytes {
		if fit, ferr := acpCardFit(ctx, raw, budget); ferr == nil {
			return cardItem{item: acpImageItem(base64.StdEncoding.EncodeToString(fit.data), fit.mime)}, nil
		} else if ctx.Err() != nil {
			return cardItem{}, ctx.Err()
		} else if !errors.Is(ferr, errNoCardFit) {
			return cardItem{}, ferr // unsupported/undecodable: no tier helps
		}
	}
	// Degrade, never drop: the card says what the model actually saw.
	w, h := acpImageDims(raw)
	return cardItem{
		item: acpTextItem(acpCardPlaceholder(w, h, len(raw))),
		meta: map[string]any{"asset": asset, "width": w, "height": h, "bytes": len(raw)},
	}, nil
}

// cardFit is the display copy of one image, ready to encode as base64.
type cardFit struct {
	data []byte
	mime string
}

// acpCardFit refits raw under budget bytes of base64 by reusing imgfit's
// fit path at decreasing long edges. Every tier starts from the source
// again, so a tier that does not fit leaves nothing half-scaled behind,
// and the result for a given input is deterministic — imgfit's own
// property. errNoCardFit means "every tier was still too big", the one
// failure a caller may answer with a placeholder instead of a note.
func acpCardFit(ctx context.Context, raw []byte, budget int) (cardFit, error) {
	for _, edge := range acpCardEdges {
		if err := ctx.Err(); err != nil {
			return cardFit{}, err
		}
		lim := imgfit.Default
		lim.MaxEdge = edge
		lim.MaxBytes = budget / 4 * 3 // what base64Len turns back into budget
		img, err := imgfit.Fit(ctx, raw, lim)
		if err != nil {
			var fe *imgfit.Error
			switch {
			case errors.As(err, &fe) && fe.TooBig:
				continue // a smaller long edge is the cure for this one
			case errors.As(err, &fe):
				// A refusal no smaller tier can cure (a WebP over the cap:
				// the stdlib has no encoder) — report "no fitting copy",
				// which the caller answers with a placeholder.
				return cardFit{}, errNoCardFit
			}
			return cardFit{}, err // ctx, or a genuinely broken store
		}
		if base64Len(len(img.Data)) <= budget {
			return cardFit{data: img.Data, mime: acpImageMime(img.Ext)}, nil
		}
	}
	return cardFit{}, errNoCardFit
}

// errNoCardFit is acpCardFit's "all tiers still oversized" verdict.
var errNoCardFit = errors.New("no card tier produced a fitting image")

// base64Len is the encoded length of n raw bytes.
func base64Len(n int) int { return (n + 2) / 3 * 4 }

// acpImageMime maps a fitted image's extension to its wire mimeType —
// the same table assets.allowedExt uses on the model side.
func acpImageMime(ext string) string {
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	}
	return "application/octet-stream"
}

// acpImageDims reads W×H from the source header: WebP through imgfit's
// own chunk parser (the stdlib cannot decode it), everything else
// through image.DecodeConfig. 0,0 when the header is unreadable.
func acpImageDims(raw []byte) (w, h int) {
	if imgfit.Sniff(raw) == "webp" {
		w, h, _ = imgfit.WebPSize(raw)
		return w, h
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

// acpCardPlaceholder is the nested text item's body: what the image was,
// and that the model did get all of it.
func acpCardPlaceholder(w, h, n int) string {
	dims := "unknown size"
	if w > 0 && h > 0 {
		dims = fmt.Sprintf("%dx%d", w, h)
	}
	return fmt.Sprintf("[image: %s · %s — too large to show on this card; the model received it in full]",
		dims, acpCardBytes(n))
}

// acpCardBytes renders a byte count the way the card reads best.
func acpCardBytes(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func acpImageItem(data, mime string) map[string]any {
	return map[string]any{
		"type":    "content",
		"content": map[string]any{"type": "image", "data": data, "mimeType": mime},
	}
}

func acpTextItem(text string) map[string]any {
	return map[string]any{
		"type":    "content",
		"content": map[string]any{"type": "text", "text": text},
	}
}

// acpToolCards remembers, for the tool batch in flight, the content list
// each card was last sent, so an image update can carry the whole list.
// Runtime rendering state only, scoped to one batch: the verdicts all
// precede the batch's tool MessageStart, which is where it is cleared.
type acpToolCards map[string][]map[string]any

// observe records a sent update's content, and clears the table once a
// batch's tool messages start (no verdict for that batch can follow).
func (c acpToolCards) observe(ev agent.Event, u acp.SessionUpdate, sent bool) {
	switch e := ev.(type) {
	case agent.ToolExecEnd:
		if !sent {
			return
		}
		if m, ok := u.Update.(map[string]any); ok {
			if content, ok := m["content"].([]map[string]any); ok {
				c[e.CallID] = content
			}
		}
	case agent.MessageStart:
		if e.Message.Role == deepseek.RoleTool {
			clear(c)
		}
	}
}

// imageUpdate turns an attached verdict into the card's image update.
// Not attached → nothing (the card keeps its text). A store that cannot
// produce the bytes is a stderr note, never a failed turn.
func (c acpToolCards) imageUpdate(ctx context.Context, sessionID string, e agent.ToolImageAttached, load deepseek.ImageLoader) (acp.SessionUpdate, bool) {
	if !e.Attached || e.Asset == "" || e.CallID == "" {
		return acp.SessionUpdate{}, false
	}
	// The update re-sends the card's whole content list, so what it already
	// carries is already spent out of this frame's budget.
	ci, err := acpCardItem(ctx, load, e.Asset, acpCardBudget(c[e.CallID]))
	if err != nil {
		fmt.Fprintf(os.Stderr, "acp: tool image %s for %s not shown on the card: %v\n", e.Asset, e.CallID, err)
		return acp.SessionUpdate{}, false
	}
	content := append(slices.Clip(c[e.CallID]), ci.item)
	c[e.CallID] = content
	var degraded []map[string]any
	if ci.meta != nil {
		degraded = append(degraded, ci.meta)
	}
	return acpToolImageUpdate(sessionID, e.CallID, content, degraded), true
}

// acpCardBudget is how much base64 payload one more image item may spend
// in a frame whose content list is already on the wire: the frame cap
// minus every image payload that list already holds.
func acpCardBudget(content []map[string]any) int {
	left := acpCardMaxDataBytes
	for _, it := range content {
		blk, ok := it["content"].(map[string]any)
		if !ok || blk["type"] != "image" {
			continue
		}
		if data, ok := blk["data"].(string); ok {
			left -= len(data)
		}
	}
	return max(left, 0)
}

// acpToolImageUpdate is the content-only update. degraded carries the
// `_meta.seek.images` entries of any image that had to become text —
// nested under "seek" like every other extension on an update's `_meta`
// (acpTerminalMeta, acp_usage.go's `seek.ctx`).
func acpToolImageUpdate(sessionID, callID string, content []map[string]any, degraded []map[string]any) acp.SessionUpdate {
	u := map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    callID,
		"content":       content,
	}
	if len(degraded) > 0 {
		u["_meta"] = map[string]any{"seek": map[string]any{"images": degraded}}
	}
	return acp.SessionUpdate{SessionID: sessionID, Update: u}
}

// acpReplayToolImages rebuilds the live image updates from one stored
// read-vision message: marker i names the call behind Images[i]
// (agent.ToolImageCallIDs), so the transcript alone pairs them. One
// update per call, in first-marker order. Images stripped by a /model
// switch → nothing; a marker/image count mismatch or a missing asset →
// a stderr note and that image is skipped.
//
// The display refit runs on context.Background(): replay happens inline
// in the session/load read loop, which the protocol makes
// non-interruptible, so there is no turn to cancel.
func acpReplayToolImages(sessionID string, m deepseek.Message, load deepseek.ImageLoader) []acp.SessionUpdate {
	if len(m.Images) == 0 {
		return nil
	}
	ids := agent.ToolImageCallIDs(m)
	if len(ids) != len(m.Images) {
		fmt.Fprintf(os.Stderr, "acp: replay: tool image message has %d markers for %d images; not shown on cards\n", len(ids), len(m.Images))
		return nil
	}
	var order []string
	byCall := map[string][]map[string]any{}
	metaByCall := map[string][]map[string]any{}
	for i, img := range m.Images {
		id := ids[i]
		if id == "" || img.Asset == "" {
			continue
		}
		ci, err := acpCardItem(context.Background(), load, img.Asset, acpCardBudget(byCall[id]))
		if err != nil {
			fmt.Fprintf(os.Stderr, "acp: replay: tool image %s for %s skipped: %v\n", img.Asset, id, err)
			continue
		}
		if _, seen := byCall[id]; !seen {
			order = append(order, id)
		}
		byCall[id] = append(byCall[id], ci.item)
		if ci.meta != nil {
			metaByCall[id] = append(metaByCall[id], ci.meta)
		}
	}
	out := make([]acp.SessionUpdate, 0, len(order))
	for _, id := range order {
		out = append(out, acpToolImageUpdate(sessionID, id, byCall[id], metaByCall[id]))
	}
	return out
}
