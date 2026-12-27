// render.go — turn an HTTP response body into a model-friendly text blob. For
// most Content-Types we just hand the raw bytes back; HTML is the special case
// where we strip away script/style/template boilerplate via a streaming
// tokeniser, leaving only the visible text.

package webfetch

import (
	"bytes"
	"strings"

	"golang.org/x/net/html"
)

// blockedHTMLContent is the set of HTML elements whose text content should NOT
// bleed through into the simplified output.
var blockedHTMLContent = map[string]bool{
	"script":   true,
	"style":    true,
	"noscript": true,
	"template": true,
	"iframe":   true,
	"object":   true,
	"embed":    true,
}

// blockTags trigger a paragraph break in the output so the simplified
// text preserves some structure. Inline tags (a, em, strong, code, span)
// don't.
var blockTags = map[string]bool{
	"p":          true,
	"div":        true,
	"section":    true,
	"article":    true,
	"header":     true,
	"footer":     true,
	"nav":        true,
	"main":       true,
	"aside":      true,
	"li":         true,
	"ul":         true,
	"ol":         true,
	"dl":         true,
	"dt":         true,
	"dd":         true,
	"h1":         true,
	"h2":         true,
	"h3":         true,
	"h4":         true,
	"h5":         true,
	"h6":         true,
	"blockquote": true,
	"pre":        true,
	"tr":         true,
	"table":      true,
	"thead":      true,
	"tbody":      true,
	"hr":         true,
	"br":         true,
}

// simplifyBody is the entry point called by Execute. For text/html
// it strips boilerplate; for everything else (text/plain, JSON, XML,
// markdown) it returns the raw bytes verbatim — those formats are
// already model-friendly.
//
// ct is the response Content-Type header (may include parameters);
// only the prefix matters.
func simplifyBody(ct string, body []byte) string {
	media := ct
	if before, _, ok := strings.Cut(ct, ";"); ok {
		media = before
	}
	media = strings.TrimSpace(strings.ToLower(media))

	switch media {
	case "text/html", "application/xhtml+xml":
		return htmlToText(body)
	}
	return string(body)
}

// htmlToText walks the HTML token stream emitting only visible text.
func htmlToText(body []byte) string {
	tok := html.NewTokenizer(bytes.NewReader(body))
	var (
		out         strings.Builder
		skipStack   int  // when > 0, we're inside a blocked element; drop content
		lastEmitted byte // tracks last char emitted so we can collapse whitespace
		_           = lastEmitted
	)
	emitBreak := func() {
		if out.Len() > 0 {
			out.WriteString("\n\n")
		}
	}
	for {
		switch tok.Next() {
		case html.ErrorToken:
			return collapseWhitespace(out.String())
		case html.TextToken:
			if skipStack > 0 {
				continue
			}
			text := string(tok.Text())
			out.WriteString(text)
		case html.StartTagToken:
			name, _ := tok.TagName()
			tag := string(name)
			if blockedHTMLContent[tag] {
				skipStack++
				continue
			}
			if blockTags[tag] {
				emitBreak()
			}
		case html.EndTagToken:
			name, _ := tok.TagName()
			tag := string(name)
			if blockedHTMLContent[tag] {
				if skipStack > 0 {
					skipStack--
				}
				continue
			}
			if blockTags[tag] {
				emitBreak()
			}
		case html.SelfClosingTagToken:
			name, _ := tok.TagName()
			tag := string(name)
			if blockTags[tag] {
				emitBreak()
			}
		case html.CommentToken, html.DoctypeToken:
			// Drop.
		}
	}
}

func collapseWhitespace(s string) string {
	var out strings.Builder
	out.Grow(len(s))
	var (
		newlines int  // consecutive '\n' seen
		space    bool // pending space (collapsed run of horizontal ws)
		written  bool // anything written to out yet
	)
	flushSpace := func() {
		if space && written && newlines == 0 {
			out.WriteByte(' ')
		}
		space = false
	}
	flushNewlines := func() {
		if newlines > 0 && written {
			if newlines >= 2 {
				out.WriteString("\n\n")
			} else {
				out.WriteByte('\n')
			}
		}
		newlines = 0
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case ' ', '\t':
			space = true
		case '\n':
			newlines++
			space = false
		case '\r':
			// CR alone or part of CRLF — treat as newline.
			newlines++
			space = false
		default:
			flushNewlines()
			flushSpace()
			out.WriteByte(c)
			written = true
		}
	}
	return strings.TrimSpace(out.String())
}
