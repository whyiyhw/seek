package ansi

import (
	"io"
)

// A CodeBlockElement is used to render code blocks.
//
// seek fork: no syntax highlighting. Upstream ran every block through
// chroma, whose 279 embedded lexer definitions (plus regexp2 and
// encoding/xml) cost ~6MB of binary and ~13ms of startup init for a
// TUI that renders little code (c_izrhl3, user decision 2026-12-13).
// Code now renders in the style's base code colour — Chroma.Text when
// the style defines one (the colour plain identifiers had before),
// else the block's own primitive — keeping indent, margin and the
// block prefix/suffix exactly as the highlighted path laid them out.
type CodeBlockElement struct {
	Code     string
	Language string
}

// Render renders a CodeBlockElement.
func (e *CodeBlockElement) Render(w io.Writer, ctx RenderContext) error {
	bs := ctx.blockStack

	var indentation uint
	var margin uint
	rules := ctx.options.Styles.CodeBlock
	if rules.Indent != nil {
		indentation = *rules.Indent
	}
	if rules.Margin != nil {
		margin = *rules.Margin
	}

	iw := NewIndentWriter(w, int(indentation+margin), func(_ io.Writer) {
		_, _ = renderText(w, bs.Current().Style.StylePrimitive, " ")
	})
	defer iw.Close() //nolint:errcheck

	style := rules.StylePrimitive
	if rules.Chroma != nil {
		style = cascadeStylePrimitives(style, rules.Chroma.Text)
	}
	el := &BaseElement{
		Token: e.Code,
		Style: style,
	}
	return el.Render(iw, ctx)
}
