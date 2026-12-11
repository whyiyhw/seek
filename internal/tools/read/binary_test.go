package read

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/whyiyhw/seek/internal/fsobserve"
)

func writeBytesIn(t *testing.T, dir, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func readArgs(t *testing.T, tool Tool, args map[string]any) string {
	t.Helper()
	raw, _ := json.Marshal(args)
	out, err := tool.Execute(context.Background(), raw)
	if err != nil {
		t.Fatalf("read %v: %v", args, err)
	}
	return out
}

func encodeImage(t *testing.T, format string, w, h int) []byte {
	t.Helper()
	img := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.Black, color.White})
	var buf bytes.Buffer
	var err error
	switch format {
	case "PNG":
		err = png.Encode(&buf, img)
	case "JPEG":
		err = jpeg.Encode(&buf, img, nil)
	case "GIF":
		err = gif.Encode(&buf, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The full notice line is a contract the model reads: pin it exactly.
func TestRead_ImageNotice(t *testing.T) {
	tool, dir := testReadTool(t)
	for _, tc := range []struct {
		format, name string
		w, h         int
	}{
		{"PNG", "x.png", 1280, 800},
		{"JPEG", "x.jpg", 64, 48},
		{"GIF", "x.gif", 7, 3},
	} {
		data := encodeImage(t, tc.format, tc.w, tc.h)
		p := writeBytesIn(t, dir, tc.name, data)
		got := readArgs(t, tool, map[string]any{"path": p})
		want := p + ": " + tc.format + " image, " + strconv.Itoa(tc.w) + "x" + strconv.Itoa(tc.h) + ", " + humanSize(int64(len(data))) +
			" — read returns text only; the pixels are not shown."
		if got != want {
			t.Errorf("%s:\n got %q\nwant %q", tc.format, got, want)
		}
	}
}

// webpHeader builds the first bytes of a RIFF/WEBP file with one chunk.
func webpHeader(chunk string, payload []byte) []byte {
	b := []byte("RIFF\x00\x00\x00\x00WEBP" + chunk + "\x00\x00\x00\x00")
	b = append(b, payload...)
	return append(b, make([]byte, 64)...) // trailing body (NULs, like real data)
}

func TestRead_WebPNotice(t *testing.T) {
	tool, dir := testReadTool(t)
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		// VP8X: flags(4), canvas width-1 = 1279, height-1 = 799 (24-bit LE).
		{"vp8x.webp", webpHeader("VP8X", []byte{0, 0, 0, 0, 0xFF, 0x04, 0, 0x1F, 0x03, 0}), "WebP image, 1280x800"},
		// VP8: frame tag(3), start code, width 640, height 480 (14-bit LE).
		{"vp8.webp", webpHeader("VP8 ", []byte{0, 0, 0, 0x9D, 0x01, 0x2A, 0x80, 0x02, 0xE0, 0x01}), "WebP image, 640x480"},
		// VP8L: 0x2F, then width-1 = 99 and height-1 = 49 packed 14+14 bits.
		{"vp8l.webp", webpHeader("VP8L", vp8lDims(100, 50)), "WebP image, 100x50"},
		// Unknown first chunk: still named, no dimensions.
		{"alph.webp", webpHeader("ALPH", nil), "WebP image (dimensions unreadable)"},
		// Header cut before the dimensions.
		{"short.webp", []byte("RIFF\x00\x00\x00\x00WEBPVP8X"), "WebP image (dimensions unreadable)"},
	} {
		p := writeBytesIn(t, dir, tc.name, tc.data)
		got := readArgs(t, tool, map[string]any{"path": p})
		want := p + ": " + tc.want + ", " + humanSize(int64(len(tc.data))) + " — read returns text only; the pixels are not shown."
		if got != want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, want)
		}
	}
}

func vp8lDims(w, h int) []byte {
	bits := uint32(w-1) | uint32(h-1)<<14
	return []byte{0x2F, byte(bits), byte(bits >> 8), byte(bits >> 16), byte(bits >> 24)}
}

// A truncated or corrupt image degrades to "dimensions unreadable" — no
// error, no panic — for every format with a stdlib header decoder.
func TestRead_TruncatedImage(t *testing.T) {
	tool, dir := testReadTool(t)
	png := encodeImage(t, "PNG", 10, 10)
	cases := map[string][]byte{
		"trunc.png":   png[:12], // magic + part of IHDR length
		"corrupt.png": append(append([]byte{}, png[:8]...), "garbage-not-a-chunk"...),
		"trunc.jpg":   encodeImage(t, "JPEG", 10, 10)[:4],
		"trunc.gif":   []byte("GIF89a\x01"),
		"magic.png":   png[:8],
	}
	for name, data := range cases {
		p := writeBytesIn(t, dir, name, data)
		got := readArgs(t, tool, map[string]any{"path": p})
		if !strings.Contains(got, "image (dimensions unreadable), "+humanSize(int64(len(data)))+" — read returns text only") {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestRead_UnknownBinary(t *testing.T) {
	tool, dir := testReadTool(t)
	elf := append([]byte("\x7fELF\x02\x01\x01\x00"), bytes.Repeat([]byte{0, 1, 2, 3}, 600)...)
	gz := []byte{0x1F, 0x8B, 0x08, 0x08, 0xAA, 0xBB, 0xCC, 0xDD, 0x02, 0x03, 0xEE, 0xF1, 0x9C}
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"a.out", elf, "binary file (application/octet-stream), 2.4 KiB"},
		// No NUL in the chunk, but invalid UTF-8 plus a gzip signature.
		{"x.gz", gz, "binary file (application/x-gzip), 13 bytes"},
	} {
		p := writeBytesIn(t, dir, tc.name, tc.data)
		got := readArgs(t, tool, map[string]any{"path": p})
		want := p + ": " + tc.want + " — read returns text only; the content is not shown."
		if got != want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, want)
		}
	}
}

// UTF-16 with a BOM is reported, not dumped: read emits UTF-8 lines, and
// the code units would arrive NUL-interleaved.
func TestRead_UTF16BOM(t *testing.T) {
	tool, dir := testReadTool(t)
	le := writeBytesIn(t, dir, "le.txt", []byte("\xFF\xFEh\x00i\x00\n\x00"))
	be := writeBytesIn(t, dir, "be.txt", []byte("\xFE\xFF\x00h\x00i"))
	if got, want := readArgs(t, tool, map[string]any{"path": le}), le+": UTF-16LE text (BOM), 8 bytes — read returns UTF-8 text only; the content is not shown."; got != want {
		t.Errorf("LE:\n got %q\nwant %q", got, want)
	}
	if got := readArgs(t, tool, map[string]any{"path": be}); !strings.Contains(got, ": UTF-16BE text (BOM), 6 bytes") {
		t.Errorf("BE: %q", got)
	}
}

// offset/limit are ignored on a binary file: same single line, and an
// offset past "EOF" is not an error.
func TestRead_BinaryIgnoresOffsetLimit(t *testing.T) {
	tool, dir := testReadTool(t)
	p := writeBytesIn(t, dir, "x.png", encodeImage(t, "PNG", 3, 2))
	base := readArgs(t, tool, map[string]any{"path": p})
	for _, args := range []map[string]any{
		{"path": p, "offset": 5},
		{"path": p, "limit": 1},
		{"path": p, "offset": 9999, "limit": 200},
	} {
		if got := readArgs(t, tool, args); got != base {
			t.Errorf("%v: got %q, want %q", args, got, base)
		}
	}
	if strings.Count(base, "\n") != 0 || !strings.Contains(base, "PNG image, 3x2") {
		t.Errorf("want one line naming the image, got %q", base)
	}
}

// A binary read never vouches for the file: the write guard must see
// "elided", not "observed" — the model saw a description, not bytes.
func TestRead_BinaryNotesElided(t *testing.T) {
	tool, dir := testReadTool(t)
	s := fsobserve.New()
	tool = tool.WithObserver(s)
	p := writeBytesIn(t, dir, "x.gif", encodeImage(t, "GIF", 2, 2))
	readArgs(t, tool, map[string]any{"path": p})
	if got := s.Check(p); got != fsobserve.StatusElided {
		t.Errorf("Check after binary read = %v, want StatusElided", got)
	}
}

// Text the detector must leave alone: CJK, a UTF-8 BOM, CRLF, a sniff
// window ending mid-rune, Latin-1, and text whose first bytes match a
// weak DetectContentType magic ("BM" → image/bmp, "ID3" → audio/mpeg).
func TestRead_TextNotClassifiedBinary(t *testing.T) {
	tool, dir := testReadTool(t)
	cjkLong := strings.Repeat("a", sniffLen-1) + "中文\n" // window cuts 中 after one byte
	for name, content := range map[string]string{
		"cjk.txt":    "你好，世界\n第二行\n",
		"bom.txt":    "\xEF\xBB\xBFhello\n",
		"crlf.txt":   "a\r\nb\r\n",
		"cut.txt":    cjkLong,
		"latin1.txt": "caf\xE9 cr\xE8me\n",
		"bm.txt":     "BM notes\n",
		"id3.txt":    "ID3 tags\n",
		"ctrl.txt":   "bell\x07 and esc\x1b[0m\n",
	} {
		p := writeBytesIn(t, dir, name, []byte(content))
		got := readArgs(t, tool, map[string]any{"path": p})
		if !strings.HasPrefix(got, p+" (") || !strings.Contains(got, "     1\t") {
			t.Errorf("%s classified as binary or malformed: %q", name, got)
		}
	}
}

// The text path must be byte-for-byte what it was before binary
// detection existed. Expected strings were captured from the pre-change
// read tool (main 9a1437e3) on these fixtures.
func TestRead_TextOutputUnchanged(t *testing.T) {
	tool, dir := testReadTool(t)
	for _, tc := range []struct {
		name, content string
		args          map[string]any
		want          string // %P = path
	}{
		{"cjk.txt", "你好，世界\n第二行\n", nil,
			"%P (26 bytes, 2 lines emitted, EOF at line 2)\n     1\t你好，世界\n     2\t第二行\n"},
		{"bom.txt", "\xEF\xBB\xBFhello\nworld", nil,
			"%P (14 bytes, 2 lines emitted, EOF at line 2)\n     1\t\xEF\xBB\xBFhello\n     2\tworld\n"},
		{"crlf.txt", "alpha\r\nbeta\r\n", map[string]any{"offset": 2},
			"%P (13 bytes, from line 2, 1 lines emitted, EOF at line 2)\n     2\tbeta\n"},
		{"empty.txt", "", nil,
			"%P (0 bytes, 0 lines emitted, EOF at line 0)\n"},
	} {
		p := writeBytesIn(t, dir, tc.name, []byte(tc.content))
		args := map[string]any{"path": p}
		for k, v := range tc.args {
			args[k] = v
		}
		got := readArgs(t, tool, args)
		if want := strings.ReplaceAll(tc.want, "%P", p); got != want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, want)
		}
	}
}

// Malformed WebP headers of every length must not panic the parser.
func TestWebpDims_NoPanicOnAnyPrefix(t *testing.T) {
	full := webpHeader("VP8 ", []byte{0, 0, 0, 0x9D, 0x01, 0x2A, 0x80, 0x02, 0xE0, 0x01})
	for _, chunk := range []string{"VP8X", "VP8 ", "VP8L", "ZZZZ"} {
		b := append([]byte{}, full...)
		copy(b[12:16], chunk)
		for n := 0; n <= len(b); n++ {
			webpDims(b[:n])
		}
	}
}

// Concurrent reads of the same binary file share nothing mutable.
func TestRead_BinaryConcurrent(t *testing.T) {
	tool, dir := testReadTool(t)
	tool = tool.WithObserver(fsobserve.New())
	p := writeBytesIn(t, dir, "x.png", encodeImage(t, "PNG", 4, 4))
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, _ := json.Marshal(map[string]any{"path": p})
			if out, err := tool.Execute(context.Background(), raw); err != nil || !strings.Contains(out, "4x4") {
				t.Errorf("concurrent read: %q, %v", out, err)
			}
		}()
	}
	wg.Wait()
}

func TestHumanSize(t *testing.T) {
	for n, want := range map[int64]string{0: "0 bytes", 1023: "1023 bytes", 1024: "1.0 KiB", 46387: "45.3 KiB", 3 << 20: "3.0 MiB", 5 << 30: "5.0 GiB"} {
		if got := humanSize(n); got != want {
			t.Errorf("humanSize(%d) = %q, want %q", n, got, want)
		}
	}
}
