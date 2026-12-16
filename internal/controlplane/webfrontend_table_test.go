package controlplane

// 手机宽表格分列（卡 c_wmiifc）：对话里 Markdown 表格的短列在 ≤480px 不再被压碎。
//
// 症状（page-review 镜头 13/27，390px）：表头「待办数」竖排三行、首列 billing/invoice
// 断成 billing + /invoi、hash 列劈成两段。成因：基线给每个单元格 overflow-wrap:anywhere，
// 列的 min-content 趋近 1 字符，自动表格布局在表宽超过容器时把短列压到最小。
//
// 纯 CSS 修不了（本卡在无头 Chrome 里对 18 种表形实测过）：CSS 选不出「这一格内容
// 多长」。只给 th 加 nowrap，首列照样被压；按位置写（首列/末列 nowrap）会在别的表形
// 上造出新问题——长路径首列把后面的列挤出首屏，hash + 文本的表把文本列挤成每行 2 字
// 的竖条；而一律 break-word 又等于所有长串都不折，同样把文本列挤出首屏。所以分两层：
// mdCols（页面脚本）渲染后按内容给 th/td 打 md-tok / md-wrap / md-brk，≤480px 块里的
// 三条规则只对类生效，桌面不命中任何新规则。
//
// 断言分四组，缺一组另三组就成了死规则或无类名的空转：
//
//	A 窄屏规则在场，且在断点块内；
//	B 桌面基线不动：.md-tbl 横滚容器与单元格基线规则（含 overflow-wrap:anywhere）留在
//	  所有 @media 块外（抄进 640px/1199px 块同样改桌面/平板形态），.md-brk 在窄屏块里
//	  除下限外不得被改写——让位的长串仍靠基线的 anywhere 折行；也不许出现绕过类别的
//	  th/td 一刀切规则；
//	C 打标器在场且接线：类名在 CSS 与 JS 两侧一一对应，renderBody 渲染后调 mdCols。
//	D 横滚提示在场且接线（c_tpeyqk）：横滚容器拍过了，但手机上溢出时没有任何「右边还有」
//	  的线索——覆盖式滚动条不出现，齐边切掉的 hash 看起来就是完整的一列。承重的是右缘
//	  渐隐，细滚动条是第二道线索；两条都在基线（不在断点块），mdHint 按几何打
//	  md-scroll-r / md-scroll-l，滚到尽头摘掉。
//
// 静态断言管不到分类阈值与真实折行，那部分由 scripts/web-page-review.sh 的镜头 13/27
// （390px）与 06/20（1440px 零变化）人眼过目；表格的横滚几何读数进 manifest 的
// shots[].mdtable（sw / cw，手机宽还能量到「能滚到末列」）。

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// narrowTableRules：≤480px 块里的三条分列规则，原文即 webfrontend.html 里的整条。
var narrowTableRules = []struct{ what, rule string }{
	{"短格/表头不折", ".md-tbl .md-tok { white-space: nowrap; }"},
	{"文本按词折", ".md-tbl .md-wrap { overflow-wrap: break-word; }"},
	{"折行列下限", ".md-tbl .md-wrap, .md-tbl .md-brk { min-width: calc(4em + 20px); }"},
}

// tableBaseRules：桌面基线，本卡一字未动。
var tableBaseRules = []string{
	".md-tbl { max-width: 100%; overflow-x: auto; margin: 6px 0; }",
	".md-tbl th, .md-tbl td { padding: 4px 10px; text-align: left; vertical-align: top;\n" +
		"    border-bottom: 1px solid var(--seek-line); white-space: normal; overflow-wrap: anywhere; }",
}

// mdCellClasses：mdCols 打的三个分列类（md-tbl 是渲染器自己的横滚容器，不算）。
var mdCellClasses = []string{"md-tok", "md-wrap", "md-brk"}

// mdHintClasses：横滚提示的两个状态类（c_tpeyqk）。刻意不进窄屏块——「右边还有内容」
// 这件事与宽度无关：桌面上溢出的表同样需要线索，桌面常态的表不溢出、类根本不出现。
var mdHintClasses = []string{"md-scroll-r", "md-scroll-l"}

// tableHintRules：横滚提示的基线规则（细滚动条 + 右缘渐隐），原文即页面里的整条。
var tableHintRules = []string{
	".md-tbl::-webkit-scrollbar { height: 8px; }",
	".md-tbl::-webkit-scrollbar-thumb { background: var(--seek-line-focus); border-radius: 999px; }",
	".md-tbl.md-scroll-r { -webkit-mask-image: linear-gradient(to right, rgba(0,0,0,1) calc(100% - 28px), transparent);\n" +
		"                         mask-image: linear-gradient(to right, rgba(0,0,0,1) calc(100% - 28px), transparent); }",
	".md-tbl.md-scroll-l { -webkit-mask-image: linear-gradient(to right, transparent, rgba(0,0,0,1) 28px);\n" +
		"                        mask-image: linear-gradient(to right, transparent, rgba(0,0,0,1) 28px); }",
}

// overlayTrapRE 认「.md-tbl 的规则体里写了 scrollbar-width / scrollbar-color」。
// 这是能把整套提示一次废掉的写法（c_tpeyqk 返工轮实测）：两条并存时 Chrome 按标准属性
// 走 overlay 条——自绘 ::-webkit-scrollbar 整条被忽略，macOS 上不滚不出现，无头截图里
// 连一格像素都没有。想画经典条只能二选一。
var overlayTrapRE = regexp.MustCompile(`\.md-tbl[^{}]*\{[^}]*scrollbar-(?:width|color)`)

var (
	// 一条规则：selector { body }，selector 点名 .md-brk。
	mdBrkRuleRE = regexp.MustCompile(`[^{}]*\.md-brk[^{}]*\{[^}]*\}`)
	// 不分类别的单元格规则——绕过 mdCols，回到一刀切。
	bareCellRuleRE = regexp.MustCompile(`\.md-tbl (?:th|td)\b[^{]*\{`)
	// 窄屏块里出现的一切 .md-* 类名。
	mdClassRE = regexp.MustCompile(`\.md-[a-z]+`)
	// 主脚本里写成字符串字面量的 'md-*' 类名（mdCols 打类用的形状）。
	mdClassLitRE = regexp.MustCompile(`'(md-[a-z]+)'`)
	// @media 开块；只扫 <style> 块且先剥注释（cssCommentRE，webfrontend_test.go）
	// 再配对——下面的正则与「规则/类名在场」只认代码，注释里提到不算数。
	mediaOpenRE = regexp.MustCompile(`@media[^{]*\{`)
)

// TestWeb_MediaBlocksScope pins the helper the B group leans on: same-named
// blocks are all returned, and comment text (in CSS or in a <script>) can
// neither open a block nor unbalance the brace matching. Synthetic input on
// purpose — this is the helper's own contract, not a page sample.
func TestWeb_MediaBlocksScope(t *testing.T) {
	page := []byte("<style>/* 注释里提到 @media (max-width: 1px) { 还带一个不成对的花括号 } */\n" +
		"@media (max-width: 480px) { .a { color: red; } }\n" +
		"/* 另一段注释：}\n */\n" +
		"@media (prefers-reduced-motion: reduce) { .b { } }\n" +
		"@media (prefers-reduced-motion: reduce) { .c { } }\n" +
		"</style>\n<script>/* @media (x) { */ const s = '@media (y) {';</script>")
	var got []string
	for _, b := range mediaBlocks(page) {
		got = append(got, strings.Join(strings.Fields(b), " "))
	}
	want := []string{
		"@media (max-width: 480px) { .a { color: red; }",
		"@media (prefers-reduced-motion: reduce) { .b { }",
		"@media (prefers-reduced-motion: reduce) { .c { }",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("mediaBlocks 应只返回 <style> 里剥注释后的三段真块（两段同名都要在），得 %d 段：\n%s", len(got), strings.Join(got, "\n"))
	}
	if mediaBlocks([]byte("<script>@media (a) {</script>")) != nil {
		t.Error("没有 <style> 块时应返回 nil，而不是把脚本里的 @media 当成块")
	}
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

// chatTableNarrowProblems returns one entry per broken piece of the narrow
// table rule (A/B/C above); empty means the page is in the good state.
func chatTableNarrowProblems(page []byte) []string {
	var probs []string
	const bp = "@media (max-width: 480px)"
	block, err := cssBlockAt(string(page), bp)
	if err != nil {
		return []string{"≤480px 断点块不在场——手机宽表格分列规则无处安放（c_wmiifc）"}
	}
	narrow := cssCommentRE.ReplaceAllString(block, " ")

	// A
	for _, r := range narrowTableRules {
		if !strings.Contains(narrow, r.rule) {
			probs = append(probs, fmt.Sprintf("≤480px 块丢了「%s」规则 %q——手机宽表格的短列重新被压碎（c_wmiifc）", r.what, r.rule))
		}
	}

	// B
	code := cssCommentRE.ReplaceAllString(string(page), " ") // 只认代码：注释里留着基线原文不算在场
	for _, base := range tableBaseRules {
		if !strings.Contains(code, base) {
			probs = append(probs, fmt.Sprintf("表格基线规则漂了 %q——本卡不动桌面基线；要改须另立卡并同步本断言（c_wmiifc）", base))
		}
	}
	for _, mb := range mediaBlocks(page) { // 已剥注释
		for _, base := range tableBaseRules {
			if strings.Contains(mb, base) {
				probs = append(probs, fmt.Sprintf("表格基线规则 %q 跑进了 @media 块——桌面或平板的表格形态被改（c_wmiifc）", base))
			}
		}
	}
	for _, m := range mdBrkRuleRE.FindAllString(narrow, -1) {
		if body, ok := strings.CutSuffix(m[strings.LastIndex(m, "{")+1:], "}"); ok &&
			(strings.Contains(body, "white-space") || strings.Contains(body, "overflow-wrap")) {
			probs = append(probs, fmt.Sprintf("≤480px 块改写了 .md-brk 的折行属性 %q——让位的长串（hash/路径）必须继续吃基线的 overflow-wrap:anywhere（c_wmiifc）", m))
		}
	}
	if m := bareCellRuleRE.FindString(narrow); m != "" {
		probs = append(probs, fmt.Sprintf("≤480px 块出现不分类别的单元格规则 %q——绕过 mdCols 的类别等于回到一刀切（c_wmiifc）", m))
	}

	// C
	js := mainScriptOf(page)
	if js == "" {
		return append(probs, "主脚本块（含 renderBody）不在场——mdCols 无处接线（c_wmiifc）")
	}
	if !strings.Contains(js, "function mdCols(") {
		probs = append(probs, "主脚本丢了 function mdCols——窄屏规则全靠它打类，没有它三条规则一条也不命中（c_wmiifc）")
	}
	if !strings.Contains(js, "seekMD.render(el, text); mdCols(el); }") {
		probs = append(probs, "renderBody 渲染后没有调 mdCols(el)——mdCols 在场但不接线，表格单元格仍然没有类（c_wmiifc）")
	}
	known := map[string]bool{"md-tbl": true}
	for _, cls := range mdCellClasses {
		inCSS, inJS := strings.Contains(narrow, ".md-tbl ."+cls), strings.Contains(js, "'"+cls+"'")
		known[cls] = true
		switch {
		case inCSS && !inJS:
			probs = append(probs, fmt.Sprintf("窄屏规则用到 .%s 但 mdCols 不再打这个类——该规则永远不命中（c_wmiifc）", cls))
		case inJS && !inCSS:
			probs = append(probs, fmt.Sprintf("mdCols 仍打 .%s 但 ≤480px 块没有它的规则——这一类退回基线的 anywhere（c_wmiifc）", cls))
		}
	}

	// D 横滚提示在场且接线（c_tpeyqk）：手机宽收尾的长串列仍靠横滚，横滚本身拍过，
	// 缺的是「右边还有内容」的线索——覆盖式滚动条不常显，齐边切掉的 64 位 hash 看起来
	// 就是完整的一列。承重的是右缘渐隐（按几何打类，滚到尽头摘掉），细滚动条是第二道线索。
	// 规则在基线不在断点块：桌面上溢出的表同样需要线索，桌面常态的表不溢出、两条都不出现。
	for _, cls := range mdHintClasses {
		known[cls] = true
		// 两个类常常叠在同一条选择器上（.md-tbl.md-scroll.md-scroll-l），所以按类名
		// 后接 { 的尾巴认领，而不是拼整条 ".md-tbl."+cls。
		if !strings.Contains(code, "."+cls+" {") {
			probs = append(probs, fmt.Sprintf("基线丢了横滚提示类 .%s 的规则——手机宽表格右缘又被齐边切断、没有任何「右边还有」的线索（c_tpeyqk）", cls))
		}
		if !strings.Contains(js, "'"+cls+"'") {
			probs = append(probs, fmt.Sprintf("主脚本不再打横滚提示类 '.%s'——渐隐规则永远不命中，收尾列继续被硬切（c_tpeyqk）", cls))
		}
	}
	for _, rule := range tableHintRules {
		if !strings.Contains(code, rule) {
			probs = append(probs, fmt.Sprintf("横滚提示基线规则漂了 %q——细滚动条或右缘渐隐没了，窄屏读者又以为内容就这么多（c_tpeyqk）", rule))
		}
	}
	for _, mb := range mediaBlocks(page) { // 已剥注释
		for _, rule := range tableHintRules {
			if strings.Contains(mb, rule) {
				probs = append(probs, fmt.Sprintf("横滚提示规则 %q 跑进了 @media 块——提示只对窄屏生效，桌面上溢出的表重新没有线索（c_tpeyqk）", rule))
			}
		}
	}
	// 标准滚动条属性会静默废掉自绘条（c_tpeyqk 返工轮：写了 scrollbar-width/color 之后
	// ::-webkit-scrollbar 整条被忽略，overlay 条在无头截图里一格像素都不画）。
	if m := overlayTrapRE.FindString(code); m != "" {
		probs = append(probs, fmt.Sprintf(".md-tbl 的规则体里写了标准滚动条属性 %q——与 ::-webkit-scrollbar 自绘并存时 Chrome 整条忽略自绘规则，退回不滚不出现的 overlay 条（c_tpeyqk）", m))
	}
	if !strings.Contains(js, "function mdHint(") {
		probs = append(probs, "主脚本丢了 function mdHint——渐隐按几何打类全靠它，没有它类永远不打、右缘没有任何提示（c_tpeyqk）")
	}
	// 接线两处都要（mdCols 渲染后初见即算一次，window resize 经 mdHintAll 重算一次）：
	// 只认 "mdHint(w)" 在场不够，mdHintAll 自己就带着它。
	if !strings.Contains(js, "mdHint(w);") || strings.Count(js, "mdHint(w);") < 2 {
		probs = append(probs, "mdCols 渲染后没有调 mdHint(w)（或 resize 的 mdHintAll 没接线）——mdHint 在场但不接线，表格横滚状态类永远不打（c_tpeyqk）")
	}
	if !strings.Contains(js, "addEventListener('scroll', () => mdHint(w)") {
		probs = append(probs, "表格容器没挂 scroll 监听——滚动到尽头后右缘渐隐不会摘掉，读者看不到「到头了」（c_tpeyqk）")
	}
	for _, m := range mdClassRE.FindAllString(narrow, -1) {
		if !known[strings.TrimPrefix(m, ".")] {
			probs = append(probs, fmt.Sprintf("≤480px 块出现未知表格类 %q——不在 mdCellClasses 里，要么是笔误要么漏了断言（c_wmiifc）", m))
		}
	}
	for _, m := range mdClassLitRE.FindAllStringSubmatch(js, -1) {
		if !known[m[1]] {
			probs = append(probs, fmt.Sprintf("主脚本打了未知表格类 '.%s'——≤480px 块没有它的规则，这一类静默退回基线（c_wmiifc）", m[1]))
		}
	}
	return probs
}

// TestWeb_PageChatTableNarrowCols is the GOOD state: the embedded page as
// shipped satisfies all three groups. The paired Detect* test proves each
// group goes red on constructed corruption.
func TestWeb_PageChatTableNarrowCols(t *testing.T) {
	if probs := chatTableNarrowProblems(webPage); len(probs) > 0 {
		t.Errorf("手机宽表格分列守卫对当前页面报红（好样本应绿）：\n%s", strings.Join(probs, "\n"))
	}
}

// TestWeb_ChatTableNarrowGuardDetects: constructed regressions, one per
// failure shape the guard exists for. Every case transforms the real page
// (no fixture files — the guard can never rot behind a stale sample) and
// must both actually change it and go red naming the lost piece.
func TestWeb_ChatTableNarrowGuardDetects(t *testing.T) {
	page := string(webPage)
	for _, tc := range []struct{ name, from, to, want string }{
		{
			name: "短格不折规则被删",
			from: ".md-tbl .md-tok { white-space: nowrap; }\n", to: "",
			want: ".md-tbl .md-tok { white-space: nowrap; }",
		},
		{
			name: "折行列丢了下限",
			from: ".md-tbl .md-wrap, .md-tbl .md-brk { min-width: calc(4em + 20px); }", to: "",
			want: "折行列下限",
		},
		{
			name: "基线丢了 anywhere",
			from: "white-space: normal; overflow-wrap: anywhere; }",
			to:   "white-space: normal; overflow-wrap: break-word; }",
			want: "overflow-wrap: anywhere",
		},
		{
			name: "横滚容器被收走",
			from: ".md-tbl { max-width: 100%; overflow-x: auto; margin: 6px 0; }",
			to:   ".md-tbl { margin: 6px 0; }",
			want: "overflow-x: auto",
		},
		{
			// 基线被删、只在注释里留了原文：搜原始页面会命中注释，基线其实已经不在了。
			name: "基线被删只剩注释",
			from: tableBaseRules[1],
			to:   "/* " + tableBaseRules[1] + " */",
			want: "本卡不动桌面基线",
		},
		{
			name: "让位的长串被改成不折",
			from: ".md-tbl .md-wrap, .md-tbl .md-brk { min-width: calc(4em + 20px); }",
			to: ".md-tbl .md-wrap, .md-tbl .md-brk { min-width: calc(4em + 20px); }\n" +
				"    .md-tbl .md-brk { white-space: nowrap; }",
			want: ".md-brk 的折行属性",
		},
		{
			name: "退回不分类别的一刀切",
			from: ".md-tbl .md-tok { white-space: nowrap; }",
			to:   ".md-tbl th, .md-tbl td { white-space: nowrap; }",
			want: "不分类别的单元格规则",
		},
		{
			name: "打标器掉线",
			from: "seekMD.render(el, text); mdCols(el); }",
			to:   "seekMD.render(el, text); }",
			want: "没有调 mdCols(el)",
		},
		{
			name: "CSS 出现未知类名",
			from: ".md-tbl .md-wrap { overflow-wrap: break-word; }",
			to:   ".md-tbl .md-text { overflow-wrap: break-word; }",
			want: ".md-text",
		},
		{
			name: "CSS 整类改名 JS 没跟",
			from: ".md-tbl .md-tok { white-space: nowrap; }",
			to:   ".md-tbl .md-keep { white-space: nowrap; }",
			want: "mdCols 仍打 .md-tok",
		},
		{
			name: "基线被抄进别的断点",
			from: "@media (max-width: 640px) {",
			to:   "@media (max-width: 640px) {\n" + tableBaseRules[1],
			want: "跑进了 @media 块",
		},
		{
			name: "注释里提到类名不算在场",
			from: ".md-tbl .md-tok { white-space: nowrap; }",
			to:   "/* .md-tbl .md-tok { white-space: nowrap; } */",
			want: "短格/表头不折",
		},
		{
			name: "JS 改了类名 CSS 没跟",
			from: "'md-brk'", to: "'md-yield'",
			want: ".md-yield",
		},
		{
			// c_tpeyqk 的形状：横滚还在，但「右边还有内容」的线索被收走。
			name: "细滚动条规则被删",
			from: ".md-tbl::-webkit-scrollbar { height: 8px; }\n", to: "",
			want: ".md-tbl::-webkit-scrollbar { height: 8px; }",
		},
		{
			name: "右缘渐隐规则被删",
			from: tableHintRules[2],
			to:   "",
			want: "横滚提示基线规则漂了",
		},
		{
			// 返工轮实测的静默失效形状：加一条标准属性就把自绘条整条废掉。
			name: "标准滚动条属性废掉自绘条",
			from: ".md-tbl::-webkit-scrollbar { height: 8px; }",
			to: ".md-tbl { scrollbar-width: thin; }\n" +
				"  .md-tbl::-webkit-scrollbar { height: 8px; }",
			want: "标准滚动条属性",
		},
		{
			name: "渐隐不打类",
			from: "function mdHint(", to: "function mdHintX(",
			want: "function mdHint",
		},
		{
			name: "渐隐不接线",
			from: "    mdHint(w);\n", to: "",
			want: "没有调 mdHint(w)",
		},
		{
			name: "细滚动条基线规则被删",
			from: tableHintRules[0] + "\n",
			to:   "",
			want: "横滚提示基线规则漂了",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			corrupt := strings.Replace(page, tc.from, tc.to, 1)
			if corrupt == page {
				t.Fatalf("锚点漂了：%q 在页面上不存在——换仍存在的锚点", tc.from)
			}
			probs := chatTableNarrowProblems([]byte(corrupt))
			if len(probs) == 0 {
				t.Fatalf("破坏后未检出——断言对这种形状是空的")
			}
			if !strings.Contains(strings.Join(probs, "\n"), tc.want) {
				t.Errorf("失败信息应点名 %q，得：%s", tc.want, strings.Join(probs, "\n"))
			}
		})
	}

	// 整组规则搬出断点 = 改了桌面：三条规则在页面上都还在，只是不在 ≤480px 块里。
	// 「字符串在场」式断言对此是绿的，所以位置必须单独断。
	t.Run("规则搬到桌面", func(t *testing.T) {
		moved := page
		var rules []string
		for _, r := range narrowTableRules {
			next := strings.Replace(moved, r.rule+"\n", "", 1)
			if next == moved {
				t.Fatalf("锚点漂了：%q 在页面上不存在", r.rule)
			}
			moved, rules = next, append(rules, r.rule)
		}
		moved = strings.Replace(moved, "</style>", strings.Join(rules, "\n")+"\n</style>", 1)
		probs := chatTableNarrowProblems([]byte(moved))
		joined := strings.Join(probs, "\n")
		if len(probs) < len(narrowTableRules) {
			t.Errorf("三条规则搬出断点应各报一条（至少 %d 条），得 %d 条：%s", len(narrowTableRules), len(probs), joined)
		}
		for _, r := range narrowTableRules {
			if !strings.Contains(joined, r.rule) {
				t.Errorf("失败信息应点名 %q，得：%s", r.rule, joined)
			}
		}
	})

	// 横滚提示整条搬进 ≤480px 块：规则在页面上还在，只是只对窄屏生效——桌面上溢出的表
	// 重新没有线索。同「规则搬到桌面」的形状，位置单独断。
	t.Run("横滚提示搬进窄屏块", func(t *testing.T) {
		moved := page
		var rules []string
		for _, rule := range tableHintRules {
			next := strings.Replace(moved, rule+"\n", "", 1)
			if next == moved {
				t.Fatalf("锚点漂了：%q 在页面上不存在", rule)
			}
			moved, rules = next, append(rules, rule)
		}
		moved = strings.Replace(moved, "@media (max-width: 480px) {",
			"@media (max-width: 480px) {\n"+strings.Join(rules, "\n"), 1)
		joined := strings.Join(chatTableNarrowProblems([]byte(moved)), "\n")
		if !strings.Contains(joined, "跑进了 @media 块") {
			t.Errorf("横滚提示搬进窄屏块应报「跑进了 @media 块」，得：%s", joined)
		}
	})
}
