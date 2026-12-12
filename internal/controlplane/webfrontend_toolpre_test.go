package controlplane

// 工具调用块折行（卡 c_mrdc7c 起，c_ahwp5c 收到全宽度）：对话里工具调用的「参数」
// 「结果」代码块在任何宽度都折行，不再被右缘硬切。
//
// 症状（page-review 镜头 13/27，390px）：参数 JSON 在 …"path":"/User 处被右缘硬切，结果
// 两行也只剩开头，后面的内容看不到，且没有可见滚动条或「可横向滑动」提示——读者会以为
// 内容就这么多。成因：.tpre 基线写的是折行（white-space: pre-wrap; word-break: break-all），
// 但 .msg pre 的 white-space: pre 特异性更高（0,1,1 > 0,1,0）把它盖掉，于是变成不折行 + 横滚。
//
// c_mrdc7c 先在 ≤480px 块里用 .msg pre.tpre（0,1,2）夺回折行，桌面不动。c_ahwp5c 拍板
// 桌面也折行：06/20（1440px）实测 .tpre scrollWidth 920 > clientWidth 744，两行 hash
// 各只见前 41/35 位，块虽 overflow:auto 却不出覆盖式滚动条、没有任何「右边还有」的提示。
// 折行规则因此从窄屏块挪进基线——一条规则管所有宽度。
//
// 断言分四组，缺一组另三组就成了死规则或改回窄屏独占：
//
//	A 折行规则在场且全宽度：页面上有一条压得过 .msg pre 的 .tpre 折行规则，且它在所有
//	  @media 块之外（回到 480px 块 = 桌面重新被切）；
//	B 压得过 .msg pre：选择器特异性更高，且 break-all 在——少了它，无空格的长串
//	  （参数 JSON 一行就是一个词、hash 没有任何断点）折不动，照样溢出被硬切；
//	C 桌面横滚面不动：.msg pre 仍写 white-space: pre 且留在所有 @media 块外——围栏
//	  代码块（不是 .tpre）桌面照旧横滚；
//	D 载体在场：页面脚本仍把 pre.tpre 挂在 .msg 下，规则两侧对得上。
//
// 静态断言管不到真实折行，那部分由 scripts/web-page-review.sh 的镜头 13/27（390px）
// 与 06/20（1440px）人眼过目，几何读数进 manifest 的 shots[].toolpre。

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

const (
	// narrowToolPreBP：唯一窄屏断点的开块原文（不带尾随空格与花括号）。折行规则
	// 不许再出现在任何断点块里，这一串留作失败信息里的定位锚点。
	narrowToolPreBP = "@media (max-width: 480px)"
	// msgPreBaseSel：盖掉 .tpre 折行的那条基线规则的开头（.tpre 恒在 .msg 下，
	// 命中的是它的 .msg pre 一支）。
	msgPreBaseSel = ".msg pre, #ag-last pre, #mem-content pre, .apcard pre {"
)

var (
	// 一条规则：selector { body }，selector 点名 .tpre（不跨花括号）。
	tpreRuleRE = regexp.MustCompile(`([^{}]*\.tpre[^{}]*)\{([^}]*)\}`)
	// 选择器列表拆成单个选择器。
	selListRE = regexp.MustCompile(`\s*,\s*`)
	// 特异性三档：id / 类 / 元素。
	specIDRE    = regexp.MustCompile(`#[-\w]+`)
	specClassRE = regexp.MustCompile(`\.[-\w]+`)
	specTypeRE  = regexp.MustCompile(`(?:^|[\s>+~])([a-zA-Z][-\w]*)`)
)

// cssSpec 把一个选择器的特异性折成可比较的整数：id × 10000 + 类 × 100 + 元素。只算
// 这三档——本卡涉及的选择器不带属性与伪类。
func cssSpec(sel string) int {
	return len(specIDRE.FindAllString(sel, -1))*10000 +
		len(specClassRE.FindAllString(sel, -1))*100 +
		len(specTypeRE.FindAllStringSubmatch(sel, -1))
}

// TestWeb_CSSSpec pins the helper group B leans on: the three tiers order the
// selectors this fix is about — the clobbered baseline, the effective wrap
// rule, and the card's other example.
func TestWeb_CSSSpec(t *testing.T) {
	for sel, want := range map[string]int{
		".tpre": 100, ".msg pre": 101, ".msg pre.tpre": 201, "#hist .tpre": 10100,
	} {
		if got := cssSpec(sel); got != want {
			t.Errorf("cssSpec(%q) = %d, want %d", sel, got, want)
		}
	}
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

// toolPreWrapProblems returns one entry per broken piece of the tool-block
// wrap rule (A/B/C/D above); empty means the page is in the good state.
func toolPreWrapProblems(page []byte) []string {
	var probs []string
	code, blocks := styleCode(page), mediaBlocks(page)
	effective, clobbered := 0, 0
	for _, m := range tpreRuleRE.FindAllStringSubmatch(code, -1) {
		sel, body := strings.Join(strings.Fields(m[1]), " "), m[2]
		if !strings.Contains(body, "white-space: pre-wrap") {
			continue // 只管折行规则
		}
		// C：折行规则一条就够管所有宽度，落回任何 @media 块都是把桌面重新交出去。
		where := "" // 落在哪个 @media 块里；空 = 所有断点块之外
		for _, mb := range blocks {
			if strings.Contains(mb, m[0]) {
				where = strings.TrimSpace(strings.TrimSuffix(mb[:strings.Index(mb, "{")+1], "{"))
				break
			}
		}
		if where != "" {
			probs = append(probs, fmt.Sprintf("`.tpre` 折行规则 %q 出现在 %s 块里——折行已收进基线管全宽度，再抄一份进断点块就是死规则，还让桌面回到被右缘硬切（c_ahwp5c）", sel, where))
			continue
		}
		if sel == ".tpre" {
			// 被 .msg pre 盖掉的那条原始基线声明：留着当 .msg 之外的兜底，不承担折行。
			clobbered++
			continue
		}
		// B：压得过 .msg pre，且长串折得动
		beats := true
		for _, s := range selListRE.Split(sel, -1) {
			if cssSpec(s) <= cssSpec(".msg pre") {
				probs = append(probs, fmt.Sprintf("`.tpre` 折行规则的选择器 %q 压不过 .msg pre 的 white-space: pre——规则在场也是死的，长行照旧被右缘硬切（c_mrdc7c）", s))
				beats = false
			}
		}
		if !strings.Contains(body, "word-break: break-all") {
			probs = append(probs, "`.tpre` 折行规则少了 word-break: break-all——无空格的长串（参数 JSON、hash）折不动，照样溢出被硬切（c_mrdc7c）")
			beats = false
		}
		if beats {
			effective++
		}
	}
	if effective == 0 { // A
		msg := "页面上没有压得过 .msg pre 的 .tpre 折行规则——参数/结果的长行（参数 JSON、64 位 hash）在任意宽度都被右缘硬切，块上又不出覆盖式滚动条，读者以为内容就这么多（c_ahwp5c）"
		if clobbered > 0 {
			msg += "；（`.tpre` 0,1,0 的那条仍被 0,1,1 的 .msg pre 盖掉，留在基线只是 .msg 之外的兜底）"
		}
		probs = append(probs, msg)
	}
	// C：盖掉折行的那条基线原样——围栏代码块（不是 .tpre）仍是「不折行 + 横滚」
	if rule := cssRuleAt(code, msgPreBaseSel); !strings.Contains(rule, "white-space: pre;") {
		probs = append(probs, "`.msg pre` 基线不再写 white-space: pre——围栏代码块的桌面横滚被改；要改须另立卡并同步本断言（c_mrdc7c）")
	}
	for _, mb := range blocks {
		if strings.Contains(mb, msgPreBaseSel) {
			probs = append(probs, "`.msg pre` 基线规则跑进了 @media 块——围栏代码块的桌面或平板形态被改（c_mrdc7c）")
		}
	}
	// D：载体——<pre class="tpre"> 挂在 .msg 下，选择器两侧对得上
	js := mainScriptOf(page)
	for _, need := range []string{
		"pre.className = 'tpre';",
		"el.className = 'msg ' + histRole(m);",
	} {
		if !strings.Contains(js, need) {
			probs = append(probs, fmt.Sprintf("主脚本丢了 %q——.msg pre.tpre 的载体没了，折行规则永远不命中（c_mrdc7c）", need))
		}
	}
	return probs
}

// TestWeb_PageToolPreWrap is the GOOD state: the embedded page as shipped
// satisfies all four groups. The paired Detect* test proves each group goes
// red on constructed corruption.
func TestWeb_PageToolPreWrap(t *testing.T) {
	if probs := toolPreWrapProblems(webPage); len(probs) > 0 {
		t.Errorf("工具块折行守卫对当前页面报红（好样本应绿）：\n%s", strings.Join(probs, "\n"))
	}
}

// TestWeb_ToolPreWrapGuardDetects: constructed regressions, one per failure
// shape the guard exists for. Every case transforms the real page (no fixture
// files — the guard can never rot behind a stale sample) and must both
// actually change it and go red naming the lost piece.
func TestWeb_ToolPreWrapGuardDetects(t *testing.T) {
	page := string(webPage)
	const rule = ".msg pre.tpre { white-space: pre-wrap; word-break: break-all; }"
	for _, tc := range []struct{ name, from, to, want string }{
		{
			name: "折行规则被删",
			from: rule + "\n", to: "",
			want: "没有压得过 .msg pre 的 .tpre 折行规则",
		},
		{
			// 规则被删、只在注释里留了原文：搜原始页面会命中注释，规则其实已经不在了。
			name: "折行规则只剩注释",
			from: rule, to: "/* " + rule + " */",
			want: "没有压得过 .msg pre 的 .tpre 折行规则",
		},
		{
			// 折行规则还在，但输回给 .tpre：被 .msg pre 盖着，在场也是死的。
			name: "选择器丢了特异性",
			from: rule, to: ".tpre { white-space: pre-wrap; word-break: break-all; }",
			want: "没有压得过 .msg pre 的 .tpre 折行规则",
		},
		{
			name: "少了 break-all",
			from: rule, to: ".msg pre.tpre { white-space: pre-wrap; }",
			want: "word-break: break-all",
		},
		{
			// c_mrdc7c 的窄屏独占形态 = 桌面重新被右缘硬切（本卡拍板要改掉的那个）。
			name: "折行规则搬回窄屏块",
			from: "  " + rule + "\n",
			to:   "",
			want: "没有压得过 .msg pre 的 .tpre 折行规则",
		},
		{
			name: "折行规则抄进别的断点",
			from: "@media (max-width: 640px) {",
			to:   "@media (max-width: 640px) {\n" + rule,
			want: "@media (max-width: 640px)",
		},
		{
			name: ".msg pre 基线丢了 pre",
			from: "white-space: pre; font-family: var(--seek-mono)",
			to:   "white-space: pre-wrap; font-family: var(--seek-mono)",
			want: "`.msg pre` 基线",
		},
		{
			name: "JS 侧类名改名 CSS 没跟",
			from: "pre.className = 'tpre';", to: "pre.className = 'toolpre';",
			want: "pre.className = 'tpre';",
		},
		{
			name: "调用行不再挂在 .msg 下",
			from: "el.className = 'msg ' + histRole(m);", to: "el.className = 'turn ' + histRole(m);",
			want: "el.className = 'msg '",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			corrupt := strings.Replace(page, tc.from, tc.to, 1)
			if corrupt == page {
				t.Fatalf("锚点漂了：%q 在页面上不存在——换仍存在的锚点", tc.from)
			}
			probs := toolPreWrapProblems([]byte(corrupt))
			if len(probs) == 0 {
				t.Fatalf("破坏后未检出——断言对这种形状是空的")
			}
			if !strings.Contains(strings.Join(probs, "\n"), tc.want) {
				t.Errorf("失败信息应点名 %q，得：%s", tc.want, strings.Join(probs, "\n"))
			}
		})
	}

	// 规则整条搬进 ≤480px 块 = 桌面重新被切：规则在页面上还在，只是不在基线。
	// 「字符串在场」式断言对此是绿的，所以位置必须单独断。
	t.Run("规则搬进窄屏块", func(t *testing.T) {
		moved := strings.Replace(page, rule+"\n", "", 1)
		if moved == page {
			t.Fatalf("锚点漂了：%q 在页面上不存在", rule)
		}
		moved = strings.Replace(moved, narrowToolPreBP+" {",
			narrowToolPreBP+" {\n"+rule, 1)
		probs := toolPreWrapProblems([]byte(moved))
		joined := strings.Join(probs, "\n")
		for _, want := range []string{"没有压得过 .msg pre 的 .tpre 折行规则", narrowToolPreBP} {
			if !strings.Contains(joined, want) {
				t.Errorf("规则搬进窄屏块应报 %q，得：%s", want, joined)
			}
		}
	})
}
