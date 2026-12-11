package acp

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

// fileURI builds a file:// URI for an OS path (Windows drive paths gain
// the leading slash the URI form needs).
func fileURI(p string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return "file://" + p
}

func segText(t *testing.T, cwd string, blocks ...ContentBlock) []Segment {
	t.Helper()
	return PromptParams{Prompt: blocks}.Segments(cwd)
}

func one(t *testing.T, cwd string, b ContentBlock) Segment {
	t.Helper()
	segs := segText(t, cwd, b)
	if len(segs) != 1 {
		t.Fatalf("want exactly one segment, got %+v", segs)
	}
	return segs[0]
}

// resource_link is the spec baseline: it must become a reference the
// model can act on — never silently vanish, never auto-read.
func TestSegments_ResourceLink(t *testing.T) {
	cwd := t.TempDir()
	in := filepath.Join(cwd, "src", "main.go")
	out := filepath.Join(filepath.Dir(cwd), "elsewhere", "x.go")
	cases := []struct {
		name string
		b    ContentBlock
		want string
	}{
		{"inside cwd → relative @-mention",
			ContentBlock{Type: "resource_link", URI: fileURI(in), Name: "main.go"},
			"@" + filepath.Join("src", "main.go")},
		{"selection fragment → line range",
			ContentBlock{Type: "resource_link", URI: fileURI(in) + "#L10:20", Name: "main.go"},
			"@" + filepath.Join("src", "main.go") + " (lines 10-20)"},
		{"single line",
			ContentBlock{Type: "resource_link", URI: fileURI(in) + "#L7", Name: "main.go"},
			"@" + filepath.Join("src", "main.go") + " (line 7)"},
		{"non-line fragment kept verbatim",
			ContentBlock{Type: "resource_link", URI: fileURI(in) + "#top", Name: "main.go"},
			"@" + filepath.Join("src", "main.go") + " #top"},
		{"label differing from basename is kept (title wins over name)",
			ContentBlock{Type: "resource_link", URI: fileURI(in) + "#L1:5", Name: "Handler", Title: "func Handler"},
			"@" + filepath.Join("src", "main.go") + " (lines 1-5) — func Handler"},
		{"outside cwd → absolute",
			ContentBlock{Type: "resource_link", URI: fileURI(out), Name: "x.go"},
			"@" + out},
		{"percent-encoded path decodes",
			ContentBlock{Type: "resource_link", URI: fileURI(cwd) + "/my%20file.go", Name: "my file.go"},
			"@my file.go"},
		{"non-file URI forwarded as-is",
			ContentBlock{Type: "resource_link", URI: "https://example.com/spec", Name: "spec"},
			"[@spec](https://example.com/spec)"},
		{"missing name falls back to the uri",
			ContentBlock{Type: "resource_link", URI: "zed:///agent/thread/1"},
			"[@zed:///agent/thread/1](zed:///agent/thread/1)"},
		{"missing uri → in-band note",
			ContentBlock{Type: "resource_link", Name: "ghost.go"},
			`[resource_link "ghost.go" not forwarded: missing uri]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := one(t, cwd, c.b)
			if s.Image != nil || s.Embedded {
				t.Fatalf("a link is a plain reference line, got %+v", s)
			}
			if s.Text != c.want {
				t.Fatalf("got %q, want %q", s.Text, c.want)
			}
		})
	}
	// No cwd ⇒ always absolute.
	if s := one(t, "", ContentBlock{Type: "resource_link", URI: fileURI(in), Name: "main.go"}); s.Text != "@"+in {
		t.Fatalf("no cwd: got %q", s.Text)
	}
}

// Windows file URIs carry the drive or the UNC server in places a POSIX
// reading drops: file://C:/x puts the drive in the host, file://srv/share
// is a UNC path. Dropping the host re-rooted the file at the current
// drive (CI, 2026-12-11: "file://C:/Users/…" rendered as @\Users\…).
func TestFileURIPath(t *testing.T) {
	cases := []struct {
		uri, goos, want string
	}{
		{"file:///C:/p/a.go", "windows", "C:/p/a.go"},
		{"file:///c%3A/p/a.go", "windows", "c:/p/a.go"}, // VS Code form
		{"file://C:/p/a.go", "windows", "C:/p/a.go"},
		{"file://localhost/C:/p/a.go", "windows", "C:/p/a.go"},
		{"file://srv/share/a.go", "windows", "//srv/share/a.go"},
		{"file:///p/a.go", "windows", "/p/a.go"},
		{"file:///p/a.go", "darwin", "/p/a.go"},
		{"file://localhost/p/a.go", "linux", "/p/a.go"},
		{"file:///C:/p/a.go", "linux", "/C:/p/a.go"}, // a POSIX dir named "C:"
	}
	for _, c := range cases {
		u, err := url.Parse(c.uri)
		if err != nil {
			t.Fatalf("%s: %v", c.uri, err)
		}
		if got := fileURIPath(u, c.goos); got != c.want {
			t.Errorf("fileURIPath(%s, %s) = %q, want %q", c.uri, c.goos, got, c.want)
		}
	}
	// End to end on the running OS: the host-drive form resolves against
	// cwd exactly like the canonical form.
	if runtime.GOOS == "windows" {
		cwd := t.TempDir()
		in := filepath.Join(cwd, "src", "main.go")
		for _, uri := range []string{fileURI(in), "file://" + filepath.ToSlash(in)} {
			if s := one(t, cwd, ContentBlock{Type: "resource_link", URI: uri, Name: "main.go"}); s.Text != "@"+filepath.Join("src", "main.go") {
				t.Errorf("%s → %q, want the cwd-relative @-mention", uri, s.Text)
			}
		}
	}
}

// A text resource inlines as ONE fixed, deterministic format.
func TestSegments_TextResource(t *testing.T) {
	cwd := t.TempDir()
	path := filepath.Join(cwd, "a.go")
	s := one(t, cwd, ContentBlock{Type: "resource", Resource: &ResourceContents{
		URI: fileURI(path) + "#L3:4", Text: "x := 1\ny := 2\n", MimeType: "text/x-go"}})
	want := "<context type=\"file\" path=\"a.go\" lines=\"3-4\">\nx := 1\ny := 2\n</context>"
	if !s.Embedded || s.Text != want {
		t.Fatalf("got %+v\nwant %q", s, want)
	}
	// Non-file URI names the uri instead of a path.
	s = one(t, cwd, ContentBlock{Type: "resource", Resource: &ResourceContents{URI: "zed:///rules", Text: "be terse"}})
	if s.Text != "<context type=\"resource\" uri=\"zed:///rules\">\nbe terse\n</context>" {
		t.Fatalf("non-file resource: %q", s.Text)
	}
	// Determinism: same input, same bytes (it becomes cached history).
	b := ContentBlock{Type: "resource", Resource: &ResourceContents{URI: fileURI(path), Text: "z"}}
	if one(t, cwd, b).Text != one(t, cwd, b).Text {
		t.Fatal("rendering is not deterministic")
	}
}

// Over the 32 KiB cap: cut at a line end, explicit marker with the
// read-tool offset of the first line NOT shown.
func TestSegments_TextResourceTruncated(t *testing.T) {
	cwd := t.TempDir()
	path := filepath.Join(cwd, "big.txt")
	var lines []string
	for i := 1; len(strings.Join(lines, "\n")) <= maxEmbeddedResourceBytes+100; i++ {
		lines = append(lines, fmt.Sprintf("line %05d %s", i, strings.Repeat("x", 40)))
	}
	body := strings.Join(lines, "\n")
	s := one(t, cwd, ContentBlock{Type: "resource", Resource: &ResourceContents{URI: fileURI(path), Text: body}})
	if len(s.Text) > maxEmbeddedResourceBytes+512 {
		t.Fatalf("cap not enforced: %d bytes", len(s.Text))
	}
	shown := strings.Count(s.Text, "line ")
	wantMarker := fmt.Sprintf("— read the rest with the read tool: path=%q offset=%d]\n</context>", "big.txt", shown+1)
	if !strings.Contains(s.Text, "[truncated: ") || !strings.HasSuffix(s.Text, wantMarker) {
		t.Fatalf("marker missing/wrong; tail = %q, want suffix %q", s.Text[len(s.Text)-200:], wantMarker)
	}
	if !strings.Contains(s.Text, fmt.Sprintf("of %d bytes shown", len(body))) {
		t.Fatal("marker must state the full size")
	}
	// A selection starting at L100: the offset is file-relative.
	s = one(t, cwd, ContentBlock{Type: "resource", Resource: &ResourceContents{URI: fileURI(path) + "#L100:9000", Text: body}})
	if !strings.Contains(s.Text, fmt.Sprintf("offset=%d]", 100+shown)) {
		t.Fatalf("selection offset wrong: %q", s.Text[len(s.Text)-160:])
	}
	// Non-file: no read hint (nothing to read).
	s = one(t, cwd, ContentBlock{Type: "resource", Resource: &ResourceContents{URI: "zed:///x", Text: body}})
	if !strings.Contains(s.Text, "the rest was not forwarded]") {
		t.Fatalf("non-file marker: %q", s.Text[len(s.Text)-120:])
	}
	// One giant line of multibyte runes: no split rune.
	huge := strings.Repeat("界", maxEmbeddedResourceBytes) // 3 bytes each
	s = one(t, cwd, ContentBlock{Type: "resource", Resource: &ResourceContents{URI: fileURI(path), Text: huge}})
	if !utf8.ValidString(s.Text) {
		t.Fatal("truncation split a UTF-8 sequence")
	}
}

// The per-prompt budget: many big resources degrade to references once
// 128 KiB has been inlined.
func TestSegments_EmbeddedBudget(t *testing.T) {
	cwd := t.TempDir()
	big := strings.Repeat("a\n", maxEmbeddedResourceBytes) // 64 KiB → capped to 32
	var blocks []ContentBlock
	for i := range 6 {
		blocks = append(blocks, ContentBlock{Type: "resource", Resource: &ResourceContents{
			URI: fileURI(filepath.Join(cwd, fmt.Sprintf("f%d.txt", i))), Text: big}})
	}
	segs := segText(t, cwd, blocks...)
	total := 0
	for i, s := range segs {
		total += len(s.Text)
		if i < 4 && !s.Embedded {
			t.Fatalf("segment %d should still inline: %q", i, s.Text)
		}
		if i >= 4 && (s.Embedded || !strings.Contains(s.Text, "embedded-context budget is spent")) {
			t.Fatalf("segment %d should be a reference past the budget: %q", i, s.Text)
		}
	}
	if total > maxEmbeddedTotalBytes+4096 {
		t.Fatalf("budget not enforced: %d bytes", total)
	}
}

func TestSegments_BlobAndMalformedResource(t *testing.T) {
	cwd := t.TempDir()
	pdf := filepath.Join(cwd, "r.pdf")
	s := one(t, cwd, ContentBlock{Type: "resource", Resource: &ResourceContents{URI: fileURI(pdf), Blob: "JVBERi0=", MimeType: "application/pdf"}})
	if s.Embedded || s.Text != "@r.pdf (binary application/pdf, not inlined)" {
		t.Fatalf("binary blob: %+v", s)
	}
	if strings.Contains(s.Text, "JVBERi0") {
		t.Fatal("blob bytes must not be inlined")
	}
	s = one(t, cwd, ContentBlock{Type: "resource", Resource: &ResourceContents{URI: "mem://x", Blob: "AAAA"}})
	if s.Text != "[@mem://x](mem://x) (binary, not inlined)" {
		t.Fatalf("mime-less blob: %q", s.Text)
	}
	// Image blob → the image path (same fate as an image block).
	s = one(t, cwd, ContentBlock{Type: "resource", Resource: &ResourceContents{URI: fileURI(pdf), Blob: "Zm9v", MimeType: "image/PNG"}})
	if s.Image == nil || s.Image.Data != "Zm9v" || s.Image.Type != "image" {
		t.Fatalf("image blob should route as an image: %+v", s)
	}
	// "resource" with no payload → in-band note.
	s = one(t, cwd, ContentBlock{Type: "resource"})
	if s.Text != "[resource block not forwarded: missing resource contents]" {
		t.Fatalf("payload-less resource: %q", s.Text)
	}
	// Unknown type → note naming it.
	s = one(t, cwd, ContentBlock{Type: "hologram"})
	if s.Text != `[unsupported prompt content: "hologram" block not forwarded]` {
		t.Fatalf("unknown type: %q", s.Text)
	}
}

// Wire shapes as the ACP schema (@agentclientprotocol/sdk 0.17.1
// schema.json: ResourceLink / EmbeddedResource / TextResourceContents /
// BlobResourceContents) puts them, decoded through PromptParams — and a
// malformed block fails the whole decode (the server answers -32602)
// instead of being dropped.
func TestPromptParams_ResourceWireShapes(t *testing.T) {
	raw := `{"sessionId":"s","prompt":[
		{"type":"text","text":"explain"},
		{"type":"resource_link","uri":"file:///p/a.go","name":"a.go","mimeType":"text/x-go","title":"A","description":"d","size":12,"annotations":{"priority":1},"_meta":{}},
		{"type":"resource","resource":{"uri":"file:///p/b.go","text":"package b","mimeType":"text/x-go"},"annotations":null},
		{"type":"resource","resource":{"uri":"file:///p/c.bin","blob":"AAEC","mimeType":"application/octet-stream"}}
	]}`
	var p PromptParams
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	l, r, b := p.Prompt[1], p.Prompt[2], p.Prompt[3]
	if l.URI != "file:///p/a.go" || l.Name != "a.go" || l.Title != "A" || l.MimeType != "text/x-go" {
		t.Fatalf("resource_link decode: %+v", l)
	}
	if r.Resource == nil || r.Resource.URI != "file:///p/b.go" || r.Resource.Text != "package b" {
		t.Fatalf("text resource decode: %+v", r.Resource)
	}
	if b.Resource == nil || b.Resource.Blob != "AAEC" || b.Resource.MimeType != "application/octet-stream" {
		t.Fatalf("blob resource decode: %+v", b.Resource)
	}
	for _, bad := range []string{
		`{"sessionId":"s","prompt":[{"type":"resource","resource":"oops"}]}`,
		`{"sessionId":"s","prompt":[{"type":"resource_link","uri":42,"name":"x"}]}`,
		`{"sessionId":"s","prompt":[{"type":"resource","resource":{"uri":"file:///x","text":`,
	} {
		if err := json.Unmarshal([]byte(bad), &p); err == nil {
			t.Fatalf("malformed block decoded silently: %s", bad)
		}
	}
}

// Ordering: links, embedded resources, text and images keep wire order.
func TestSegments_MixedOrder(t *testing.T) {
	cwd := t.TempDir()
	segs := segText(t, cwd,
		ContentBlock{Type: "text", Text: "explain "},
		ContentBlock{Type: "resource_link", URI: fileURI(filepath.Join(cwd, "a.go")), Name: "a.go"},
		ContentBlock{Type: "image", Data: "Zm9v", MimeType: "image/png"},
		ContentBlock{Type: "resource", Resource: &ResourceContents{URI: fileURI(filepath.Join(cwd, "b.go")), Text: "B"}},
		ContentBlock{Type: "text", Text: " please"},
	)
	kinds := make([]string, 0, len(segs))
	for _, s := range segs {
		switch {
		case s.Image != nil:
			kinds = append(kinds, "image")
		case s.Embedded:
			kinds = append(kinds, "embedded")
		default:
			kinds = append(kinds, s.Text)
		}
	}
	want := []string{"explain ", "@a.go", "image", "embedded", " please"}
	if strings.Join(kinds, "|") != strings.Join(want, "|") {
		t.Fatalf("order = %q, want %q", kinds, want)
	}
}

// The capability is on the wire under the schema's exact key.
func TestPromptCapabilities_EmbeddedContextWire(t *testing.T) {
	b, _ := json.Marshal(PromptCapabilities{Image: true, EmbeddedContext: true})
	if string(b) != `{"image":true,"embeddedContext":true}` {
		t.Fatalf("wire = %s", b)
	}
	// Output content blocks (tool-call content) keep their old bytes:
	// the new optional fields must not leak onto a plain text block.
	b, _ = json.Marshal(ContentBlock{Type: "text", Text: "hi"})
	if string(b) != `{"type":"text","text":"hi"}` {
		t.Fatalf("text block wire changed: %s", b)
	}
}
