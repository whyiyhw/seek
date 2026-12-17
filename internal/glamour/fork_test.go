package glamour

import (
	"regexp"
	"strings"
	"testing"
)

// sgr matches colour codes and OSC 8 hyperlink wrappers.
var sgr = regexp.MustCompile("\x1b\\[[0-9;]*m|\x1b\\][^\a]*\a")

// Code blocks render without chroma (c_izrhl3): the code text comes
// through intact, in the style's Chroma.Text colour where the style has
// one (dark #C4C4C4, light #2A2A2A), and as plain text in no-colour
// styles. One colour across the whole block = no highlighting.
func TestCodeBlock_PlainInBaseColour(t *testing.T) {
	const md = "```go\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n```\n"
	cases := []struct {
		style  string
		colour string // SGR the code text must carry; "" = no colour
	}{
		{"dark", "\x1b[38;2;196;196;196m"},
		{"light", "\x1b[38;2;42;42;42m"},
		{"notty", ""},
		{"ascii", ""},
	}
	for _, c := range cases {
		r, err := NewTermRenderer(WithStandardStyle(c.style), WithWordWrap(80))
		if err != nil {
			t.Fatalf("%s: %v", c.style, err)
		}
		out, err := r.Render(md)
		if err != nil {
			t.Fatalf("%s: render: %v", c.style, err)
		}
		plain := sgr.ReplaceAllString(out, "")
		for _, want := range []string{"func main() {", "fmt.Println(\"hi\")", "}"} {
			if !strings.Contains(plain, want) {
				t.Errorf("%s: code line %q missing from %q", c.style, want, plain)
			}
		}
		if c.colour == "" {
			if strings.Contains(out, "\x1b[38;") {
				t.Errorf("%s: no-colour style emitted a foreground colour: %q", c.style, out)
			}
			continue
		}
		if !strings.Contains(out, c.colour+"func main() {") {
			t.Errorf("%s: code not in base colour %q: %q", c.style, c.colour, out)
		}
		// Highlighting would split the line into differently coloured
		// tokens; the keyword must not be separated from its line.
		if strings.Contains(out, "func\x1b[") {
			t.Errorf("%s: code line split into styled tokens (highlighting?): %q", c.style, out)
		}
	}
}

// Images keep their "Image: <alt> →" label — the one Format template
// the bundled styles rely on, now substituted without text/template.
func TestImageFormat_Substituted(t *testing.T) {
	r, err := NewTermRenderer(WithStandardStyle("dark"), WithWordWrap(80))
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Render("![diagram](https://example.com/d.png)\n")
	if err != nil {
		t.Fatal(err)
	}
	plain := sgr.ReplaceAllString(out, "")
	if !strings.Contains(plain, "Image: diagram") {
		t.Errorf("image label missing: %q", plain)
	}
	if strings.Contains(plain, "{{") {
		t.Errorf("template placeholder leaked: %q", plain)
	}
}

// A relative href prints root-absolute because upstream resolves it against
// an empty base; the option that could have set one never had a caller and
// is gone (c_ahdsc6). The resolver reads as dead code under a write=0 audit.
// It is not: printing the href as written would change how every relative
// link and image renders in the TUI.
func TestRelativeHref_RootAbsolute(t *testing.T) {
	const md = "[t](docs/foo.md) [up](../x)\n\n![alt](img/pic.png)\n"
	r, err := NewTermRenderer(WithStandardStyle("dark"), WithWordWrap(80))
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Render(md)
	if err != nil {
		t.Fatal(err)
	}
	plain := sgr.ReplaceAllString(out, "")
	for _, want := range []string{"t /docs/foo.md", "up /x", "/img/pic.png"} {
		if !strings.Contains(plain, want) {
			t.Errorf("%q missing from %q", want, plain)
		}
	}
}
