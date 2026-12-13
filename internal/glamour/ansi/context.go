package ansi

import (
	"strings"

	"golang.org/x/net/html"
)

// RenderContext holds the current rendering options and state.
type RenderContext struct {
	options Options

	blockStack *BlockStack
	table      *TableElement
}

// NewRenderContext returns a new RenderContext.
func NewRenderContext(options Options) RenderContext {
	return RenderContext{
		options:    options,
		blockStack: &BlockStack{},
		table:      &TableElement{},
	}
}

// SanitizeHTML reduces raw HTML in markdown to its text content.
//
// seek fork: upstream used bluemonday.StrictPolicy (strip every tag,
// keep text) and then unescaped entities. The x/net/html tokenizer does
// the same here without bluemonday's CSS-parser dependency tree: text
// tokens are kept (already entity-decoded), tags and comments dropped,
// and the bodies of script/style elements skipped as StrictPolicy does.
func (ctx RenderContext) SanitizeHTML(s string, trimSpaces bool) string {
	var b strings.Builder
	z := html.NewTokenizer(strings.NewReader(s))
	skip := 0
	for {
		switch z.Next() {
		case html.ErrorToken:
			out := b.String()
			if trimSpaces {
				out = strings.TrimSpace(out)
			}
			return out
		case html.StartTagToken:
			if name, _ := z.TagName(); isRawTextTag(name) {
				skip++
			}
		case html.EndTagToken:
			if name, _ := z.TagName(); isRawTextTag(name) && skip > 0 {
				skip--
			}
		case html.TextToken:
			if skip == 0 {
				b.Write(z.Text())
			}
		}
	}
}

func isRawTextTag(name []byte) bool {
	switch string(name) {
	case "script", "style":
		return true
	}
	return false
}
