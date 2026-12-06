package controlplane

// 手机宽三处截断（卡 c_whhdvj）：composer 的「模型」按钮被挤成「模…」/「模」（镜头
// 02/04、12/26、13/27，390px）、后台行 meta 右缘硬切无省略号（16/30）、审计过滤框
// 占位符末字被切一半（18/32）。修法全在 ≤480px 块加一处 JS 包裹，桌面不动。
//
// composer。390px 下 .frow 扣掉附件 36 + 麦克风 36 + 发送 34 + 间距 30，只剩约 140px
// 给两个 chip；「选择工作区」121px +「模型 ⌄」63px = 184px，必有让位。原先让的是模型
// chip（基线 min-width:0）与两枚圆钮，工作区 chip 的 min-width:auto 让它纹丝不动。
//
//	A 模型 chip 刚性：≤480px 块里的 #model-tag 带 flex: none，「模型」两字不再被挤；
//	B 工作区 chip 让位：同块的 #ws-chip 带 min-width: 0——少了它，刚性的模型 chip 加上
//	  纹丝不动的工作区 chip 只能把发送键挤出输入框（无头实测：两边都长时基线就溢出）；
//	C 刚性 chip 必须带上限：同一条规则里 max-width 仍是 vw 值且 ≤ 24vw。没有上限，长模型
//	  id 按内容宽撑开整行；24vw 是 320px 下仍给工作区 chip 留出图标位的最大值；
//	D 桌面不动：基线里点名两个 chip 的规则逐条原样（空白归一后比对），且这些 id 的规则
//	  只许在基线与 ≤480px 块；
//	E 载体：renderModelChip 仍把文字放进 span（省略号挂在 #model-tag > span 上），
//	  #ws-chip 的标记仍是文字 + .caret（让位靠 #ws-chip > span 出省略号）。
//
// 哪个 chip 收 caret（现在收的是工作区 chip 的）是调参不是正确性，这里不钉。
//
// 后台行。.t2 是 flex 容器，meta 是裸文本节点——被包成匿名 flex 项，压不进
// max-width:46%，.t2 自己的 text-overflow 够不着它，右缘硬切。修法：renderAgList 把
// meta 包进 span.tx（同记忆行的 .tx），≤480px 块里给 .ag-row .t2 .tx 省略号。
//
//	F 窄屏省略号规则在场，且只在 ≤480px 块（搬进基线 = 改了桌面选中行后的列表）；
//	G 载体：renderAgList 仍经 .tx，不再直接写 t2.textContent；
//	D 桌面不动：基线 .t2 规则逐条原样。
//
// 审计栏。占位符「按 hook 名过滤…」文字 106px，Chrome 的 search 输入框还给清除钮常留
// 约 14px，连边框内边距要 139px；30vw 要到 463px 才够。只给下限不行：计数一宽
// （「128 行 · 3 新行」）过滤框就盖到标题上（无头实测 390px 就盖）。修法：
//
//	H 过滤框起步宽度：≤480px 块里的 #hk-filter 带px 的 flex-basis ≥ 139px；下限
//	  min-width 在场、不高于起步（高于起步 = 永不收缩）、不低于 96px（原 30vw 上限在
//	  320px 的取值，再窄过滤框就成了摆设）；同一条规则须解除块里那条共享的 38vw 上限
//	  （max-width: none，或不低于起步的 px 值）——上限先于收缩钳住 flex-basis，366px 以下
//	  38vw 不足 139px，留着就与计数无关地把占位符再切一次；
//	I 标题不让位、右簇可缩：#hooks 的 .ch-l 带 ≥ 32px 的 min-width（「审计」两字），
//	  .ch-r 的 flex-shrink ≥ 1。少了前者标题被压，少了后者过滤框不让、右簇整体出屏；
//	J 载体：占位符文案没换（139px 按它量的，换文案要重量），过滤框在 #hooks 的
//	  .ch-r 里、标题在 .ch-l 里；
//	D 桌面不动：基线 #hk-filter 与 .pane-bar 相关规则逐条原样。
//
// 静态断言管不到真实宽度，那部分由 scripts/web-page-review.sh 的 390px 镜头 02/04、
// 12/26、13/27、16/30、18/32 与 1440px 同镜头（零变化）人眼过目。

import (
	"bytes"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// narrowClipBP：手机宽断点的开块原文。
const narrowClipBP = "@media (max-width: 480px)"

// 桌面基线金样：所有断点块之外、点名这些选择器的规则（空白归一）。改这里等于改桌面，
// 须另立卡并同步本断言。
const (
	composerBaseGolden = `
#ws-chip { display: inline-flex; align-items: center; gap: 5px; padding: 3px 10px; border-radius: 999px; background: var(--seek-soft); color: var(--seek-fg-soft); font-size: 13px; max-width: 40%; }
#ws-chip > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
#ws-chip .caret { width: 12px; height: 12px; flex: none; }
#ws-chip.pick { color: var(--seek-cta); box-shadow: inset 0 0 0 1px var(--seek-cta); }
#model-tag { display: inline-flex; align-items: center; gap: 5px; padding: 3px 10px; border-radius: 999px; background: var(--seek-soft); color: var(--seek-fg-soft); font-size: 13px; font-weight: 500; max-width: 46%; min-width: 0; white-space: nowrap; }
#model-tag:disabled { opacity: .55; cursor: default; }
#model-tag[hidden] { display: none; }
#model-tag > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
#model-tag .caret { width: 12px; height: 12px; flex: none; }
#model-tag.pick { color: var(--seek-cta); box-shadow: inset 0 0 0 1px var(--seek-cta); }
`
	agentsBaseGolden = `
.mem-row .t2, .ag-row .t2 { flex: none; max-width: 46%; display: flex; align-items: center; gap: 3px; color: var(--seek-fg-dim); font-size: 12px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.mem-row .t2 .tx { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.mem-row .t2 .ic { width: 12px; height: 12px; color: var(--seek-warn); flex: none; }
.mem-row.cur .t2, .ag-row.cur .t2 { color: var(--seek-fg); }
`
	hooksBaseGolden = `
.ch-l { flex: 1; min-width: 0; display: flex; align-items: center; gap: 10px; }
.pane-bar { flex: none; display: flex; align-items: center; gap: 10px; min-height: 44px; padding: 12px 20px 0; border-bottom: 1px solid var(--seek-line); }
.pane-bar .ch-l { gap: 8px; }
.pane-title { flex: none; font-size: 16px; line-height: 24px; font-weight: 600; white-space: nowrap; margin: 0; }
.pane-bar .cnt { color: var(--seek-fg-dim); font-size: 13px; white-space: nowrap; }
.pane-bar .ch-r { flex: none; display: flex; align-items: center; gap: 8px; min-width: 0; }
.pane-bar select, #hk-filter { background: var(--seek-inset); color: inherit; border: 1px solid var(--seek-line); border-radius: 8px; padding: 4px 8px; font: inherit; min-width: 0; max-width: 280px; }
#hk-filter { flex: 0 1 200px; width: 200px; }
`
	// hkPlaceholderNeed：占位符连清除钮预留与边框内边距的宽度（无头实测 139px）。
	hkPlaceholderNeed = 139.0
	// hkFilterFloor：过滤框收缩下限的下界——原 30vw 上限在 320px 的取值。
	hkFilterFloor = 96.0
)

var (
	// 一条规则：selector { body }，都不跨花括号。@media 开块自己配不上——它的 { 后面
	// 紧跟的是规则的选择器，不是 }。
	cssRuleRE = regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`)
	// 纯 px 值。
	cssPxRE = regexp.MustCompile(`^([\d.]+)px$`)
	// 主脚本里下一个顶层函数的开头（function / async function）。
	nextFuncRE = regexp.MustCompile(`\n(?:async )?function `)
)

// styleRule 是 <style> 里的一条规则，注释已剥。
type styleRule struct {
	sel   string // 选择器，空白归一
	body  string // 声明体，原样
	media string // 所在 @media 块的开块原文；空 = 所有断点块之外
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

// whereName renders a rule's location for failure messages.
func (r styleRule) whereName() string {
	if r.media == "" {
		return "所有断点块之外（桌面）"
	}
	return r.media + " 块"
}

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

// cssPxOf reports the value of a pure-px declaration.
func cssPxOf(v string) (float64, bool) {
	m := cssPxRE.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return 0, false
	}
	f, err := strconv.ParseFloat(m[1], 64)
	return f, err == nil
}

// cssShrinkOf returns the flex-shrink a rule body gives: the second field of
// the flex shorthand (none = 0, a lone number leaves it at the initial 1), or
// flex-shrink on its own; -1 when neither parses.
func cssShrinkOf(body string) float64 {
	if v := cssDecl(body, "flex"); v != "" {
		f := strings.Fields(v)
		switch {
		case f[0] == "none":
			return 0
		case len(f) >= 2:
			if n, err := strconv.ParseFloat(f[1], 64); err == nil {
				return n
			}
		case len(f) == 1:
			if _, err := strconv.ParseFloat(f[0], 64); err == nil {
				return 1
			}
		}
		return -1
	}
	if n, err := strconv.ParseFloat(cssDecl(body, "flex-shrink"), 64); err == nil {
		return n
	}
	return -1
}

// normRule folds "sel { body }" to single spaces.
func normRule(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// baseRuleTexts lists, sorted, every rule OUTSIDE the breakpoint blocks whose
// selector names one of tokens — the desktop side of a fix, as "sel { body }"
// with whitespace normalised.
func baseRuleTexts(rules []styleRule, tokens ...string) []string {
	var out []string
	for _, r := range rules {
		if r.media != "" {
			continue
		}
		for _, tok := range tokens {
			if strings.Contains(r.sel, tok) {
				out = append(out, r.sel+" { "+strings.Join(strings.Fields(r.body), " ")+" }")
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// goldenDiff compares the page's base rules with a golden list and returns one
// entry per rule that left or arrived.
func goldenDiff(got []string, golden string) []string {
	var probs []string
	have := map[string]bool{}
	for _, g := range got {
		have[g] = true
	}
	for _, line := range strings.Split(golden, "\n") {
		if w := normRule(line); w != "" && !have[w] {
			probs = append(probs, "桌面基线少了或改了这条（要改桌面须另立卡并同步金样，c_whhdvj）："+w)
		}
	}
	want := map[string]bool{}
	for _, line := range strings.Split(golden, "\n") {
		want[normRule(line)] = true
	}
	for _, g := range got {
		if !want[g] {
			probs = append(probs, "桌面基线多出这条（c_whhdvj）："+g)
		}
	}
	return probs
}

// funcBody returns the source of the function opening with sig, up to the next
// top-level function; "" when the signature is gone.
func funcBody(js, sig string) string {
	i := strings.Index(js, sig)
	if i < 0 {
		return ""
	}
	rest := js[i+len(sig):]
	if loc := nextFuncRE.FindStringIndex(rest); loc != nil {
		return js[i : i+len(sig)+loc[0]]
	}
	return js[i:]
}

// elementHTML returns the markup of the element opening with open, through its
// closing tag; "" when either end is gone.
func elementHTML(page, open, close string) string {
	i := strings.Index(page, open)
	if i < 0 {
		return ""
	}
	j := strings.Index(page[i:], close)
	if j < 0 {
		return ""
	}
	return page[i : i+j+len(close)]
}

// composerNarrowProblems returns one entry per broken piece of the narrow
// composer fix (A–E above); empty means the page is in the good state.
func composerNarrowProblems(page []byte) []string {
	var probs []string
	rules, rigid := styleRules(page), ""
	for _, r := range rules {
		isModel, isWS := r.sel == "#model-tag", r.sel == "#ws-chip"
		if r.media != narrowClipBP {
			if r.media != "" && (strings.Contains(r.sel, "#model-tag") || strings.Contains(r.sel, "#ws-chip")) {
				probs = append(probs, fmt.Sprintf("规则 %s { … } 出现在 %s——平板/桌面的 chip 形态被改；本卡只修 ≤480px（c_whhdvj）", r.sel, r.whereName()))
			}
			continue
		}
		switch {
		case isModel && cssDecl(r.body, "flex") == "none":
			rigid = r.body
		case isWS && cssDecl(r.body, "min-width") != "0":
			probs = append(probs, fmt.Sprintf("≤480px 块里的 #ws-chip 规则少了 min-width: 0——工作区 chip 纹丝不动，刚性的模型 chip 只能把发送键挤出输入框（c_whhdvj）"))
		}
	}
	if rigid == "" { // A
		probs = append(probs, "≤480px 块里没有带 flex: none 的 #model-tag 规则——模型 chip 重新跟着行宽收缩，「模型」被挤成「模…」（规则被删、只剩注释，或 flex 声明被拿掉）（c_whhdvj）")
	} else { // C
		cap := cssDecl(rigid, "max-width")
		if v, err := strconv.ParseFloat(strings.TrimSuffix(cap, "vw"), 64); !strings.HasSuffix(cap, "vw") || err != nil {
			probs = append(probs, "≤480px 的 #model-tag 刚性规则没了 vw 上限——长模型 id 按内容宽撑开整行，发送键被挤出输入框（c_whhdvj）")
		} else if v > 24 {
			probs = append(probs, fmt.Sprintf("≤480px 的 #model-tag 上限是 %s，超过 24vw——320px 下工作区 chip 连图标位都留不下；要放宽须先无头重量 320–480px（c_whhdvj）", cap))
		}
	}
	// D
	probs = append(probs, goldenDiff(baseRuleTexts(rules, "#model-tag", "#ws-chip"), composerBaseGolden)...)
	// E
	if fn := funcBody(mainScriptOf(page), "function renderModelChip() {"); !strings.Contains(fn, "const t = document.createElement('span');") ||
		!strings.Contains(fn, "t.textContent = modelChipText();") || !strings.Contains(fn, "modelTag.appendChild(t);") {
		probs = append(probs, "renderModelChip 不再把文字放进 span 子节点——#model-tag > span 的省略号没了着落，刚性 chip 里的长模型 id 成了硬切（c_whhdvj）")
	}
	if html := elementHTML(string(page), `<button id="ws-chip"`, `</button>`); !strings.Contains(html, `<span id="ws-chip-n">`) || !strings.Contains(html, `class="ic caret"`) {
		probs = append(probs, "#ws-chip 的标记不再是「#ws-chip-n 文字 + .caret」——#ws-chip > span 的省略号没了着落，让位的工作区 chip 成了硬切（c_whhdvj）")
	}
	return probs
}

// agentsMetaProblems returns one entry per broken piece of the agents-row
// ellipsis fix (F/G/D above); empty means the page is in the good state.
func agentsMetaProblems(page []byte) []string {
	var probs []string
	has := false
	for _, r := range styleRules(page) {
		if r.sel != ".ag-row .t2 .tx" {
			continue
		}
		if r.media != narrowClipBP { // F
			probs = append(probs, fmt.Sprintf("规则 .ag-row .t2 .tx 只许在 %s 块（现在在%s）——搬进基线等于改了桌面选中行后的列表，本卡桌面不动（c_whhdvj）", narrowClipBP, r.whereName()))
			continue
		}
		ok := true
		for _, need := range []string{"overflow: hidden", "text-overflow: ellipsis", "white-space: nowrap"} {
			if !strings.Contains(r.body, need) {
				probs = append(probs, fmt.Sprintf("≤480px 的 .ag-row .t2 .tx 规则少了 %s——.tx 压不进 .t2 的宽度，后台行 meta 照旧右缘硬切（c_whhdvj）", need))
				ok = false
			}
		}
		has = has || ok
	}
	if !has {
		probs = append(probs, "≤480px 块里没有 .ag-row .t2 .tx 省略号规则——手机宽后台行 meta 重新右缘硬切（规则被删或只剩注释）（c_whhdvj）")
	}
	// G
	if fn := funcBody(mainScriptOf(page), "function renderAgList() {"); !strings.Contains(fn, "tx.className = 'tx';") ||
		!strings.Contains(fn, "t2.appendChild(tx);") || strings.Contains(fn, "t2.textContent") {
		probs = append(probs, "renderAgList 不再把 meta 包进 span.tx——裸文本节点上省略号不生效，.ag-row .t2 .tx 规则永远不命中（c_whhdvj）")
	}
	// D
	return append(probs, goldenDiff(baseRuleTexts(styleRules(page), ".t2"), agentsBaseGolden)...)
}

// hooksFilterProblems returns one entry per broken piece of the audit filter
// fix (H/I/J/D above); empty means the page is in the good state.
func hooksFilterProblems(page []byte) []string {
	var probs []string
	rules := styleRules(page)
	basis, floor, title, shrink := -1.0, -1.0, -1.0, -1.0
	cap, hkSeen := "", false
	for _, r := range rules {
		if r.media != narrowClipBP {
			continue
		}
		switch r.sel {
		case "#hk-filter":
			hkSeen, cap = true, cssDecl(r.body, "max-width")
			if v, ok := cssPxOf(cssDecl(r.body, "flex-basis")); ok {
				basis = v
			}
			if v, ok := cssPxOf(cssDecl(r.body, "min-width")); ok {
				floor = v
			}
		case "#hooks .pane-bar .ch-l":
			if v, ok := cssPxOf(cssDecl(r.body, "min-width")); ok {
				title = v
			}
		case "#hooks .pane-bar .ch-r":
			if s := cssShrinkOf(r.body); s > shrink {
				shrink = s
			}
		}
	}
	if basis < 0 { // H
		probs = append(probs, "≤480px 块里的 #hk-filter 没有了 px 的 flex-basis 起步宽度——过滤框退回按上限取宽，占位符末字重新被切一半（c_whhdvj）")
	} else if basis < hkPlaceholderNeed {
		probs = append(probs, fmt.Sprintf("≤480px 的 #hk-filter 起步宽度 %.0fpx，放不下占位符（连清除钮预留与边框内边距要 %.0fpx）——末字重新被切一半（c_whhdvj）", basis, hkPlaceholderNeed))
	}
	if hkSeen && basis >= 0 { // H：起步宽度要真的生效，共享的 38vw 上限须在这条规则里解除
		if v, ok := cssPxOf(cap); cap != "none" && (!ok || v < basis) {
			probs = append(probs, fmt.Sprintf("≤480px 的 #hk-filter 没有解除块里共享的 38vw 上限（max-width: %q）——366px 以下 38vw 不足 %.0fpx，占位符与计数无关地再被切一次；起步宽度由收缩接管，写 max-width: none（c_whhdvj）", cap, hkPlaceholderNeed))
		}
	}
	if floor < 0 { // H
		probs = append(probs, "≤480px 的 #hk-filter 少了 min-width 下限——行宽不够时过滤框会缩没（计数「128 行 · 3 新行」在 320px 下缩到 3px）（c_whhdvj）")
	} else if floor > basis && basis >= 0 {
		probs = append(probs, fmt.Sprintf("≤480px 的 #hk-filter 下限 %.0fpx 高过起步宽度 %.0fpx——过滤框永不收缩，计数一宽就盖到标题上（c_whhdvj）", floor, basis))
	} else if floor < hkFilterFloor {
		probs = append(probs, fmt.Sprintf("≤480px 的 #hk-filter 下限 %.0fpx 低于 %.0fpx——行宽不够时过滤框缩成了摆设（c_whhdvj）", floor, hkFilterFloor))
	}
	if title < 32 { // I
		probs = append(probs, "≤480px 块里 #hooks .pane-bar .ch-l 的 min-width 不足 32px（或规则没了）——「审计」两字重新让位，被过滤框盖住（c_whhdvj）")
	}
	if shrink < 1 { // I
		probs = append(probs, "≤480px 块里 #hooks .pane-bar .ch-r 不再可缩（flex-shrink ≥ 1 的规则没了）——行宽不够时过滤框让不了位，右簇整体出屏（c_whhdvj）")
	}
	// J
	pageStr := string(page)
	if !strings.Contains(pageStr, `placeholder="按 hook 名过滤…"`) {
		probs = append(probs, fmt.Sprintf("#hk-filter 的占位符不再是「按 hook 名过滤…」——起步宽度是按它量的（要 %.0fpx），换文案须无头重量并同步 hkPlaceholderNeed（c_whhdvj）", hkPlaceholderNeed))
	}
	if bar := elementHTML(pageStr, `<section id="hooks"`, `</section>`); !strings.Contains(bar, `<input id="hk-filter" type="search"`) {
		probs = append(probs, "#hooks 里不见了 #hk-filter——起步宽度与让位规则成了死代码（c_whhdvj）")
	}
	// D
	return append(probs, goldenDiff(baseRuleTexts(rules, "#hk-filter", ".pane-bar", ".ch-l", ".ch-r", ".pane-title"), hooksBaseGolden)...)
}

// TestWeb_PageNarrowClip is the GOOD state: the embedded page as shipped
// satisfies every group. The paired Detect* test proves each group goes red
// on constructed corruption.
func TestWeb_PageNarrowClip(t *testing.T) {
	for _, g := range []struct {
		name  string
		probs func([]byte) []string
	}{
		{"composer", composerNarrowProblems},
		{"后台行", agentsMetaProblems},
		{"审计栏", hooksFilterProblems},
	} {
		if probs := g.probs(webPage); len(probs) > 0 {
			t.Errorf("手机宽截断守卫（%s）对当前页面报红（好样本应绿）：\n%s", g.name, strings.Join(probs, "\n"))
		}
	}
}

// TestWeb_NarrowClipGuardDetects: constructed regressions, one per failure
// shape the guard exists for. Every case transforms the real page (no fixture
// files — the guard can never rot behind a stale sample) and must both
// actually change it and go red naming the lost piece.
func TestWeb_NarrowClipGuardDetects(t *testing.T) {
	page := string(webPage)
	const (
		modelRule = "#model-tag { max-width: 24vw; flex: none; }"
		wsRule    = "#ws-chip { max-width: 44vw; min-width: 0; }"
		agRule    = ".ag-row .t2 .tx { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }"
		hkRule    = "#hk-filter { flex-basis: 142px; min-width: 96px; max-width: none; }"
		hkTitle   = "#hooks .pane-bar .ch-l { min-width: 32px; }"
		hkCluster = "#hooks .pane-bar .ch-r { flex: 0 1 auto; }"
	)
	for _, tc := range []struct {
		name, from, to, want string
		probs                func([]byte) []string
	}{
		// ---- composer ----
		{name: "模型 chip 刚性被删", from: modelRule, to: "#model-tag { max-width: 24vw; }", want: "flex: none", probs: composerNarrowProblems},
		{
			// 规则被删、只在注释里留了原文：搜原始页面会命中注释，规则其实已经不在了。
			name: "刚性规则只剩注释", from: modelRule, to: "/* " + modelRule + " */", want: "没有带 flex: none 的 #model-tag", probs: composerNarrowProblems,
		},
		{name: "刚性规则没了上限", from: modelRule, to: "#model-tag { flex: none; }", want: "没了 vw 上限", probs: composerNarrowProblems},
		{name: "上限被放宽回 38vw", from: modelRule, to: "#model-tag { max-width: 38vw; flex: none; }", want: "超过 24vw", probs: composerNarrowProblems},
		{name: "工作区 chip 不再让位", from: wsRule, to: "#ws-chip { max-width: 44vw; }", want: "少了 min-width: 0", probs: composerNarrowProblems},
		{
			name: "桌面 #model-tag > span 丢了 min-width",
			from: "#model-tag > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }",
			to:   "#model-tag > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }",
			want: "桌面基线少了或改了", probs: composerNarrowProblems,
		},
		{
			name: "桌面 #ws-chip 上限被顺手改", from: "font-size: 13px; max-width: 40%; }", to: "font-size: 13px; max-width: 30%; }",
			want: "桌面基线少了或改了", probs: composerNarrowProblems,
		},
		{
			name: "#model-tag 规则抄进别的断点", from: "@media (max-width: 640px) {", to: "@media (max-width: 640px) {\n" + modelRule,
			want: "@media (max-width: 640px)", probs: composerNarrowProblems,
		},
		{
			name: "模型 chip 文字不再放进 span", from: "modelTag.appendChild(t);", to: "modelTag.textContent = t.textContent;",
			want: "renderModelChip 不再把文字放进 span", probs: composerNarrowProblems,
		},
		{
			name: "工作区 chip 的 caret 被摘出标记", from: `<span id="ws-chip-n">选择工作区</span><svg class="ic caret" aria-hidden="true">`,
			to:   `<span id="ws-chip-n">选择工作区</span>`,
			want: "#ws-chip 的标记不再是", probs: composerNarrowProblems,
		},
		// ---- 后台行 ----
		{name: "后台行省略号规则被删", from: agRule + "\n", to: "", want: "没有 .ag-row .t2 .tx 省略号规则", probs: agentsMetaProblems},
		{name: "省略号规则只剩注释", from: agRule, to: "/* " + agRule + " */", want: "没有 .ag-row .t2 .tx 省略号规则", probs: agentsMetaProblems},
		{name: "省略号规则少了 nowrap", from: agRule, to: ".ag-row .t2 .tx { overflow: hidden; text-overflow: ellipsis; }", want: "少了 white-space: nowrap", probs: agentsMetaProblems},
		{
			name: "meta 退回裸文本", from: "tx.textContent = (s.type || '?')", to: "t2.textContent = (s.type || '?')",
			want: "renderAgList 不再把 meta 包进 span.tx", probs: agentsMetaProblems,
		},
		{
			name: "桌面 .mem-row .t2 .tx 被顺手改", from: ".mem-row .t2 .tx { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }",
			to:   ".mem-row .t2 .tx { overflow: hidden; }",
			want: "桌面基线少了或改了", probs: agentsMetaProblems,
		},
		// ---- 审计栏 ----
		{name: "起步宽度不够占位符", from: hkRule, to: "#hk-filter { flex-basis: 128px; min-width: 96px; max-width: none; }", want: "放不下占位符", probs: hooksFilterProblems},
		{name: "起步宽度没了", from: hkRule, to: "#hk-filter { min-width: 96px; max-width: none; }", want: "没有了 px 的 flex-basis", probs: hooksFilterProblems},
		{name: "少了收缩下限", from: hkRule, to: "#hk-filter { flex-basis: 142px; max-width: none; }", want: "少了 min-width 下限", probs: hooksFilterProblems},
		{name: "下限高过起步宽度", from: hkRule, to: "#hk-filter { flex-basis: 142px; min-width: 160px; max-width: none; }", want: "高过起步宽度", probs: hooksFilterProblems},
		{name: "下限低成了摆设", from: hkRule, to: "#hk-filter { flex-basis: 142px; min-width: 40px; max-width: none; }", want: "低于 96px", probs: hooksFilterProblems},
		{
			// 块里更早那条共享的 38vw 上限原样在：起步宽度没解除它，366px 以下就被钳回去。
			name: "38vw 上限没解除", from: hkRule, to: "#hk-filter { flex-basis: 142px; min-width: 96px; }",
			want: "38vw 上限", probs: hooksFilterProblems,
		},
		{name: "上限又写成 vw", from: hkRule, to: "#hk-filter { flex-basis: 142px; min-width: 96px; max-width: 30vw; }", want: "38vw 上限", probs: hooksFilterProblems},
		{name: "px 上限低于起步宽度", from: hkRule, to: "#hk-filter { flex-basis: 142px; min-width: 96px; max-width: 128px; }", want: "38vw 上限", probs: hooksFilterProblems},
		{name: "标题重新让位", from: hkTitle + "\n", to: "", want: "「审计」两字重新让位", probs: hooksFilterProblems},
		{name: "右簇不再可缩", from: hkCluster + "\n", to: "", want: "不再可缩", probs: hooksFilterProblems},
		{
			name: "桌面 #hk-filter 基线被顺手改", from: "#hk-filter { flex: 0 1 200px; width: 200px; }",
			to:   "#hk-filter { flex: 0 1 142px; width: 142px; }",
			want: "桌面基线少了或改了", probs: hooksFilterProblems,
		},
		{
			name: "占位符换了文案没重量", from: `placeholder="按 hook 名过滤…"`, to: `placeholder="按 hook 名称过滤审计行…"`,
			want: "换文案须无头重量", probs: hooksFilterProblems,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			corrupt := strings.Replace(page, tc.from, tc.to, 1)
			if corrupt == page {
				t.Fatalf("锚点漂了：%q 在页面上不存在——换仍存在的锚点", tc.from)
			}
			probs := tc.probs([]byte(corrupt))
			if len(probs) == 0 {
				t.Fatalf("破坏后未检出——断言对这种形状是空的")
			}
			if !strings.Contains(strings.Join(probs, "\n"), tc.want) {
				t.Errorf("失败信息应点名 %q，得：%s", tc.want, strings.Join(probs, "\n"))
			}
		})
	}

	// 规则整条搬家：规则在页面上还在，只是换了块。「字符串在场」式断言对此是绿的，
	// 所以位置必须单独断——窄屏规则搬到桌面（改了桌面），后台行规则同理。
	t.Run("刚性规则搬到桌面", func(t *testing.T) {
		moved := strings.Replace(page, modelRule+"\n", "", 1)
		if moved == page {
			t.Fatalf("锚点漂了：%q 在页面上不存在", modelRule)
		}
		moved = strings.Replace(moved, "</style>", modelRule+"\n</style>", 1)
		probs := composerNarrowProblems([]byte(moved))
		joined := strings.Join(probs, "\n")
		for _, want := range []string{"没有带 flex: none 的 #model-tag", "桌面基线多出这条"} {
			if !strings.Contains(joined, want) {
				t.Errorf("规则搬到桌面应报 %q，得：%s", want, joined)
			}
		}
	})
	t.Run("后台行省略号规则搬到桌面", func(t *testing.T) {
		moved := strings.Replace(page, agRule+"\n", "", 1)
		if moved == page {
			t.Fatalf("锚点漂了：%q 在页面上不存在", agRule)
		}
		moved = strings.Replace(moved, "</style>", agRule+"\n</style>", 1)
		probs := agentsMetaProblems([]byte(moved))
		joined := strings.Join(probs, "\n")
		for _, want := range []string{"只许在 @media (max-width: 480px) 块", "没有 .ag-row .t2 .tx 省略号规则"} {
			if !strings.Contains(joined, want) {
				t.Errorf("规则搬到桌面应报 %q，得：%s", want, joined)
			}
		}
	})

	// 反向：调参与载体都不变的事不许误红——工作区 chip 的 caret 收不收、上限往小调，
	// 是别的卡可以自由动的调参。
	t.Run("调参不误红", func(t *testing.T) {
		tuned := strings.Replace(page, modelRule, "#model-tag { max-width: 20vw; flex: none; }", 1)
		tuned = strings.Replace(tuned, "#ws-chip .caret { display: none; }", "", 1)
		if tuned == page {
			t.Fatalf("锚点漂了：%q 在页面上不存在", modelRule)
		}
		if probs := composerNarrowProblems([]byte(tuned)); len(probs) > 0 {
			t.Errorf("上限往小调、caret 不收都不破坏修法，守卫不该红，得：%s", strings.Join(probs, "\n"))
		}
	})
}

// TestWeb_StyleRules pins the helper every group leans on: rules are found by
// offset, so the base copy and the in-block copy of one text are two rules,
// each tagged with its own location; comments never open a rule; and two
// byte-identical sibling blocks each keep their own rules.
func TestWeb_StyleRules(t *testing.T) {
	page := []byte(`<style>
  #a { color: red; } /* #ghost { color: blue; } */
  @media (max-width: 480px) {
    #a { flex: none; }
  }
  @media (max-width: 480px) {
    #a { flex: none; }
  }
  @media (prefers-reduced-motion: reduce) { .x { transition: none; } }
</style><script>function renderBody(){}</script>`)
	var got []string
	for _, r := range styleRules(page) {
		where := "base"
		if r.media != "" {
			where = r.media
		}
		got = append(got, r.sel+" @ "+where)
	}
	want := []string{"#a @ base", "#a @ @media (max-width: 480px)", "#a @ @media (max-width: 480px)", ".x @ @media (prefers-reduced-motion: reduce)"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("styleRules = %q, want %q", got, want)
	}
	if styleRules([]byte("<script>@media (a) { #b { } }</script>")) != nil {
		t.Error("没有 <style> 块时应返回 nil，而不是把脚本里的规则当成样式")
	}
}

// TestWeb_CssDeclPx pins cssDecl / cssPxOf / cssShrinkOf: the property name is
// matched whole (min-width is not width), px is a unit not a suffix, and the
// flex shorthand's second field is the shrink.
func TestWeb_CssDeclPx(t *testing.T) {
	body := " flex: 0 1 auto; width: 18px; max-width: 24vw; min-width: 0; "
	for prop, want := range map[string]string{
		"width": "18px", "min-width": "0", "max-width": "24vw", "flex": "0 1 auto", "height": "",
	} {
		if got := cssDecl(body, prop); got != want {
			t.Errorf("cssDecl(%q, %q) = %q, want %q", body, prop, got, want)
		}
	}
	for v, want := range map[string]float64{"18px": 18, "142px": 142, "24vw": 0, "18": 0, "": 0} {
		if got, ok := cssPxOf(v); ok != (v == "18px" || v == "142px") || got != want {
			t.Errorf("cssPxOf(%q) = %v, %v", v, got, ok)
		}
	}
	for body, want := range map[string]float64{
		" flex: 0 1 auto; ": 1, " flex: none; ": 0, " flex: 1; ": 1, " flex: 0 0 128px; ": 0,
		" flex-shrink: 2; ": 2, " width: 9px; ": -1,
	} {
		if got := cssShrinkOf(body); got != want {
			t.Errorf("cssShrinkOf(%q) = %v, want %v", body, got, want)
		}
	}
}
