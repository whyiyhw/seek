package imgfit

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"strings"
	"testing"
)

func solid(w, h int, c color.Color) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.Set(x, y, c)
		}
	}
	return m
}

func noise(w, h int) *image.NRGBA {
	r := rand.New(rand.NewPCG(1, 2))
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = byte(r.IntN(256))
	}
	for i := 3; i < len(m.Pix); i += 4 {
		m.Pix[i] = 255
	}
	return m
}

func encPNG(t *testing.T, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func encJPEG(t *testing.T, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func webp(chunk string, payload []byte, extra int) []byte {
	b := []byte("RIFF\x00\x00\x00\x00WEBP" + chunk + "\x00\x00\x00\x00")
	b = append(b, payload...)
	b = append(b, make([]byte, extra)...)
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(b)-8))
	return b
}

// 640x480 lossy WebP frame header.
var vp8 = []byte{0, 0, 0, 0x9D, 0x01, 0x2A, 0x80, 0x02, 0xE0, 0x01}

func reason(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Reason
	}
	return ""
}

func TestSniff(t *testing.T) {
	for in, want := range map[string]string{
		"\x89PNG\r\n\x1a\nrest": "png", "\xFF\xD8\xFF\xE0": "jpeg", "GIF89a..": "gif", "GIF87a..": "gif",
		"RIFF\x00\x00\x00\x00WEBPVP8 ": "webp", "BM....": "", "": "", "RIFF\x00\x00\x00\x00AVI ": "",
	} {
		if got := Sniff([]byte(in)); got != want {
			t.Errorf("Sniff(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFit_SmallPNGPassesThroughByteForByte(t *testing.T) {
	data := encPNG(t, solid(40, 30, color.NRGBA{R: 255, A: 255}))
	img, err := Fit(context.Background(), data, Default)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(img.Data, data) || img.Ext != ".png" || img.Width != 40 || img.Height != 30 || img.OrigW != 40 {
		t.Fatalf("got %+v", img)
	}
	jp := encJPEG(t, solid(10, 10, color.White))
	if img, err := Fit(context.Background(), jp, Default); err != nil || img.Ext != ".jpg" || !bytes.Equal(img.Data, jp) {
		t.Fatalf("jpeg pass-through: %+v %v", img.Ext, err)
	}
}

func TestFit_DownscaleKeepsAspectAndIsDeterministic(t *testing.T) {
	lim := Default
	lim.MaxEdge = 100
	data := encPNG(t, solid(400, 250, color.NRGBA{B: 255, A: 255}))
	a, err := Fit(context.Background(), data, lim)
	if err != nil {
		t.Fatal(err)
	}
	if a.Width != 100 || a.Height != 63 || a.OrigW != 400 || a.OrigH != 250 || a.Ext != ".png" {
		t.Fatalf("dims %dx%d from %dx%d ext %s", a.Width, a.Height, a.OrigW, a.OrigH, a.Ext)
	}
	got, err := png.Decode(bytes.NewReader(a.Data))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, b, _ := got.At(50, 30).RGBA(); r != 0 || g != 0 || b != 0xFFFF {
		t.Fatalf("box average changed a solid colour: %v %v %v", r, g, b)
	}
	for i := 0; i < 3; i++ {
		b, _ := Fit(context.Background(), data, lim)
		if !bytes.Equal(a.Data, b.Data) {
			t.Fatal("same input produced different bytes")
		}
	}
	// Portrait: the long edge is the height.
	p, err := Fit(context.Background(), encPNG(t, solid(30, 300, color.Black)), lim)
	if err != nil || p.Width != 10 || p.Height != 100 {
		t.Fatalf("portrait: %dx%d %v", p.Width, p.Height, err)
	}
}

func TestFit_PNGOverCapFallsBackToJPEG(t *testing.T) {
	lim := Default
	lim.MaxBytes = 60 << 10
	data := encPNG(t, noise(300, 300)) // ~270 KB of incompressible PNG
	img, err := Fit(context.Background(), data, lim)
	if err != nil {
		t.Fatal(err)
	}
	if img.Ext != ".jpg" || len(img.Data) > lim.MaxBytes || img.Width != 300 {
		t.Fatalf("ext %s, %d bytes, %dx%d", img.Ext, len(img.Data), img.Width, img.Height)
	}
	lim.MaxBytes = 2 << 10
	_, err = Fit(context.Background(), data, lim)
	var fe *Error
	if !errors.As(err, &fe) || !strings.Contains(fe.Reason, "after re-encoding") {
		t.Fatalf("hopeless image: %v", err)
	}
	// TooBig marks exactly the refusal a smaller long edge can cure, which
	// is what the ACP card lane retries on (acp_toolimage.go).
	if !fe.TooBig {
		t.Fatalf("over-cap refusal is not flagged TooBig: %+v", fe)
	}
}

func TestFit_GIFFirstFrameBecomesPNG(t *testing.T) {
	pal := color.Palette{color.Black, color.NRGBA{G: 255, A: 255}}
	f1 := image.NewPaletted(image.Rect(0, 0, 8, 8), pal)
	f2 := image.NewPaletted(image.Rect(0, 0, 8, 8), pal)
	for i := range f1.Pix {
		f1.Pix[i] = 1
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, &gif.GIF{Image: []*image.Paletted{f1, f2}, Delay: []int{0, 0}}); err != nil {
		t.Fatal(err)
	}
	img, err := Fit(context.Background(), b.Bytes(), Default)
	if err != nil || img.Ext != ".png" {
		t.Fatalf("%+v %v", img.Ext, err)
	}
	m, _ := png.Decode(bytes.NewReader(img.Data))
	if _, g, _, _ := m.At(3, 3).RGBA(); g != 0xFFFF {
		t.Fatal("not the first frame")
	}
}

func TestFit_MalformedInputs(t *testing.T) {
	good := encPNG(t, solid(20, 20, color.White))
	// A header claiming 60000x60000: rejected from the header alone.
	bomb := append([]byte{}, good...)
	binary.BigEndian.PutUint32(bomb[16:20], 60000)
	binary.BigEndian.PutUint32(bomb[20:24], 60000)
	binary.BigEndian.PutUint32(bomb[29:33], crc32.ChecksumIEEE(bomb[12:29]))
	cases := map[string]struct {
		data []byte
		want string
	}{
		"empty":          {nil, "unsupported image format"},
		"text":           {[]byte("hello"), "unsupported image format"},
		"truncated png":  {good[:len(good)/2], "could not be decoded"},
		"header only":    {good[:20], "header unreadable"},
		"bomb":           {bomb, "too large to decode"},
		"webp truncated": {webp("VP8 ", vp8, 64)[:40], "truncated or corrupt"},
		"webp no frame":  {webp("ZZZZ", vp8, 64), "truncated or corrupt"},
		"bmp":            {[]byte("BM\x00\x00\x00\x00"), "unsupported image format"},
	}
	for name, tc := range cases {
		_, err := Fit(context.Background(), tc.data, Default)
		if !strings.Contains(reason(err), tc.want) {
			t.Errorf("%s: err %v, want reason containing %q", name, err, tc.want)
		}
	}
	lim := Default
	lim.MaxFileBytes = 10
	if _, err := Fit(context.Background(), good, lim); !strings.Contains(reason(err), "over") {
		t.Errorf("file cap: %v", err)
	}
}

func TestFit_WebP(t *testing.T) {
	data := webp("VP8 ", vp8, 64)
	img, err := Fit(context.Background(), data, Default)
	if err != nil || img.Ext != ".webp" || img.Width != 640 || img.Height != 480 || !bytes.Equal(img.Data, data) {
		t.Fatalf("%+v %v", img.Ext, err)
	}
	lim := Default
	lim.MaxBytes = 32
	if _, err := Fit(context.Background(), data, lim); !strings.Contains(reason(err), "cannot be downscaled") {
		t.Fatalf("big webp: %v", err)
	}
}

func TestFit_Cancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	lim := Default
	lim.MaxEdge = 10
	if _, err := Fit(ctx, encPNG(t, solid(100, 100, color.White)), lim); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

// Malformed WebP headers of every length must not panic the parser.
func TestWebPSize_NoPanicOnAnyPrefix(t *testing.T) {
	full := webp("VP8 ", vp8, 64)
	for _, chunk := range []string{"VP8X", "VP8 ", "VP8L", "ZZZZ"} {
		b := append([]byte{}, full...)
		copy(b[12:16], chunk)
		for n := 0; n <= len(b); n++ {
			WebPSize(b[:n])
			if n >= 12 {
				_, _ = Fit(context.Background(), b[:n], Default)
			}
		}
	}
}

func TestBoxDownscale_GenericPathMatchesFastPath(t *testing.T) {
	src := noise(37, 23)
	gray := image.NewGray(src.Bounds())
	for y := 0; y < 23; y++ {
		for x := 0; x < 37; x++ {
			gray.Set(x, y, src.At(x, y))
		}
	}
	a, err := boxDownscale(context.Background(), gray, 9, 5)
	if err != nil || a.Bounds().Dx() != 9 || a.Bounds().Dy() != 5 {
		t.Fatalf("%v %v", a, err)
	}
}
