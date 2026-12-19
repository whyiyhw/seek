package read

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/whyiyhw/seek/internal/tools"
)

// collect returns a ctx carrying a sink that records every candidate.
func collect(ctx context.Context, decline string) (context.Context, func() []tools.ImageCandidate) {
	var (
		mu   sync.Mutex
		got  []tools.ImageCandidate
		sink = &tools.ImageSink{Decline: decline, Put: func(c tools.ImageCandidate) {
			mu.Lock()
			got = append(got, c)
			mu.Unlock()
		}}
	)
	return tools.WithImageSink(ctx, sink), func() []tools.ImageCandidate {
		mu.Lock()
		defer mu.Unlock()
		return append([]tools.ImageCandidate(nil), got...)
	}
}

func execRead(t *testing.T, ctx context.Context, tool Tool, path string) (string, error) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"path": path})
	return tool.Execute(ctx, raw)
}

// The sink never changes read's own output: with or without one, an image
// and a text file read back byte-identically (the c_vwxtsx notice line).
func TestReadImage_OutputUnchangedBySink(t *testing.T) {
	tool, dir := testReadTool(t)
	img := writeBytesIn(t, dir, "shot.png", encodeImage(t, "PNG", 1280, 800))
	txt := writeBytesIn(t, dir, "a.txt", []byte("hello\nworld\n"))
	for _, p := range []string{img, txt} {
		plain, err := execRead(t, context.Background(), tool, p)
		if err != nil {
			t.Fatal(err)
		}
		ctx, got := collect(context.Background(), "")
		withSink, err := execRead(t, ctx, tool, p)
		if err != nil || withSink != plain {
			t.Fatalf("%s: output changed with a sink:\n%q\n%q (%v)", p, plain, withSink, err)
		}
		if p == txt && len(got()) != 0 {
			t.Fatal("a text file must not reach the sink")
		}
	}
}

func TestReadImage_SinkGetsFittedCandidate(t *testing.T) {
	tool, dir := testReadTool(t)
	// Extension lies: a PNG named .jpg is sniffed as PNG.
	p := writeBytesIn(t, dir, "liar.jpg", encodeImage(t, "PNG", 2000, 1000))
	ctx, got := collect(context.Background(), "")
	if _, err := execRead(t, ctx, tool, p); err != nil {
		t.Fatal(err)
	}
	c := got()
	if len(c) != 1 {
		t.Fatalf("want 1 candidate, got %d", len(c))
	}
	if c[0].Path != p || c[0].Reason != "" || c[0].Ext != ".png" || c[0].Width != 1568 || c[0].Height != 784 ||
		c[0].OrigW != 2000 || c[0].OrigH != 1000 || len(c[0].Data) == 0 {
		t.Fatalf("candidate %+v", c[0])
	}
}

func TestReadImage_DeclineSkipsDecode(t *testing.T) {
	tool, dir := testReadTool(t)
	// Truncated: a decode would fail, so a Reason of exactly the decline
	// text proves the decode never ran.
	data := encodeImage(t, "PNG", 50, 50)
	p := writeBytesIn(t, dir, "x.png", data[:len(data)-10])
	ctx, got := collect(context.Background(), "the current model cannot view images")
	if _, err := execRead(t, ctx, tool, p); err != nil {
		t.Fatal(err)
	}
	if c := got(); len(c) != 1 || c[0].Reason != "the current model cannot view images" || c[0].Data != nil {
		t.Fatalf("%+v", c)
	}
}

func TestReadImage_MalformedAndOversize(t *testing.T) {
	tool, dir := testReadTool(t)
	data := encodeImage(t, "PNG", 50, 50)
	trunc := writeBytesIn(t, dir, "t.png", data[:len(data)-10])
	// A sparse 21 MiB file with a PNG magic: refused from Stat, unread.
	big := filepath.Join(dir, "big.png")
	if err := os.WriteFile(big, data[:16], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, 21<<20); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{trunc: "could not be decoded", big: "over 20 MiB"} {
		ctx, got := collect(context.Background(), "")
		out, err := execRead(t, ctx, tool, p)
		if err != nil || !strings.Contains(out, "PNG image") {
			t.Fatalf("%s: %q %v", p, out, err)
		}
		if c := got(); len(c) != 1 || !strings.Contains(c[0].Reason, want) || c[0].Data != nil {
			t.Fatalf("%s: %+v", p, c)
		}
	}
}

// The permission check runs before anything reaches the sink, on the same
// resolved path: a denied read offers no image.
func TestReadImage_DeniedReadOffersNothing(t *testing.T) {
	tool, _ := testReadTool(t)
	outside := writeBytesIn(t, t.TempDir(), "o.png", encodeImage(t, "PNG", 8, 8))
	ctx, got := collect(context.Background(), "")
	if _, err := execRead(t, ctx, tool, outside); err == nil {
		t.Skip("policy allowed an outside read; nothing to assert")
	}
	if len(got()) != 0 {
		t.Fatal("denied read reached the sink")
	}
}

func TestReadImage_SymlinkResolvesToSameFile(t *testing.T) {
	tool, dir := testReadTool(t)
	target := writeBytesIn(t, dir, "real.png", encodeImage(t, "PNG", 9, 7))
	link := filepath.Join(dir, "link.png")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	ctx, got := collect(context.Background(), "")
	if _, err := execRead(t, ctx, tool, link); err != nil {
		t.Fatal(err)
	}
	if c := got(); len(c) != 1 || c[0].Width != 9 || c[0].Height != 7 {
		t.Fatalf("%+v", c)
	}
}

func TestReadImage_CancelledDuringFit(t *testing.T) {
	tool, dir := testReadTool(t)
	p := writeBytesIn(t, dir, "x.png", encodeImage(t, "PNG", 3000, 100))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ctx, got := collect(ctx, "")
	if _, err := execRead(t, ctx, tool, p); err != nil {
		t.Fatal(err)
	}
	if c := got(); len(c) != 1 || c[0].Reason != "cancelled" {
		t.Fatalf("%+v", c)
	}
}

// A nil sink in WithImageSink clears an outer one (the subagent case).
func TestWithImageSink_NilClears(t *testing.T) {
	ctx, _ := collect(context.Background(), "")
	if tools.ImageSinkFrom(tools.WithImageSink(ctx, nil)) != nil {
		t.Fatal("nil sink must clear the outer sink")
	}
	if tools.ImageSinkFrom(context.Background()) != nil {
		t.Fatal("no sink installed")
	}
}

func TestReadImage_ConcurrentSinks(t *testing.T) {
	tool, dir := testReadTool(t)
	p := writeBytesIn(t, dir, "x.png", encodeImage(t, "PNG", 1700, 20))
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Go(func() {
			ctx, got := collect(context.Background(), "")
			if _, err := execRead(t, ctx, tool, p); err != nil {
				t.Error(err)
			}
			if c := got(); len(c) != 1 || c[0].Width != 1568 {
				t.Errorf("%+v", c)
			}
		})
	}
	wg.Wait()
}

// read-vision changes no parameter schema byte (the tools prefix of every
// request): the hash was the pre-feature schemaBytes (main efbfb9a4).
// Updated once, intentionally, when offset gained `maximum` (2026-12-19
// schema-maxima sweep — the tools prefix changes once, then re-pins).
// Updated again 2026-12-19 with the read-respect-limit fix: limit's
// description now says an explicit limit is always honored (was
// "returned whole regardless of limit").
func TestReadImage_SchemaBytesUnchanged(t *testing.T) {
	sum := sha256.Sum256(schemaBytes)
	if got := hex.EncodeToString(sum[:]); got != "17611d804fc038d824939fc4ccc8b2ff359fae8050cfd3c2029324f5f007aee4" {
		t.Fatalf("read schema bytes changed: %s", got)
	}
	if !strings.HasSuffix(description, " Images (png/jpg/gif/webp) are shown to vision-capable models.") {
		t.Fatal("the agreed description sentence (PRD §11 Q2) is missing or moved")
	}
}
