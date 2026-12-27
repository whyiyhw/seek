package controlplane

// Readers for the embedded page's CSS and script text, shared by the
// webfrontend accessibility tests.

import (
	"bytes"
	"regexp"
	"strings"
)

// cssDecl returns the value of `prop` in a rule body, "" when absent. Split on
// ';' then the first ':', so min-width is never read as width.
func cssDecl(body, prop string) string {
	for _, d := range strings.Split(body, ";") {
		if name, val, ok := strings.Cut(d, ":"); ok && strings.TrimSpace(name) == prop {
			return strings.TrimSpace(val)
		}
	}
	return ""
}

// 一条规则：selector { body }，都不跨花括号。@media 开块自己配不上——它的 { 后面
// 紧跟的是规则的选择器，不是 }。
var cssRuleRE = regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`)

// mainScriptOf returns the inline <script> block carrying the page logic
// (the one defining renderBody), "" when it is gone.
func mainScriptOf(page []byte) string {
	for _, m := range scriptBlockRE.FindAllSubmatchIndex(page, -1) {
		if bytes.Contains(page[m[2]:m[3]], []byte("function renderBody(")) {
			return string(page[m[2]:m[3]])
		}
	}
	return ""
}

// styleCode returns the page's <style> block with comments stripped to one
// space — the only place a .tpre rule can live. Same slicing and stripping as
// mediaBlocks, so a rule's text found here is found there verbatim.
func styleCode(page []byte) string {
	s, e := bytes.Index(page, []byte("<style>")), bytes.Index(page, []byte("</style>"))
	if s < 0 || e < s {
		return ""
	}
	return cssCommentRE.ReplaceAllString(string(page[s:e]), " ")
}

// styleRules lists every rule of the page's <style>, each tagged with the
// breakpoint block it sits in. By offset, not Contains: the same rule text may
// sit in the base and again in a block, and a text lookup only ever finds the
// first. mediaBlocks returns the blocks in document order, each a substring of
// the comment-stripped style, so a cursor that only moves forward places them.
// The cursor restarts just AFTER each block's opener, not at its end: two
// byte-identical sibling blocks are one text twice, and a cursor parked on the
// end of the first would hand the second one's rules to the desktop.
func styleRules(page []byte) []styleRule {
	s, e := bytes.Index(page, []byte("<style>")), bytes.Index(page, []byte("</style>"))
	if s < 0 || e < s {
		return nil
	}
	// 从开标签之后切起：连标签一起进正则的话，首条规则的选择器会带上 "<style>"。
	style := cssCommentRE.ReplaceAllString(string(page[s+len("<style>"):e]), " ")
	type span struct {
		name string
		from int
		to   int
	}
	var spans []span
	cursor := 0
	for _, mb := range mediaBlocks(page) {
		i := strings.Index(style[cursor:], mb)
		if i < 0 {
			continue
		}
		from := cursor + i
		spans = append(spans, span{
			name: strings.TrimSpace(strings.TrimSuffix(mb[:strings.Index(mb, "{")+1], "{")),
			from: from, to: from + len(mb),
		})
		cursor = from + 1
	}
	var out []styleRule
	for _, m := range cssRuleRE.FindAllStringSubmatchIndex(style, -1) {
		r := styleRule{
			sel: strings.Join(strings.Fields(style[m[2]:m[3]]), " "), body: style[m[4]:m[5]],
		}
		for _, sp := range spans {
			if m[0] >= sp.from && m[0] < sp.to {
				r.media = sp.name
				break
			}
		}
		out = append(out, r)
	}
	return out
}

// styleRule 是 <style> 里的一条规则，注释已剥。
type styleRule struct {
	sel   string // 选择器，空白归一
	body  string // 声明体，原样
	media string // 所在 @media 块的开块原文；空 = 所有断点块之外
}

// mediaBlocks returns every @media block of the page's <style> block, comments
// stripped and brace-matched from each opener. Both halves are load-bearing:
// the page carries two identical prefers-reduced-motion openers, so a
// first-occurrence lookup would only ever see one of them; and an opener (or
// a stray brace) named inside a comment must not open or swallow a block — a
// block that goes missing here is a base rule the B group stops checking.
func mediaBlocks(page []byte) []string {
	s, e := bytes.Index(page, []byte("<style>")), bytes.Index(page, []byte("</style>"))
	if s < 0 || e < s {
		return nil
	}
	style := []byte(cssCommentRE.ReplaceAllString(string(page[s:e]), " "))
	var blocks []string
	for _, m := range mediaOpenRE.FindAllIndex(style, -1) {
		for depth, j := 0, m[1]-1; j < len(style); j++ { // m[1]-1：开括号
			if style[j] == '{' {
				depth++
			} else if style[j] == '}' {
				if depth--; depth == 0 {
					blocks = append(blocks, string(style[m[0]:j]))
					break
				}
			}
		}
	}
	return blocks
}

// @media 开块；只扫 <style> 块且先剥注释（cssCommentRE，webfrontend_test.go）
// 再配对——下面的正则与「规则/类名在场」只认代码，注释里提到不算数。
var mediaOpenRE = regexp.MustCompile(`@media[^{]*\{`)
