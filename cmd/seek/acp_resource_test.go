package main

// resource_link / embedded resource blocks through buildACPPromptText
// (card c_u2urne). The renderers are unit-tested in internal/acp; these
// pin the cmd/seek half: paragraph layout, the document-router scan
// boundary, and byte-identity of text-only prompts.

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/fileroute"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

func uriOf(p string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return "file://" + p
}

// Text-only prompts must produce the exact bytes they did before
// resource support: the pre-c_u2urne join was PromptText's ("\n"
// between non-empty text blocks). Anything else would move the user
// message's bytes and, from the next turn on, the cached prefix.
func TestBuildACPPromptText_TextOnlyBytesUnchanged(t *testing.T) {
	vroute := visionRouter{assetsDir: t.TempDir()}
	for _, blocks := range [][]acp.ContentBlock{
		{{Type: "text", Text: "hi"}},
		{{Type: "text", Text: "a"}, {Type: "text", Text: "b"}},
		{{Type: "text", Text: ""}, {Type: "text", Text: "x\n"}, {Type: "text", Text: "  y"}},
		{{Type: "text", Text: "multi\nline\n\nparagraphs"}, {Type: "text", Text: "tail"}},
	} {
		p := acp.PromptParams{Prompt: blocks}
		got, imgs, files := buildACPPromptText(context.Background(), deepseek.ModelV41Flash, t.TempDir(), p, vroute, fileroute.Router{})
		if got != p.PromptText() || imgs != nil || files != nil {
			t.Fatalf("text-only bytes moved: got %q, want %q", got, p.PromptText())
		}
	}
}

// Layout: a link reads like a text block (newline-joined); an embedded
// resource is its own paragraph, like an image marker. Wire order holds
// across all four kinds.
func TestBuildACPPromptText_Resources(t *testing.T) {
	cwd := t.TempDir()
	png := base64.StdEncoding.EncodeToString([]byte("fake png bytes"))
	p := acp.PromptParams{Prompt: []acp.ContentBlock{
		{Type: "text", Text: "explain"},
		{Type: "resource_link", URI: uriOf(filepath.Join(cwd, "a.go")), Name: "a.go"},
		{Type: "resource", Resource: &acp.ResourceContents{URI: uriOf(filepath.Join(cwd, "b.go")) + "#L2:3", Text: "two\nthree\n"}},
		{Type: "image", Data: png, MimeType: "image/png"},
		{Type: "text", Text: "thanks"},
	}}
	got, parts, _ := buildACPPromptText(context.Background(), deepseek.ModelV41Flash, cwd, p,
		visionRouter{assetsDir: t.TempDir()}, fileroute.Router{})
	wantHead := "explain\n@a.go\n\n<context type=\"file\" path=\"b.go\" lines=\"2-3\">\ntwo\nthree\n</context>\n\n[image: pasted-image.png — attached natively"
	if !strings.HasPrefix(got, wantHead) {
		t.Fatalf("layout:\n got %q\nwant prefix %q", got, wantHead)
	}
	if !strings.HasSuffix(got, "]\n\nthanks") || len(parts) != 1 {
		t.Fatalf("tail/parts: %q %+v", got, parts)
	}
}

// The document router sees the user's prose and reference lines, never
// inlined file contents: a resource_link to a PDF routes (a typed path
// would too), a README that merely NAMES an existing PDF must not
// trigger an upload/attach of it.
func TestBuildACPPromptText_RouterScansLinksNotEmbedded(t *testing.T) {
	t.Setenv("SEEK_HOME", t.TempDir()) // fileroute.New writes under ~/.seek otherwise
	cwd := t.TempDir()
	doc := filepath.Join(cwd, "spec.pdf")
	if err := os.WriteFile(doc, []byte("%PDF-1.4"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Relative "@spec.pdf" stats against the process cwd — the session
	// anchor does the same chdir in production.
	old, _ := os.Getwd()
	if err := os.Chdir(cwd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
	froute := fileroute.New(nil, cwd, nil) // second-tier: store-and-attach
	vroute := visionRouter{assetsDir: t.TempDir()}

	embedded := acp.PromptParams{Prompt: []acp.ContentBlock{
		{Type: "text", Text: "summarise"},
		{Type: "resource", Resource: &acp.ResourceContents{URI: uriOf(filepath.Join(cwd, "README.md")), Text: "see " + doc + " for details"}},
	}}
	got, _, files := buildACPPromptText(context.Background(), "gpt-4o", cwd, embedded, vroute, froute)
	if len(files) != 0 || strings.Contains(got, "[file: ") {
		t.Fatalf("a PDF named inside embedded content must not route: %q %+v", got, files)
	}

	linked := acp.PromptParams{Prompt: []acp.ContentBlock{
		{Type: "text", Text: "summarise"},
		{Type: "resource_link", URI: uriOf(doc), Name: "spec.pdf"},
		{Type: "resource", Resource: &acp.ResourceContents{URI: uriOf(filepath.Join(cwd, "notes.md")), Text: "n"}},
	}}
	got, _, files = buildACPPromptText(context.Background(), "gpt-4o", cwd, linked, vroute, froute)
	if len(files) != 1 || !strings.Contains(got, "[file: spec.pdf — attached") {
		t.Fatalf("a linked PDF must route like a typed @path: %q %+v", got, files)
	}
	// The router's marker lands AFTER the whole prompt, embedded block
	// included — not spliced into the scan-only text.
	if !strings.HasPrefix(got, "summarise\n@spec.pdf\n\n<context type=\"file\" path=\"notes.md\">\nn\n</context>\n\n[file: spec.pdf") {
		t.Fatalf("marker placement: %q", got)
	}
}
