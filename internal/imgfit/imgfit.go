// Package imgfit makes an image file fit to be shown to a vision model:
// magic-byte sniffing, a header-only size gate, a deterministic box
// downscale and re-encoding under a byte cap (docs/prd/feature-read-vision.md
// §7). Stdlib only, pure functions — the read tool decides when to call it,
// pkg/agent decides whether the result is attached.
//
// Every limit is applied here, at write time, before an image can enter
// history: an image that does not fit never reaches the transcript, so no
// send-time filter is ever needed (AGENTS.md prefix-cache rules).
package imgfit

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
)

// Limits bounds one fit. Default is the shipped set (PRD §11 Q3).
type Limits struct {
	MaxFileBytes int64 // source size gate, checked before any decode
	MaxPixels    int64 // header-declared W*H gate (decompression bombs)
	MaxEdge      int   // long edge after the fit
	MaxBytes     int   // encoded result cap
}

// Default: 20 MiB source, 40 MP, 1568 px long edge, 2 MiB result.
var Default = Limits{MaxFileBytes: 20 << 20, MaxPixels: 40_000_000, MaxEdge: 1568, MaxBytes: 2 << 20}

// Image is a fitted image ready to store as an asset.
type Image struct {
	Data          []byte
	Ext           string // ".png" / ".jpg" / ".webp"
	Width, Height int    // after the fit
	OrigW, OrigH  int    // as declared by the source header
}

// Error is a fit refusal; Reason is English and LLM-visible. TooBig marks
// the one refusal that a smaller MaxEdge can cure ("still over N after
// re-encoding"), which is what FitTiered retries on.
type Error struct {
	Reason string
	TooBig bool
}

func (e *Error) Error() string { return e.Reason }

func refuse(format string, a ...any) error { return &Error{Reason: fmt.Sprintf(format, a...)} }

// Sniff names the image format whose magic opens head: "png", "jpeg",
// "gif", "webp", or "" (the file extension never counts).
func Sniff(head []byte) string {
	switch {
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		return "png"
	case bytes.HasPrefix(head, []byte{0xFF, 0xD8, 0xFF}):
		return "jpeg"
	case bytes.HasPrefix(head, []byte("GIF87a")), bytes.HasPrefix(head, []byte("GIF89a")):
		return "gif"
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		return "webp"
	}
	return ""
}

// WebPSize reads the canvas size from the first chunk of a RIFF/WEBP
// file (the stdlib has no WebP decoder): VP8X extended, VP8 lossy or
// VP8L lossless, per the WebP container / bitstream specs.
func WebPSize(b []byte) (w, h int, ok bool) {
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

// Fit validates data and returns it in a form a vision model can take.
// PNG/JPEG that already fit pass through byte-for-byte (after a full
// decode proves them sound — a corrupt image in history would fail
// every later request); larger ones are box-downscaled and re-encoded
// (PNG stays PNG unless that exceeds MaxBytes, then JPEG q=85; JPEG
// re-encodes at q=90). GIF keeps its first frame, as PNG. WebP cannot
// be decoded with the stdlib: it passes through when its RIFF header is
// sound and it is under MaxBytes, else it is refused. Same input, same
// bytes out.
func Fit(ctx context.Context, data []byte, lim Limits) (Image, error) {
	if int64(len(data)) > lim.MaxFileBytes {
		return Image{}, refuse("image file over %d MiB", lim.MaxFileBytes>>20)
	}
	format := Sniff(data)
	if format == "" {
		return Image{}, refuse("unsupported image format")
	}
	if format == "webp" {
		w, h, ok := WebPSize(data)
		riffLen := int(binary.LittleEndian.Uint32(data[4:8])) + 8
		switch {
		case !ok || riffLen > len(data):
			return Image{}, refuse("WebP image is truncated or corrupt")
		case len(data) > lim.MaxBytes:
			return Image{}, refuse("WebP image over %d MiB (WebP cannot be downscaled here)", lim.MaxBytes>>20)
		}
		return Image{Data: data, Ext: ".webp", Width: w, Height: h, OrigW: w, OrigH: h}, nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return Image{}, refuse("image header unreadable")
	}
	if int64(cfg.Width)*int64(cfg.Height) > lim.MaxPixels {
		return Image{}, refuse("image too large to decode (%dx%d is over %d MP)", cfg.Width, cfg.Height, lim.MaxPixels/1_000_000)
	}
	if err := ctx.Err(); err != nil {
		return Image{}, err
	}
	var src image.Image
	switch format {
	case "png":
		src, err = png.Decode(bytes.NewReader(data))
	case "jpeg":
		src, err = jpeg.Decode(bytes.NewReader(data))
	case "gif":
		src, err = gif.Decode(bytes.NewReader(data)) // first frame
	}
	if err != nil {
		return Image{}, refuse("image could not be decoded: %v", err)
	}
	if err := ctx.Err(); err != nil {
		return Image{}, err
	}
	out := Image{OrigW: cfg.Width, OrigH: cfg.Height, Width: cfg.Width, Height: cfg.Height}
	resize := max(cfg.Width, cfg.Height) > lim.MaxEdge
	if !resize && format != "gif" && len(data) <= lim.MaxBytes {
		out.Data, out.Ext = data, map[string]string{"png": ".png", "jpeg": ".jpg"}[format]
		return out, nil
	}
	if resize {
		out.Width, out.Height = scaled(cfg.Width, cfg.Height, lim.MaxEdge)
		if src, err = boxDownscale(ctx, src, out.Width, out.Height); err != nil {
			return Image{}, err
		}
	}
	var buf bytes.Buffer
	if format != "jpeg" {
		if err := png.Encode(&buf, src); err == nil && buf.Len() <= lim.MaxBytes {
			out.Data, out.Ext = buf.Bytes(), ".png"
			return out, nil
		}
	}
	qualities := []int{85, 75} // PNG too big: fall back to JPEG (PRD §7)
	if format == "jpeg" {
		qualities = []int{90, 75}
	}
	for _, q := range qualities {
		buf.Reset()
		if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: q}); err != nil {
			return Image{}, refuse("image could not be re-encoded: %v", err)
		}
		if buf.Len() <= lim.MaxBytes {
			out.Data, out.Ext = buf.Bytes(), ".jpg"
			return out, nil
		}
	}
	return Image{}, &Error{Reason: fmt.Sprintf("image still over %d MiB after re-encoding", lim.MaxBytes>>20), TooBig: true}
}

// scaled shrinks w×h so the long edge is edge, keeping the aspect ratio
// (rounded, never below 1 px).
func scaled(w, h, edge int) (int, int) {
	if w >= h {
		return edge, max(1, (h*edge+w/2)/w)
	}
	return max(1, (w*edge+h/2)/h), edge
}

// boxDownscale averages every source pixel into the destination pixel
// whose box covers it (area average over integer box bounds), in
// premultiplied 16-bit space. The stdlib has no scaler; this one is
// O(source pixels) and deterministic. ctx is checked every 64 rows.
func boxDownscale(ctx context.Context, src image.Image, dw, dh int) (image.Image, error) {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	at := pixelReader(src)
	for dy := 0; dy < dh; dy++ {
		if dy%64 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		y0, y1 := dy*sh/dh, max((dy+1)*sh/dh, dy*sh/dh+1)
		for dx := 0; dx < dw; dx++ {
			x0, x1 := dx*sw/dw, max((dx+1)*sw/dw, dx*sw/dw+1)
			var r, g, bl, a, n uint64
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					pr, pg, pb, pa := at(b.Min.X+x, b.Min.Y+y)
					r, g, bl, a, n = r+uint64(pr), g+uint64(pg), bl+uint64(pb), a+uint64(pa), n+1
				}
			}
			i := dst.PixOffset(dx, dy)
			dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] =
				uint8(r/n>>8), uint8(g/n>>8), uint8(bl/n>>8), uint8(a/n>>8)
		}
	}
	return dst, nil
}

// pixelReader returns premultiplied 16-bit RGBA for (x, y): a direct
// Pix read for the two layouts PNG screenshots decode to, the generic
// color path otherwise.
func pixelReader(src image.Image) func(x, y int) (r, g, b, a uint32) {
	switch m := src.(type) {
	case *image.RGBA:
		return func(x, y int) (uint32, uint32, uint32, uint32) {
			p := m.Pix[m.PixOffset(x, y):]
			return uint32(p[0]) * 0x101, uint32(p[1]) * 0x101, uint32(p[2]) * 0x101, uint32(p[3]) * 0x101
		}
	case *image.NRGBA:
		return func(x, y int) (uint32, uint32, uint32, uint32) {
			p := m.Pix[m.PixOffset(x, y):]
			return color.NRGBA{R: p[0], G: p[1], B: p[2], A: p[3]}.RGBA()
		}
	}
	return func(x, y int) (uint32, uint32, uint32, uint32) { return src.At(x, y).RGBA() }
}
