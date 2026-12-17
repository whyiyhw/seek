package ansi

import "testing"

// formatToken replaced text/template (c_izrhl3): {{.text}} — with the
// spacing / trim-marker variants template accepted — is substituted;
// anything else is printed verbatim instead of erroring.
func TestFormatToken_TextPlaceholder(t *testing.T) {
	cases := []struct{ format, want string }{
		{"Image: {{.text}} →", "Image: alt →"},
		{"Image: {{ .text }}", "Image: alt"},
		{"{{- .text -}}!", "alt!"},
		{"[{{.text}}|{{.text}}]", "[alt|alt]"},
		{"\n--------\n", "\n--------\n"},
		{"{{ToUpper .text}}", "{{ToUpper .text}}"},
		{"", ""},
	}
	for _, c := range cases {
		got, err := formatToken(c.format, "alt")
		if err != nil {
			t.Fatalf("formatToken(%q) err = %v", c.format, err)
		}
		if got != c.want {
			t.Errorf("formatToken(%q) = %q, want %q", c.format, got, c.want)
		}
	}
	// The token is inserted literally — a "$1" must not be read as a
	// regexp back-reference.
	if got, _ := formatToken("x {{.text}}", "$1 ${text}"); got != "x $1 ${text}" {
		t.Errorf("token not inserted literally: %q", got)
	}
}

// SanitizeHTML replaced bluemonday.StrictPolicy + html.UnescapeString:
// tags and comments go, text stays (entity-decoded), script/style
// bodies are dropped, and malformed input never panics or loops.
func TestSanitizeHTML_StrictTextOnly(t *testing.T) {
	ctx := NewRenderContext(Options{})
	cases := []struct {
		in   string
		trim bool
		want string
	}{
		{"<div>raw <b>html</b> &amp; entity</div>", true, "raw html & entity"},
		{"<span style=\"color:red\">x</span>", false, "x"},
		{"a<script>alert(1)</script>b<style>p{}</style>c", false, "abc"},
		{"<SCRIPT>x</SCRIPT>ok", false, "ok"},
		{"<!-- note -->text", false, "text"},
		{"  <p> padded </p>  ", true, "padded"},
		{"  <p> padded </p>  ", false, "   padded   "},
		{"&lt;not a tag&gt; &#20013;&#25991;", false, "<not a tag> 中文"},
		{"<b>unclosed", false, "unclosed"},
		{"<script>never closed", false, ""},
		{"<", false, "<"},
		{"", true, ""},
	}
	for _, c := range cases {
		if got := ctx.SanitizeHTML(c.in, c.trim); got != c.want {
			t.Errorf("SanitizeHTML(%q, %v) = %q, want %q", c.in, c.trim, got, c.want)
		}
	}
}

// resolveRelativeURL lost its base parameter (c_ahdsc6: nothing ever set
// it), but the empty-base resolution is not the identity — a document-
// relative href comes out root-absolute and re-encoded — and that rewrite
// is the text the TUI prints. Expected values were produced by the
// pre-change two-argument form with an empty base.
func TestResolveRelativeURL_EmptyBaseIsNotIdentity(t *testing.T) {
	cases := []struct{ in, want string }{
		{"docs/foo.md", "/docs/foo.md"},
		{"./docs/foo.md", "/docs/foo.md"},
		{"../x", "/x"},
		{"a/../b", "/b"},
		{"/etc/x", "/etc/x"},
		{"a?x=1", "/a?x=1"},
		{"a%20b", "/a%20b"},
		{"é/ü", "/%C3%A9/%C3%BC"},
		{"#frag", "#frag"},
		{"https://e.com/a?b=c#d", "https://e.com/a?b=c#d"},
		{"mailto:a@b.c", "mailto:a@b.c"},
		{"%zz", "%zz"}, // unparsable: printed as written
	}
	for _, c := range cases {
		if got := resolveRelativeURL(c.in); got != c.want {
			t.Errorf("resolveRelativeURL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
