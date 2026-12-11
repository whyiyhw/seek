package acp

// Resource content blocks in session/prompt (card c_u2urne).
//
// The ACP spec makes text + resource_link the baseline every agent MUST
// accept (PromptCapabilities: "Baseline agent functionality requires
// support for ContentBlock::Text and ContentBlock::ResourceLink"); an
// embedded `resource` needs the embeddedContext capability, which seek
// declares. Editors send @-mentioned files / selections as one of the
// two: a link when the agent lacks embeddedContext, the contents when it
// has it. Both used to be dropped silently.
//
// Rendering is deterministic (same blocks + cwd ⇒ same bytes) because it
// becomes the new user message's content — the prefix cache keys on it
// from the next turn on. Nothing here touches history.

import (
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// maxEmbeddedResourceBytes caps one inlined text resource: the read
	// tool's whole-file threshold (internal/tools/read
	// defaultWholeReadBytes, 32 KiB) — the same size seek hands the model
	// in one read call without paging.
	maxEmbeddedResourceBytes = 32 * 1024
	// maxEmbeddedTotalBytes caps all inlined resources of ONE prompt, so
	// a dozen @-mentions (or a directory mention) cannot explode the
	// turn. Past it, resources degrade to reference lines.
	maxEmbeddedTotalBytes = 128 * 1024
)

// lineFragment matches the line-range fragments editors put on file
// URIs for selections: "L10", "L10:20" (Zed), "L10-20", "L10-L20".
var lineFragment = regexp.MustCompile(`^L(\d+)(?:[:-]L?(\d+))?$`)

// fileTarget is a file:// URI resolved for display.
type fileTarget struct {
	path  string // relative to cwd when inside it, else absolute
	from  int    // first line of a selection fragment (0 = none)
	to    int    // last line (== from for a single line)
	other string // a fragment that is not a line range, verbatim
}

// parseFileURI resolves a file:// URI against cwd. ok=false for any
// other scheme (or an unparseable URI) — the caller forwards it as-is.
func parseFileURI(uri, cwd string) (fileTarget, bool) {
	u, err := url.Parse(uri)
	if err != nil || !strings.EqualFold(u.Scheme, "file") || u.Path == "" {
		return fileTarget{}, false
	}
	p := filepath.Clean(filepath.FromSlash(fileURIPath(u, runtime.GOOS)))
	if cwd != "" {
		if rel, err := filepath.Rel(cwd, p); err == nil && rel != ".." &&
			!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			p = rel
		}
	}
	t := fileTarget{path: p}
	if m := lineFragment.FindStringSubmatch(u.Fragment); m != nil {
		t.from, _ = strconv.Atoi(m[1])
		t.to = t.from
		if m[2] != "" {
			t.to, _ = strconv.Atoi(m[2])
		}
	} else {
		t.other = u.Fragment
	}
	return t, true
}

// fileURIPath is the slash-form OS path a file URI names on goos. On
// Windows the URI authority is part of the path: file:///C:/x and
// file:///c%3A/x (VS Code) carry the drive in the path, file://C:/x puts
// it in the host, and file://server/share/x is the UNC path
// //server/share/x. Dropping the host would silently re-root the file
// at the current drive (\share\x). Elsewhere the host is ignored.
func fileURIPath(u *url.URL, goos string) string {
	p := u.Path
	if goos != "windows" {
		return p
	}
	h := u.Host
	switch {
	case len(h) == 2 && h[1] == ':' && isASCIILetter(h[0]):
		return h + p
	case h != "" && !strings.EqualFold(h, "localhost"):
		return "//" + h + p
	case len(p) > 2 && p[0] == '/' && p[2] == ':':
		return p[1:] // "/C:/x" → "C:/x"
	}
	return p
}

func isASCIILetter(c byte) bool { return 'a' <= c|0x20 && c|0x20 <= 'z' }

// ref is the reference form of a file target: "@path" — the TUI's
// @-mention token (internal/tui/filepicker.go), which the file router
// also understands — plus a human line range.
func (t fileTarget) ref() string {
	s := "@" + t.path
	switch {
	case t.from > 0 && t.to > t.from:
		s += fmt.Sprintf(" (lines %d-%d)", t.from, t.to)
	case t.from > 0:
		s += fmt.Sprintf(" (line %d)", t.from)
	case t.other != "":
		s += " #" + t.other
	}
	return s
}

// renderLink renders a resource_link as one reference line. The file is
// NOT read: the model has `read`, and a link is a pointer, not content.
//
//	file inside cwd:  @src/main.go (lines 10-20)
//	label ≠ basename: @src/main.go — Handler
//	non-file URI:     [@label](uri)
func renderLink(c *ContentBlock, cwd string) string {
	if c.URI == "" {
		return fmt.Sprintf("[resource_link %q not forwarded: missing uri]", c.Name)
	}
	label := c.Title
	if label == "" {
		label = c.Name
	}
	if t, ok := parseFileURI(c.URI, cwd); ok {
		s := t.ref()
		if label != "" && label != filepath.Base(t.path) {
			s += " — " + label
		}
		return s
	}
	if label == "" {
		label = c.URI
	}
	return "[@" + label + "](" + c.URI + ")"
}

// renderResource renders an embedded resource. budget is the prompt's
// remaining inline allowance, decremented by what this block inlines.
func renderResource(c *ContentBlock, cwd string, budget *int) Segment {
	r := c.Resource
	if r == nil {
		return Segment{Text: "[resource block not forwarded: missing resource contents]"}
	}
	t, isFile := parseFileURI(r.URI, cwd)
	ref := func() string {
		if isFile {
			return t.ref()
		}
		return "[@" + r.URI + "](" + r.URI + ")"
	}
	if r.Blob != "" {
		if strings.HasPrefix(strings.ToLower(r.MimeType), "image/") {
			// Same fate as an image block (vision attach or switch-model
			// note, decided per turn by the backend). image is declared.
			return Segment{Image: &ContentBlock{Type: "image", Data: r.Blob, MimeType: r.MimeType}}
		}
		kind := "binary"
		if r.MimeType != "" {
			kind += " " + r.MimeType
		}
		return Segment{Text: ref() + " (" + kind + ", not inlined)"}
	}
	if *budget <= 0 {
		return Segment{Text: ref() + fmt.Sprintf(" (not inlined: this prompt's %d KiB embedded-context budget is spent — read it with the read tool)", maxEmbeddedTotalBytes/1024)}
	}

	var b strings.Builder
	if isFile {
		fmt.Fprintf(&b, "<context type=\"file\" path=%q", t.path)
		if t.from > 0 {
			fmt.Fprintf(&b, " lines=\"%d-%d\"", t.from, t.to)
		}
	} else {
		fmt.Fprintf(&b, "<context type=\"resource\" uri=%q", r.URI)
	}
	b.WriteString(">\n")

	body := strings.TrimSuffix(r.Text, "\n")
	limit := min(maxEmbeddedResourceBytes, *budget)
	if len(body) <= limit {
		b.WriteString(body)
		*budget -= len(body)
	} else {
		kept := truncateAt(body, limit)
		*budget -= len(kept)
		b.WriteString(kept)
		if !strings.HasSuffix(kept, "\n") {
			b.WriteByte('\n')
		}
		if isFile {
			first := t.from
			if first == 0 {
				first = 1
			}
			fmt.Fprintf(&b, "[truncated: %d of %d bytes shown — read the rest with the read tool: path=%q offset=%d]",
				len(kept), len(body), t.path, first+strings.Count(kept, "\n"))
		} else {
			fmt.Fprintf(&b, "[truncated: %d of %d bytes shown — the rest was not forwarded]", len(kept), len(body))
		}
	}
	b.WriteString("\n</context>")
	return Segment{Text: b.String(), Embedded: true}
}

// truncateAt cuts s to at most n bytes, preferring the end of the last
// whole line (so the read offset in the marker is exact) and never
// splitting a UTF-8 sequence.
func truncateAt(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if i := strings.LastIndexByte(s[:n], '\n'); i > 0 {
		return s[:i+1]
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// unsupportedNote is what an undeclared / unknown block type becomes: an
// in-band line, so the model can say "I didn't get your audio" instead
// of answering as if nothing had been attached.
func unsupportedNote(typ string) string {
	return fmt.Sprintf("[unsupported prompt content: %q block not forwarded]", typ)
}
