package controlplane

// 手机宽工具调用块折行（卡 c_mrdc7c）：对话里工具调用的「参数」「结果」代码块在 ≤480px
// 不再被右缘硬切。
//
// 症状（page-review 镜头 13/27，390px）：参数 JSON 在 …"path":"/User 处被右缘硬切，结果两行
// 也只剩开头，后面的内容看不到，且没有可见滚动条或「可横向滑动」提示——读者会以为内容就
// 这么多。成因：.tpre 基线写的是折行（white-space: pre-wrap; word-break: break-all），但
// .msg pre 的 white-space: pre 特异性更高（0,1,1 > 0,1,0）把它盖掉，于是变成不折行 + 横滚。
//
// 修法 narrow-only：≤480px 块里以 .msg pre.tpre（0,1,2）夺回折行，桌面基线一字不动
// （仍走 .msg pre 的横滚）。
//
// 断言分四组，缺一组另三组就成了死规则或改了桌面：
//
//	A 窄屏折行规则在场，且在断点块内（只认代码，注释里留着原文不算）；
//	B 压得过 .msg pre：选择器特异性更高，且 break-all 在——少了它，无空格的长串
//	  （参数 JSON 一行就是一个词、hash 没有任何断点）折不动，照样溢出被硬切；
//	C 桌面基线不动：.msg pre 仍写 white-space: pre 且留在所有 @media 块外；断点块外
//	  不再有第二条 .tpre 折行规则（抄进 640px/1199px 块、提高基线选择器都算改桌面）；
//	D 载体在场：页面脚本仍把 pre.tpre 挂在 .msg 下，规则两侧对得上。
//
// 静态断言管不到真实折行，那部分由 scripts/web-page-review.sh 的镜头 13/27（390px）与
// 06/20（1440px 零变化）人眼过目。

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

const (
	// narrowToolPreBP：唯一窄屏断点的开块原文（不带尾随空格与花括号）。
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
// selectors this fix is about — the clobbered baseline, the narrow fix, and
// the card's other example.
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

// toolPreNarrowProblems returns one entry per broken piece of the narrow
// tool-block wrap rule (A/B/C/D above); empty means the page is in the good
// state.
func toolPreNarrowProblems(page []byte) []string {
	var probs []string
	code, blocks, narrow := styleCode(page), mediaBlocks(page), 0
	for _, m := range tpreRuleRE.FindAllStringSubmatch(code, -1) {
		sel, body := strings.Join(strings.Fields(m[1]), " "), m[2]
		if !strings.Contains(body, "white-space: pre-wrap") {
			continue // 只管折行规则
		}
		where := "" // 落在哪个 @media 块里；空 = 所有断点块之外
		for _, mb := range blocks {
			if strings.Contains(mb, m[0]) {
				where = strings.TrimSpace(strings.TrimSuffix(mb[:strings.Index(mb, "{")+1], "{"))
				break
			}
		}
		switch where {
		case "": // C：基线里只许有被盖掉的那条原规则，选择器原样
			if sel != ".tpre" {
				probs = append(probs, fmt.Sprintf("`.tpre` 折行规则 %q 落在所有断点块之外——桌面的工具块跟着改成折行；本卡只修 ≤480px，桌面基线不动（c_mrdc7c）", sel))
			}
		case narrowToolPreBP:
			narrow++ // A：断点块里数到一条
			// B：压得过 .msg pre，且长串折得动
			for _, s := range selListRE.Split(sel, -1) {
				if cssSpec(s) <= cssSpec(".msg pre") {
					probs = append(probs, fmt.Sprintf("≤480px 工具块折行规则的选择器 %q 压不过 .msg pre 的 white-space: pre——规则在场也是死的，长行照旧被硬切（c_mrdc7c）", s))
				}
			}
			if !strings.Contains(body, "word-break: break-all") {
				probs = append(probs, "≤480px 工具块折行规则少了 word-break: break-all——无空格的长串（参数 JSON、hash）折不动，照样溢出被硬切（c_mrdc7c）")
			}
		default: // C：别的断点块 = 平板/桌面的形态
			probs = append(probs, fmt.Sprintf("`.tpre` 折行规则 %q 出现在 %s 块里——平板/桌面的工具块形态被改；本卡只修 ≤480px（c_mrdc7c）", sel, where))
		}
	}
	if narrow == 0 {
		probs = append(probs, "≤480px 块里没有工具块折行规则——手机宽的参数/结果长行重新被右缘硬切且无滚动提示（c_mrdc7c）")
	}
	// C：盖掉折行的那条基线原样——桌面仍是「不折行 + 横滚」
	if rule := cssRuleAt(code, msgPreBaseSel); !strings.Contains(rule, "white-space: pre;") {
		probs = append(probs, "`.msg pre` 基线不再写 white-space: pre——桌面的代码块不再是横滚；要改须另立卡并同步本断言（c_mrdc7c）")
	}
	for _, mb := range blocks {
		if strings.Contains(mb, msgPreBaseSel) {
			probs = append(probs, "`.msg pre` 基线规则跑进了 @media 块——桌面或平板的代码块形态被改（c_mrdc7c）")
		}
	}
	// D：载体——<pre class="tpre"> 挂在 .msg 下，选择器两侧对得上
	js := mainScriptOf(page)
	for _, need := range []string{
		"pre.className = 'tpre';",
		"el.className = 'msg ' + histRole(m);",
	} {
		if !strings.Contains(js, need) {
			probs = append(probs, fmt.Sprintf("主脚本丢了 %q——.msg pre.tpre 的载体没了，窄屏折行规则永远不命中（c_mrdc7c）", need))
		}
	}
	return probs
}

// TestWeb_PageToolPreNarrowWrap is the GOOD state: the embedded page as
// shipped satisfies all four groups. The paired Detect* test proves each
// group goes red on constructed corruption.
func TestWeb_PageToolPreNarrowWrap(t *testing.T) {
	if probs := toolPreNarrowProblems(webPage); len(probs) > 0 {
		t.Errorf("手机宽工具块折行守卫对当前页面报红（好样本应绿）：\n%s", strings.Join(probs, "\n"))
	}
}

// TestWeb_ToolPreNarrowGuardDetects: constructed regressions, one per
// failure shape the guard exists for. Every case transforms the real page
// (no fixture files — the guard can never rot behind a stale sample) and
// must both actually change it and go red naming the lost piece.
func TestWeb_ToolPreNarrowGuardDetects(t *testing.T) {
	page := string(webPage)
	const rule = ".msg pre.tpre { white-space: pre-wrap; word-break: break-all; }"
	for _, tc := range []struct{ name, from, to, want string }{
		{
			name: "折行规则被删",
			from: rule + "\n", to: "",
			want: "没有工具块折行规则",
		},
		{
			// 规则被删、只在注释里留了原文：搜原始页面会命中注释，规则其实已经不在了。
			name: "折行规则只剩注释",
			from: rule, to: "/* " + rule + " */",
			want: "没有工具块折行规则",
		},
		{
			// 规则还在断点块里，但输回给 .msg pre：在场也是死的。
			name: "选择器丢了特异性",
			from: rule, to: ".tpre { white-space: pre-wrap; word-break: break-all; }",
			want: "压不过 .msg pre",
		},
		{
			name: "少了 break-all",
			from: rule, to: ".msg pre.tpre { white-space: pre-wrap; }",
			want: "word-break: break-all",
		},
		{
			name: "规则抄进别的断点",
			from: "@media (max-width: 640px) {",
			to:   "@media (max-width: 640px) {\n" + rule,
			want: "@media (max-width: 640px)",
		},
		{
			// 卡面另一条改法（直接提高基线选择器）= 全宽度折行 = 改了桌面。
			name: "基线选择器被提高",
			from: ".tpre { background: var(--seek-code-bg)",
			to:   ".msg pre.tpre { background: var(--seek-code-bg)",
			want: "落在所有断点块之外",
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
			probs := toolPreNarrowProblems([]byte(corrupt))
			if len(probs) == 0 {
				t.Fatalf("破坏后未检出——断言对这种形状是空的")
			}
			if !strings.Contains(strings.Join(probs, "\n"), tc.want) {
				t.Errorf("失败信息应点名 %q，得：%s", tc.want, strings.Join(probs, "\n"))
			}
		})
	}

	// 规则整条搬到断点块外 = 改了桌面：规则在页面上还在，只是不在 ≤480px 块里。
	// 「字符串在场」式断言对此是绿的，所以位置必须单独断。
	t.Run("规则搬到桌面", func(t *testing.T) {
		moved := strings.Replace(page, rule+"\n", "", 1)
		if moved == page {
			t.Fatalf("锚点漂了：%q 在页面上不存在", rule)
		}
		moved = strings.Replace(moved, "</style>", rule+"\n</style>", 1)
		probs := toolPreNarrowProblems([]byte(moved))
		joined := strings.Join(probs, "\n")
		for _, want := range []string{"没有工具块折行规则", "落在所有断点块之外"} {
			if !strings.Contains(joined, want) {
				t.Errorf("规则搬到桌面应报 %q，得：%s", want, joined)
			}
		}
	})
}
