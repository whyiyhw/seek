package controlplane

// 设置表单在桌面宽下的两处形态（卡 c_d7mcbr，page-review 镜头 10/24）：
//
//	① 右簇没有实际宽度。「默认 provider」退纯文本时，input 的内容宽只有浏览器默认的
//	  20 字符——1440px 下实测 164px，占位符「车道名（留空 = 按已配 key 自动选）」要
//	  212px，末段被硬切成「…按已配 ke」；手机宽（17/31）反而完整。
//	② 「自动压缩」开关独占一行、左半边空着，它所属的行标题在下一行（.set-r 右对齐 +
//	  脚本里 wrap.style.alignItems = 'flex-end'），开关与标题对不上。
//
// 修法（两条都只在宽屏出现，手机宽零变化）：
//
//	A 右簇腔体：setRow 给控件行（右侧本身就是控件，或 opts.stacked 的堆叠组）多打一个
//	  .set-r-ctl；≥481px 块里给它 flex: 0 1 16rem——16rem = 256px，文字 212 + 内边距 16 +
//	  边框 2 = 230，留 26px 余量；可收缩，所以 481–640px 的窄桌面退回原来的内容宽（不把
//	  行撑破）。规则不许落进桌面基线或 ≤480px 块：列向里 flex-basis 会变成高度。
//	B 堆叠组对齐：桌面宽三行靠左成一组（.set-stack 的 align-items: flex-start），整行
//	  顶对齐（.set-row-top），开关与「自动压缩」标题同起一行；手机宽沿用原来的右对齐
//	  （基线 .set-stack 仍是 flex-end），17/31 两张不回退。
//	C 载体：setRow 认得出控件行（direct 或 opts.stacked），自动压缩行传 stacked: true 且
//	  包盒打的是 set-inline set-stack（不再是内联 alignItems = 'flex-end'）。
//	D 占位符文案没换——腔体宽度是按它量的，换文案要重量。
//	E 手机宽不动：≤480px 块里 .set-row 仍是列式 stretch。

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// setRowWideBP：宽屏块的开块原文（styleRules 归一后的 media 名）。
const setRowWideBP = "@media (min-width: 481px)"

// setRowCtlPlaceholder：腔体宽度是按这条占位符量的（无头实测 212px）。
const setRowCtlPlaceholder = "车道名（留空 = 按已配 key 自动选）"

// cssRemOf reports the value of a pure-rem declaration.
func cssRemOf(v string) (float64, bool) {
	if !strings.HasSuffix(v, "rem") {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.TrimSuffix(v, "rem"), 64)
	return f, err == nil
}

// setRowWidthProblems returns one entry per broken piece of the desktop settings
// form fix (A–E above); empty means the page is in the good state.
func setRowWidthProblems(page []byte) []string {
	var probs []string
	rules := styleRules(page)
	wideSeen, stackWide, stackMobileOK := false, false, false
	for _, r := range rules {
		if strings.Contains(r.sel, ".set-r-ctl") && r.media != setRowWideBP { // A
			probs = append(probs, fmt.Sprintf("规则 %s { … } 在%s——.set-r-ctl 只许在 %s 块；桌面基线或列向断点里 flex-basis 会变成高度，行被撑开（c_d7mcbr）", r.sel, r.whereName(), setRowWideBP))
			continue
		}
		switch {
		case r.sel == ".set-r-ctl" && r.media == setRowWideBP:
			wideSeen = true
			fields := strings.Fields(cssDecl(r.body, "flex"))
			if len(fields) != 3 { // A：0 1 16rem 简写
				probs = append(probs, fmt.Sprintf("%s 块里 .set-r-ctl 的 flex 不是「0 1 <宽度>」简写（得 %q）——右簇没有确定宽度，占位符重新按 input 的 20 字符宽被切（c_d7mcbr）", setRowWideBP, cssDecl(r.body, "flex")))
				continue
			}
			if fields[0] != "0" || fields[1] != "1" {
				probs = append(probs, fmt.Sprintf("%s 块里 .set-r-ctl 的 flex 前两档是 %q / %q——腔体要「不放大、可收缩」，否则窄桌面把行撑破（c_d7mcbr）", setRowWideBP, fields[0], fields[1]))
			}
			if rem, ok := cssRemOf(fields[2]); !ok || rem < 16 || rem > 20 {
				probs = append(probs, fmt.Sprintf("%s 块里 .set-r-ctl 的腔体宽度是 %q——占位符要 230px（≈14.4rem），卡面给 16–20rem；更窄就重新切字，更宽会在窄桌面白占位置（c_d7mcbr）", setRowWideBP, fields[2]))
			}
		case r.sel == ".set-stack" && r.media == setRowWideBP: // B
			if cssDecl(r.body, "align-items") == "flex-start" {
				stackWide = true
			}
		case r.sel == ".set-stack" && r.media == "": // B：手机宽沿用右对齐
			stackMobileOK = cssDecl(r.body, "align-items") == "flex-end"
		}
	}
	if !wideSeen { // A
		probs = append(probs, "没有 "+setRowWideBP+" 块里的 .set-r-ctl 宽度规则——桌面宽下右簇按 input 的内容宽（20 字符）定宽，占位符重新被切成「…按已配 ke」（c_d7mcbr）")
	}
	if !stackWide { // B
		probs = append(probs, "宽屏块的 .set-stack 不再靠左（align-items: flex-start 的规则没了）——自动压缩三行又回到右对齐，开关与行标题对不上（c_d7mcbr）")
	}
	if !stackMobileOK {
		probs = append(probs, "基线 .set-stack 不再是 align-items: flex-end——手机宽的右对齐形态被改（17/31 两张回退）（c_d7mcbr）")
	}
	// C：载体
	js := mainScriptOf(page)
	if !strings.Contains(js, "rr.classList.add('set-r-ctl')") {
		probs = append(probs, "setRow 不再给控件行打 .set-r-ctl——宽度规则成了死代码（c_d7mcbr）")
	}
	if !strings.Contains(js, "if (direct || (opts && opts.stacked))") {
		probs = append(probs, "setRow 打 .set-r-ctl 的判据不再是「右侧是控件 / 堆叠组」——纯值列或控件组（外观、yolo、候选项目）被一并塞进固定腔体（c_d7mcbr）")
	}
	if !strings.Contains(js, "rr.classList.add('set-stack'); row.classList.add('set-row-top');") {
		probs = append(probs, "setRow 不再给 opts.stacked 的行打 set-stack / set-row-top——对齐规则无处落地（c_d7mcbr）")
	}
	if !strings.Contains(js, "wrap.className = 'set-inline set-stack';") || strings.Contains(js, "wrap.style.alignItems = 'flex-end'") {
		probs = append(probs, "自动压缩的包盒不再是 set-inline set-stack，或内联 alignItems = 'flex-end' 回来了——开关又独占一行、标题浮在组中间（c_d7mcbr）")
	}
	if !strings.Contains(js, "{ for: val, stacked: true }") {
		probs = append(probs, "自动压缩行不再传 stacked: true——setRow 认不出堆叠组，.set-stack 规则永不命中（c_d7mcbr）")
	}
	// D：占位符文案
	if !strings.Contains(string(page), "placeholder: '"+setRowCtlPlaceholder+"'") {
		probs = append(probs, "「默认 provider」的占位符不再是「"+setRowCtlPlaceholder+"」——腔体宽度是按它量的，换文案须无头重量并同步本断言（c_d7mcbr）")
	}
	// E：手机宽不动
	for _, r := range rules {
		if r.sel == ".set-row" && r.media == "@media (max-width: 480px)" {
			if !strings.Contains(r.body, "flex-direction: column") || !strings.Contains(r.body, "align-items: stretch") {
				probs = append(probs, "≤480px 的 .set-row 不再是列式 stretch——手机宽的行形态被改（17/31 回退）（c_d7mcbr）")
			}
			return probs
		}
	}
	probs = append(probs, "≤480px 块里没有 .set-row 的列式规则——手机宽的行形态守卫无处落脚（c_d7mcbr）")
	return probs
}

// TestWeb_PageSetRowWidth is the GOOD state.
func TestWeb_PageSetRowWidth(t *testing.T) {
	if probs := setRowWidthProblems(webPage); len(probs) > 0 {
		t.Errorf("设置行宽/对齐守卫对当前页面报红（好样本应绿）：\n%s", strings.Join(probs, "\n"))
	}
}

// TestWeb_SetRowWidthGuardDetects: constructed regressions, one per failure
// shape the guard exists for.
func TestWeb_SetRowWidthGuardDetects(t *testing.T) {
	page := string(webPage)
	const (
		wideRule    = ".set-r-ctl { flex: 0 1 16rem; }"
		stackBase   = ".set-stack { align-items: flex-end; }"
		stackWide   = ".set-stack { align-items: flex-start; }"
		narrowRow   = ".set-row { flex-direction: column; align-items: stretch; gap: 4px; }"
		compactWrap = "wrap.className = 'set-inline set-stack';"
	)
	for _, tc := range []struct {
		name, from, to, want string
	}{
		{name: "腔体宽度规则被删", from: wideRule + "\n", to: "", want: "没有 " + setRowWideBP + " 块里的 .set-r-ctl"},
		{name: "腔体宽度只剩注释", from: wideRule, to: "/* " + wideRule + " */", want: "没有 " + setRowWideBP + " 块里的 .set-r-ctl"},
		{name: "腔体不可收缩", from: "flex: 0 1 16rem; }", to: "flex: 0 0 16rem; }", want: "可收缩"},
		{name: "腔体宽度不够", from: "flex: 0 1 16rem; }", to: "flex: 0 1 12rem; }", want: "16–20rem"},
		{name: "堆叠组宽屏仍右对齐", from: stackWide, to: ".set-stack { align-items: flex-end; }", want: "不再靠左"},
		{name: "手机宽堆叠组被改成靠左", from: stackBase, to: stackBase + " .set-stack { align-items: flex-start; }", want: "手机宽的右对齐"},
		{name: "手机宽的行形态被改", from: narrowRow, to: ".set-row { flex-direction: row; gap: 4px; }", want: "列式 stretch"},
		{name: "setRow 不再打腔体类", from: "rr.classList.add('set-r-ctl')", to: "rr.classList.add('x')", want: ".set-r-ctl"},
		{name: "判据放宽到任何控件组", from: "if (direct || (opts && opts.stacked))", to: "if (direct || ctl || (opts && opts.stacked))", want: "判据不再是"},
		{name: "setRow 不再打对齐类", from: "rr.classList.add('set-stack'); row.classList.add('set-row-top');", to: "", want: "set-stack / set-row-top"},
		{name: "内联 alignItems 回来", from: compactWrap, to: compactWrap + "\n      wrap.style.alignItems = 'flex-end';", want: "内联 alignItems"},
		{name: "自动压缩行不传 stacked", from: "{ for: val, stacked: true }", to: "{ for: val }", want: "stacked: true"},
		{name: "占位符换了文案", from: "placeholder: '" + setRowCtlPlaceholder + "'", to: "placeholder: '车道名（留空自动选）'", want: "占位符不再是"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			corrupt := strings.Replace(page, tc.from, tc.to, 1)
			if corrupt == page {
				t.Fatalf("锚点漂了：%q 在页面上不存在——换仍存在的锚点", tc.from)
			}
			probs := setRowWidthProblems([]byte(corrupt))
			if len(probs) == 0 {
				t.Fatalf("破坏后未检出——断言对这种形状是空的")
			}
			if !strings.Contains(strings.Join(probs, "\n"), tc.want) {
				t.Errorf("失败信息应点名 %q，得：%s", tc.want, strings.Join(probs, "\n"))
			}
		})
	}

	// 规则整条搬出宽屏块 = 抄进了基线：位置必须单独断（「字符串在场」式断言对此是绿的）。
	t.Run("腔体规则搬回基线", func(t *testing.T) {
		moved := strings.Replace(page, wideRule+"\n", "", 1)
		if moved == page {
			t.Fatalf("锚点漂了：%q 在页面上不存在", wideRule)
		}
		moved = strings.Replace(moved, "</style>", wideRule+"\n</style>", 1)
		probs := setRowWidthProblems([]byte(moved))
		joined := strings.Join(probs, "\n")
		for _, want := range []string{"只许在 " + setRowWideBP, "没有 " + setRowWideBP + " 块里的 .set-r-ctl"} {
			if !strings.Contains(joined, want) {
				t.Errorf("规则搬回基线应报 %q，得：%s", want, joined)
			}
		}
	})
}

// TestWeb_CssRemOf pins the helper: rem is the only unit read, and not a suffix.
func TestWeb_CssRemOf(t *testing.T) {
	for v, want := range map[string]float64{"16rem": 16, "18.5rem": 18.5, "256px": 0, "16": 0, "": 0} {
		got, ok := cssRemOf(v)
		if got != want || ok != (v == "16rem" || v == "18.5rem") {
			t.Errorf("cssRemOf(%q) = %v, %v, want %v", v, got, ok, want)
		}
	}
}
