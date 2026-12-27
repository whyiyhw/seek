package controlplane

// 对话区三处语义缺口（卡 c_tbg7zi，2026-12-18 拍板）。
//
// 背景（page-review 证据 06/20 亮暗桌面 + dom-chat-rich.html L1099）：对话区三处
// 对不上 references/accessibility-baseline.md：
//
//	① 工具调用折叠钮没有状态：dom 里 <button class="tcall"> 负责切换 .tdetail，
//	  但钮上没有 aria-expanded / aria-controls——4.1.2 Name/Role/Value（A）要求
//	  状态可编程判定，「参数/结果」块开着还是收着读屏不知道。
//	② 整轮「复制全文」键盘够不到：.turn-meta 默认 display:none，只有 .msg:hover /
//	  :focus-within 才显示；纯文本消息（如 data-mi="6"，里面只有 <p> 和这个钮）
//	  没有任何可聚焦后代，键盘永远唤不出它——2.1.1 Keyboard（A）。
//	  注意 visibility:hidden 同样把元素移出 Tab 序，修法只认 display 之外的隐藏
//	  （opacity / 低强调常显）。
//	③ 消息区无播报语义：#hist 只是 div，新消息不会被动播报——工艺约定项
//	  （非 AA 硬性），建议 role="log" aria-live="polite"。
//
// 顺手核对（卡面明说要一并看）：
//
//	④ ≤480px 的 #hk-pause 把文字 span 设成 display:none（只剩 ‖ 图标），名字只能
//	  来自 aria-label——静态标记要有，且暂停/恢复两态的 JS 写点都得跟着改。
//	⑤ .md-tbl 横滚区可聚焦、能键盘滚动：div 的 overflow-x 没有键盘入口，右缘被
//	  渐隐的那几列只有溢出的表该进 Tab 序（不进溢出的表不白占 Tab 站），且焦点要
//	看得见（2.4.13）。
//
// 断言分两半：静态侧（本文件，源码字面量 + 单写点不变量）与真实可访问树 / Tab
// 序（scripts/web-tree-headless.mjs 的无头断言）。无头那半要真浏览器，静态这半
// 只能证明接线在、写点唯一，抓不住「真按 Tab 到不到」。

import (
	"fmt"
	"strings"
	"testing"
)

// turnMetaHiddenProblem：把「隐藏但留在 Tab 序」折成一条可红断言。CSS 规则体里
// 出现 display: none 或 visibility: hidden 即红——两条都会把元素移出 Tab 序。
func turnMetaHiddenProblems(page []byte) []string {
	var probs []string
	code := styleCode(page)
	rule := cssRuleAt(code, ".turn-meta {")
	if rule == "" {
		return []string{"基线里没有 .turn-meta 规则——整轮「复制全文」的载体不见了（c_tbg7zi）"}
	}
	if strings.Contains(rule, "display: none") {
		probs = append(probs, fmt.Sprintf(".turn-meta 的默认隐藏仍是 display: none——display:none 把元素移出 Tab 序，纯文本消息的「复制全文」键盘永远够不到（2.1.1，c_tbg7zi）：%q", rule))
	}
	if strings.Contains(rule, "visibility: hidden") {
		probs = append(probs, fmt.Sprintf(".turn-meta 用 visibility: hidden 隐藏——它同样把元素移出 Tab 序，等于没修（c_tbg7zi）：%q", rule))
	}
	if !strings.Contains(rule, "opacity: 0") {
		probs = append(probs, fmt.Sprintf(".turn-meta 没有 opacity: 0 的隐形态——要么常显（须明确低强调），要么仍靠别的属性藏（c_tbg7zi）：%q", rule))
	}
	if !strings.Contains(rule, "pointer-events: none") {
		probs = append(probs, "隐形态的 .turn-meta 不吃 pointer-events——top:-16px 的那一条会盖住上一行正文的点击（c_tbg7zi）")
	}
	hover := cssRuleAt(code, ".msg:hover > .turn-meta")
	if hover == "" {
		return append(probs, "悬停 / :focus-within 的显形规则不见了——Tab 到按钮时它也不现身（c_tbg7zi）")
	}
	if strings.Contains(hover, "display") {
		probs = append(probs, fmt.Sprintf("显形规则仍在拨 display——显隐两态只有 opacity 一处写点，display 一写就回到 Tab 序之外（c_tbg7zi）：%q", hover))
	}
	if !strings.Contains(hover, "opacity: 1") {
		probs = append(probs, fmt.Sprintf("显形规则没有 opacity: 1——悬停 / 聚焦时它仍然看不见（c_tbg7zi）：%q", hover))
	}
	return probs
}

// chatSemanticsProblems returns one entry per broken piece of the three chat
// semantics seams (①–③ above) plus the two carry-along checks (④⑤); empty
// means the page is in the good state.
func chatSemanticsProblems(page []byte) []string {
	var probs []string
	bad := func(format string, args ...any) { probs = append(probs, fmt.Sprintf(format, args...)) }
	pageStr, js := string(page), mainScriptOf(page)
	if js == "" {
		return []string{"主脚本块（含 renderBody）不在场——对话区的三处接线无处断言（c_tbg7zi）"}
	}

	// ① tcall ↔ tdetail：aria-expanded 只有 setExpanded 一个写点，且与 .tdetail.hidden
	// 同进同退。多于一个写点就是状态与面板能漂开的那种形状（Policy.preApproved 的教训）。
	fn, ok := funcBodyOf(js, "function callNode(tc) {")
	if !ok {
		bad("主脚本丢了 function callNode——调用行与展开面板都在这里建，无可访问状态可断言（c_tbg7zi）")
	} else {
		for _, need := range []string{
			`detail.id = 'tdetail-' + (++detailSeq);`,
			`row.setAttribute('aria-controls', detail.id);`,
			`const setExpanded = on => {`,
			`detail.hidden = !on;`,
			`row.setAttribute('aria-expanded', on ? 'true' : 'false');`,
			`setExpanded(false);`,
			`setExpanded(detail.hidden);`,
		} {
			if !strings.Contains(fn, need) {
				bad("callNode 丢了展开态接线 %q——折叠钮的状态 / 目标不再是可编程判定的（4.1.2，c_tbg7zi）", need)
			}
		}
		// .tdetail.hidden 只许一个写点（setExpanded 体内）：绕过它直接写 = 两个属性能漂开的形状
		// （Policy.preApproved 那条的教训）。读点不限——点击处与写点都要读它。
		if got := strings.Count(fn, "detail.hidden ="); got != 1 {
			bad("callNode 里 .tdetail.hidden 有 %d 个写点，want 1（只在 setExpanded 体内）——多一处就是绕过 setExpanded 的第二个写点（c_tbg7zi）", got)
		}
		if got := strings.Count(fn, "setAttribute('aria-expanded'"); got != 1 {
			bad("callNode 里 aria-expanded 有 %d 个写点，want 1（只在 setExpanded 里，两态同源）——第二个写点等于状态可漂（c_tbg7zi）", got)
		}
		if !strings.Contains(js, "let detailSeq = 0;") {
			bad("主脚本丢了 let detailSeq——aria-controls 指不到真实 id（c_tbg7zi）")
		}
	}

	// ② turn-meta 留在 Tab 序（display/visibility 之外隐藏）。
	probs = append(probs, turnMetaHiddenProblems(page)...)

	// ③ #hist 的播报语义：role=log + aria-live=polite 落在同一个静态节点上。
	if n := strings.Count(pageStr, `<div id="hist" role="log" aria-live="polite" hidden>`); n != 1 {
		bad("#hist 不是 role=\"log\" aria-live=\"polite\"（命中 %d 次，want 1）——新消息不会被动播报（c_tbg7zi）", n)
	}

	// ④ #hk-pause 的 ≤480px 昵称：静态标记带 aria-label，两态 JS 写点都跟上。
	if !strings.Contains(pageStr, `aria-label="暂停实时追加"`) {
		bad("#hk-pause 静态标记没有 aria-label——≤480px 把文字 span 设成 display:none 后，按钮只剩图标、无名字（c_tbg7zi）")
	}
	for _, need := range []string{
		`hkPauseBtn.setAttribute('aria-label', '暂停实时追加');`,
		`hkPauseBtn.setAttribute('aria-label', '恢复实时追加');`,
	} {
		if !strings.Contains(js, need) {
			bad("#hk-pause 的可访问名不跟着状态走（缺 %q）——显示「恢复」时读屏仍说「暂停」（c_tbg7zi）", need)
		}
	}

	// ⑤ 溢出的表进 Tab 序（不溢出的不进），焦点要看得见。
	mdHintBody, ok := funcBodyOf(js, "function mdHint(w) {")
	if !ok {
		bad("主脚本丢了 function mdHint——横滚区的 Tab 序与渐隐都挂在它上面（c_tpeyqk / c_tbg7zi）")
	} else {
		if !strings.Contains(mdHintBody, "if (w.scrollWidth - w.clientWidth > 1) w.tabIndex = 0;") {
			bad("mdHint 不再给横向溢出的表 tabindex=0——横滚区回到鼠标专属，右缘被渐隐的列键盘读不到（2.1.1，c_tbg7zi）")
		}
		if !strings.Contains(mdHintBody, `else if (w.hasAttribute('tabindex')) w.removeAttribute('tabindex');`) {
			bad("mdHint 不在不溢出时摘掉 tabindex——每张桌面表都白占一站 Tab 序（c_tbg7zi）")
		}
	}
	ring := cssRuleAt(styleCode(page), ".md-tbl:focus-visible {")
	if ring == "" || !strings.Contains(ring, "outline: 2px solid var(--seek-line-focus)") {
		bad("基线丢了 .md-tbl:focus-visible 的 2px 焦点环——Tab 进横滚区看不出焦点在哪（2.4.13，c_tbg7zi）：%q", ring)
	}
	return probs
}

// TestWeb_PageChatSemantics is the GOOD state: the embedded page as shipped
// satisfies every group.
func TestWeb_PageChatSemantics(t *testing.T) {
	if probs := chatSemanticsProblems(webPage); len(probs) > 0 {
		t.Errorf("对话区语义守卫对当前页面报红（好样本应绿）：\n%s", strings.Join(probs, "\n"))
	}
}

// TestWeb_ChatSemanticsGuardDetects: constructed regressions, one per failure
// shape the guard exists for. Every case transforms the real page (no fixture
// files — the guard can never rot behind a stale sample) and must both
// actually change it and go red naming the lost piece.
func TestWeb_ChatSemanticsGuardDetects(t *testing.T) {
	t.Parallel()
	page := string(webPage)
	for _, tc := range []struct{ name, from, to, want string }{
		// ---- ① tcall / tdetail ----
		{
			name: "aria-controls 被摘",
			from: "  row.setAttribute('aria-controls', detail.id);\n", to: "",
			want: "aria-controls",
		},
		{
			name: "aria-expanded 初值缺失",
			from: "  setExpanded(false);\n", to: "",
			want: "setExpanded(false)",
		},
		{
			name: "切换时不再写 aria-expanded",
			from: "    detail.hidden = !on;\n    row.setAttribute('aria-expanded', on ? 'true' : 'false');",
			to:   "    detail.hidden = !on;",
			want: "aria-expanded",
		},
		{
			name: ".tdetail 退回无 id",
			from: "  detail.id = 'tdetail-' + (++detailSeq);\n", to: "",
			want: "tdetail-",
		},
		{
			// 绕过 setExpanded 的第二个写点：状态与面板从此可以不同步。
			name: "面板绕过 setExpanded 直接写 hidden",
			from: "    if (detail.hidden) buildTreeDetail(detail, id, args);\n    setExpanded(detail.hidden);",
			to:   "    if (detail.hidden) { buildTreeDetail(detail, id, args); detail.hidden = false; }\n    else detail.hidden = true;",
			want: "绕过 setExpanded 的第二个写点",
		},
		// ---- ② turn-meta ----
		{
			name: "退回 display:none 隐藏",
			from: "  .turn-meta { display: flex; opacity: 0; pointer-events: none;",
			to:   "  .turn-meta { display: none; opacity: 0; pointer-events: none;",
			want: "display: none",
		},
		{
			name: "改用 visibility:hidden（同样移出 Tab 序）",
			from: "  .turn-meta { display: flex; opacity: 0; pointer-events: none;",
			to:   "  .turn-meta { display: flex; visibility: hidden;",
			want: "visibility: hidden",
		},
		{
			name: "隐形态不再吃 pointer-events",
			from: "pointer-events: none;", to: "",
			want: "pointer-events",
		},
		{
			name: "显形规则回到拨 display",
			from: "  .msg:hover > .turn-meta, .msg:focus-within > .turn-meta { opacity: 1; pointer-events: auto; }",
			to:   "  .msg:hover > .turn-meta, .msg:focus-within > .turn-meta { display: flex; }",
			want: "display",
		},
		// ---- ③ #hist 播报语义 ----
		{
			name: "#hist 丢了 role=log",
			from: `<div id="hist" role="log" aria-live="polite" hidden>`,
			to:   `<div id="hist" aria-live="polite" hidden>`,
			want: "role=\"log\"",
		},
		{
			name: "#hist 丢了 aria-live",
			from: `<div id="hist" role="log" aria-live="polite" hidden>`,
			to:   `<div id="hist" role="log" hidden>`,
			want: "role=\"log\"",
		},
		// ---- ④ #hk-pause ----
		{
			name: "静态标记的 aria-label 被摘",
			from: `aria-label="暂停实时追加" aria-pressed="false"`,
			to:   `aria-pressed="false"`,
			want: "#hk-pause 静态标记",
		},
		{
			name: "恢复态的昵称没跟上",
			from: "    hkPauseBtn.setAttribute('aria-label', '恢复实时追加');\n", to: "",
			want: "恢复实时追加",
		},
		// ---- ⑤ 横滚区 Tab 序 ----
		{
			name: "溢出的表不再进 Tab 序",
			from: "  if (w.scrollWidth - w.clientWidth > 1) w.tabIndex = 0;\n", to: "",
			want: "tabindex=0",
		},
		{
			name: "不溢出时仍留着 tabindex",
			from: "  else if (w.hasAttribute('tabindex')) w.removeAttribute('tabindex');\n", to: "",
			want: "白占一站",
		},
		{
			name: "焦点环被删",
			from: "  .md-tbl:focus-visible { outline: 2px solid var(--seek-line-focus); outline-offset: 1px; }\n", to: "",
			want: "2px 焦点环",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			corrupt := strings.Replace(page, tc.from, tc.to, 1)
			if corrupt == page {
				t.Fatalf("锚点漂了：%q 在页面上不存在——换仍存在的锚点", tc.from)
			}
			probs := chatSemanticsProblems([]byte(corrupt))
			if len(probs) == 0 {
				t.Fatalf("破坏后未检出——断言对这种形状是空的")
			}
			if !strings.Contains(strings.Join(probs, "\n"), tc.want) {
				t.Errorf("失败信息应点名 %q，得：%s", tc.want, strings.Join(probs, "\n"))
			}
		})
	}
}
