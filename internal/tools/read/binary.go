package read

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"
)

// sniffLen is how much of a file binary detection looks at — the first
// chunk only (git's "first 8000 bytes" heuristic, rounded to 8 KiB), so
// the check costs one buffered peek however large the file is.
const sniffLen = 8 * 1024

// headerScanLimit bounds the image header decode. PNG and GIF carry their
// size in the first few dozen bytes; a JPEG's SOF can sit behind large
// EXIF/APPn segments, so allow more, but never decode pixel data.
const headerScanLimit = 1 << 20

// binaryNotice classifies the head of a file (peeked from r, not
// consumed) and, when the file is not text read can show, returns the
// single LLM-facing line read emits instead of content. ok=false means
// "text — take the normal line path", whose output is unchanged.
//
// Detection is deliberately conservative — a false "binary" hides a
// text file from the model, which is worse than the bytes it saves:
//   - a PNG / JPEG / GIF / WebP magic is binary (an image);
//   - a UTF-16 BOM gets its own notice: read shows UTF-8 lines only, and
//     the NUL-interleaved code units would be noise, not text;
//   - a NUL byte anywhere in the chunk is binary (no text encoding read
//     shows contains one);
//   - invalid UTF-8 counts only when http.DetectContentType also finds
//     no text (a non-text signature, or control bytes text never has),
//     so Latin-1 / GBK text stays text.
//
// Weak magics (DetectContentType maps a leading "BM" to image/bmp and
// "ID3" to audio/mpeg) never decide alone, so a valid-UTF-8 file that
// happens to start with one is still text. An empty file is text.
func binaryNotice(r *bufio.Reader, path string, size int64) (string, bool) {
	head, _ := r.Peek(sniffLen) // short read at EOF is fine: head is what exists
	if len(head) == 0 {
		return "", false
	}
	if format := imageFormat(head); format != "" {
		desc := format + " image (dimensions unreadable)"
		if w, h, ok := imageDims(format, head, r); ok {
			desc = fmt.Sprintf("%s image, %dx%d", format, w, h)
		}
		return fmt.Sprintf("%s: %s, %s — read returns text only; the pixels are not shown.", path, desc, humanSize(size)), true
	}
	if bytes.HasPrefix(head, []byte{0xFF, 0xFE}) || bytes.HasPrefix(head, []byte{0xFE, 0xFF}) {
		enc := "UTF-16LE"
		if head[0] == 0xFE {
			enc = "UTF-16BE"
		}
		return fmt.Sprintf("%s: %s text (BOM), %s — read returns UTF-8 text only; the content is not shown.", path, enc, humanSize(size)), true
	}
	ctype := http.DetectContentType(head)
	if bytes.IndexByte(head, 0) >= 0 || (!validUTF8Head(head, len(head) == sniffLen) && !strings.HasPrefix(ctype, "text/")) {
		return fmt.Sprintf("%s: binary file (%s), %s — read returns text only; the content is not shown.", path, ctype, humanSize(size)), true
	}
	return "", false
}

// imageFormat names the image whose magic opens head, or "".
func imageFormat(head []byte) string {
	switch {
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		return "PNG"
	case bytes.HasPrefix(head, []byte{0xFF, 0xD8, 0xFF}):
		return "JPEG"
	case bytes.HasPrefix(head, []byte("GIF87a")), bytes.HasPrefix(head, []byte("GIF89a")):
		return "GIF"
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		return "WebP"
	}
	return ""
}

// imageDims decodes only the header. Any failure (truncated, corrupt,
// SOF past headerScanLimit) is ok=false — never an error or a panic.
func imageDims(format string, head []byte, r io.Reader) (w, h int, ok bool) {
	if format == "WebP" {
		return webpDims(head)
	}
	var (
		cfg image.Config
		err error
	)
	lr := io.LimitReader(r, headerScanLimit)
	switch format {
	case "PNG":
		cfg, err = png.DecodeConfig(lr)
	case "JPEG":
		cfg, err = jpeg.DecodeConfig(lr)
	case "GIF":
		cfg, err = gif.DecodeConfig(lr)
	}
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, false
	}
	return cfg.Width, cfg.Height, true
}

// webpDims reads the canvas size from the first chunk of a RIFF/WEBP
// file (the stdlib has no WebP decoder): VP8X extended, VP8 lossy, or
// VP8L lossless. Layouts per the WebP container / bitstream specs.
func webpDims(b []byte) (w, h int, ok bool) {
	if len(b) < 16 {
		return 0, 0, false
	}
	need := 30
	if string(b[12:16]) == "VP8L" {
		need = 25
	}
	if len(b) < need {
		return 0, 0, false
	}
	le24 := func(p []byte) int { return int(p[0]) | int(p[1])<<8 | int(p[2])<<16 }
	switch string(b[12:16]) {
	case "VP8X": // flags(4) then canvas width-1, height-1 as 24-bit LE
		return 1 + le24(b[24:27]), 1 + le24(b[27:30]), true
	case "VP8 ": // frame tag(3), start code 9D 01 2A, then 14-bit LE dims
		if b[23] != 0x9D || b[24] != 0x01 || b[25] != 0x2A {
			return 0, 0, false
		}
		w = int(binary.LittleEndian.Uint16(b[26:28]) & 0x3FFF)
		h = int(binary.LittleEndian.Uint16(b[28:30]) & 0x3FFF)
		return w, h, w > 0 && h > 0
	case "VP8L": // signature 0x2F, then width-1 and height-1 as 14 bits each
		if b[20] != 0x2F {
			return 0, 0, false
		}
		bits := binary.LittleEndian.Uint32(b[21:25])
		return 1 + int(bits&0x3FFF), 1 + int(bits>>14&0x3FFF), true
	}
	return 0, 0, false
}

// validUTF8Head reports whether head is valid UTF-8, tolerating a rune
// the sniff window cut in half when the window was full (truncated).
func validUTF8Head(head []byte, truncated bool) bool {
	if utf8.Valid(head) {
		return true
	}
	if !truncated {
		return false
	}
	for k := 1; k < utf8.UTFMax && k < len(head); k++ {
		tail := head[len(head)-k:]
		if utf8.RuneStart(tail[0]) && !utf8.FullRune(tail) {
			return utf8.Valid(head[:len(head)-k])
		}
	}
	return false
}

// humanSize renders a byte count for the notice line (binary units).
func humanSize(n int64) string {
	const k = 1024
	switch {
	case n < k:
		return fmt.Sprintf("%d bytes", n)
	case n < k*k:
		return fmt.Sprintf("%.1f KiB", float64(n)/k)
	case n < k*k*k:
		return fmt.Sprintf("%.1f MiB", float64(n)/(k*k))
	}
	return fmt.Sprintf("%.1f GiB", float64(n)/(k*k*k))
}
