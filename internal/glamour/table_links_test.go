package glamour

import (
	"strings"
	"testing"
)

// The table footer link list is LIVE TUI behaviour, not a dead branch of the
// removed WithInlineTableLinks option (c_l3xhi3): with the option gone the
// default (inline=false) is the only path left, and a table cell's link is
// rendered as a footnote row under the table. Deleting ansi/table_links.go
// because its option entry point died would silently move links inline.
func TestTable_FooterLinksStayLive(t *testing.T) {
	const md = "| a | b |\n|---|---|\n| [docs](https://example.com/x) | plain |\n"
	r, err := NewTermRenderer(WithStandardStyle("dark"), WithWordWrap(80))
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Render(md)
	if err != nil {
		t.Fatal(err)
	}
	plain := sgr.ReplaceAllString(out, "")
	if !strings.Contains(plain, "[1]: docs") {
		t.Errorf("table footer link list missing from %q", plain)
	}
	// The cell text carries the [1] marker, the href lives in the footer.
	if !strings.Contains(plain, "docs[1]") {
		t.Errorf("inline link text lost its [1] marker: %q", plain)
	}
}
