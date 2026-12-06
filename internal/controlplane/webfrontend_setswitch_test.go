package controlplane

// 设置开关行的 checkbox 撑宽、标签折成竖条（卡 c_o5s667）：「yolo（子进程权限）」与
// 「自动压缩」两行右侧的 checkbox 与标签在桌面与手机宽都同行紧挨。
//
// 症状（page-review 镜头 10/17/24/31，1440/390 亮暗）：标签「全放行（子进程不弹权限确认）」
// 「超阈值时自动压缩上下文」各折成 3 行、夹在约 95px 的窄列里，词被硬劈（「子进/程」）。
// 成因：两个 checkbox 也走 setCtl() 带上 .set-ctl，.set-row .set-ctl 的 width:100%
// （0,2,0）压过 .set-switch input 的 18px（0,1,1）。width:100% 在这里是循环百分比——
// 开关盒本身按内容定宽，算内容宽时它按原生 13px 记，定下盒宽后它再吃满：checkbox 成了
// 占满宽度的 flex 项，与标签对半分残余宽度（无头实测 1440px：111.5px 的盒 + 97.5px 的
// 标签，盒里只画居中的 18px 勾选框）。
//
// 修法：.set-row .set-switch input.set-ctl（0,3,1）夺回 18px，并 flex:none——行宽不够时
// 让标签折行，checkbox 不参与收缩（少了它，481–580px 的窄行里会被压到 11px，比原生还
// 小）。不分断点：桌面与手机宽同一成因。
//
// 断言分四组，缺一组另三组就成了死规则或改了别的控件：
//
//	A 在场且不分断点：夺回规则在代码里（注释里留着原文不算），且落在所有 @media 块
//	  之外——抄进断点块等于只修一半宽度；
//	B 压得过成因规则：选择器逐支特异性高于 .set-row .set-ctl，宽与基线同值（两条各写
//	  各的会漂成扁盒），且带 flex:none；
//	C 只修宽度规则：成因规则整条原样（别的控件照旧 width:100% / 22rem——多一条
//	  声明也会经 0,2,0 压过开关基线），基线三个声明仍在（高与 accent-color 仍由它给）；
//	D 载体在场：两个 checkbox 仍经 setCtl 造（带得上 .set-ctl），.set-switch 与
//	  .set-row 类名仍由脚本打出——规则两侧对得上。
//
// 静态断言管不到真实折行，那部分由 scripts/web-page-review.sh 的镜头 10/17/24/31
// （1440/390 亮暗）人眼过目。

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

const (
	// setCtlSizingSel：成因规则的选择器——别的控件靠它定宽，本卡一字未动。
	setCtlSizingSel = ".set-row .set-ctl"
	// setSwitchBaseSel：开关基线的选择器（高与 accent-color 仍由它给）。
	setSwitchBaseSel = ".set-switch input"
)

var (
	// 一条规则：selector { body }，selector 点名 .set-switch（不跨花括号）。
	setSwitchRuleRE = regexp.MustCompile(`([^{}]*\.set-switch[^{}]*)\{([^}]*)\}`)
	// 声明体里的 width（不吃 max-width / min-width）。
	cssWidthRE = regexp.MustCompile(`(?:^|[;{])\s*width:\s*([^;}]+)`)
	// 选择器里 cssSpec 不算的档：伪类与属性。
	specUnscopedRE = regexp.MustCompile(`[:\[]`)
	// 主脚本里一次 setCtl('input', { … }) 调用的整段文本（属性不跨花括号）。
	setCtlCallRE = regexp.MustCompile(`setCtl\('input', \{[^}]*\}\)`)
)

// cssWidthOf returns the value of a rule body's `width` declaration, "" when
// it has none — a declaration that merely ends in -width does not count.
func cssWidthOf(body string) string {
	m := cssWidthRE.FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

// TestWeb_CSSWidthOf pins the helper group B leans on.
func TestWeb_CSSWidthOf(t *testing.T) {
	for body, want := range map[string]string{
		" width: 100%; max-width: 22rem; ":                "100%",
		" height: 18px; max-width: 22rem; min-width: 0; ": "",
		"flex: none; width: 18px":                         "18px",
	} {
		if got := cssWidthOf(body); got != want {
			t.Errorf("cssWidthOf(%q) = %q, want %q", body, got, want)
		}
	}
}

// setSwitchBuiltViaSetCtl reports whether the main script builds the #id
// switch checkbox through setCtl with type: 'checkbox' — the route that
// stamps .set-ctl on it. Attribute order and extra attributes are not this
// guard's business: a sibling card adding or moving one is no carrier change.
func setSwitchBuiltViaSetCtl(js, id string) bool {
	for _, call := range setCtlCallRE.FindAllString(js, -1) {
		if strings.Contains(call, "id: '"+id+"'") && strings.Contains(call, "type: 'checkbox'") {
			return true
		}
	}
	return false
}

// setSwitchProblems returns one entry per broken piece of the switch checkbox
// box rule (A/B/C/D above); empty means the page is in the good state.
func setSwitchProblems(page []byte) []string {
	var probs []string
	code, blocks := styleCode(page), mediaBlocks(page)
	baseRule := cssRuleAt(code, setSwitchBaseSel+" {")
	baseW := cssWidthOf(baseRule)
	winners, baseSeen := 0, false // A+B：所有断点块之外、逐支压得过成因规则的定宽规则
	for _, m := range setSwitchRuleRE.FindAllStringSubmatch(code, -1) {
		sel, body := strings.Join(strings.Fields(m[1]), " "), m[2]
		if cssWidthOf(body) == "" {
			continue // 只管定宽规则
		}
		if sel == setSwitchBaseSel && !baseSeen {
			baseSeen = true // 基线：高与 accent-color 的出处，不指望它压得过成因规则
			continue
		}
		where := "" // 落在哪个 @media 块里；空 = 所有断点块之外
		for _, mb := range blocks {
			if strings.Contains(mb, m[0]) {
				where = strings.TrimSpace(strings.TrimSuffix(mb[:strings.Index(mb, "{")+1], "{"))
				break
			}
		}
		if where != "" { // A
			probs = append(probs, fmt.Sprintf("开关 checkbox 宽度规则 %q 落在 %s 块里——块外的宽度没修（含桌面 1440 的镜头 10/24）；成因不分断点，规则也不分（c_o5s667）", sel, where))
			continue
		}
		beats := true // B
		for _, s := range selListRE.Split(sel, -1) {
			if specUnscopedRE.MatchString(s) {
				probs = append(probs, fmt.Sprintf("开关 checkbox 宽度规则的选择器 %q 带伪类/属性——cssSpec 只算 id、类、元素三档，压不压得过 %s 要先扩 cssSpec（c_o5s667）", s, setCtlSizingSel))
				beats = false
				continue
			}
			if cssSpec(s) <= cssSpec(setCtlSizingSel) {
				probs = append(probs, fmt.Sprintf("开关 checkbox 宽度规则的选择器 %q 压不过 %s 的 width:100%%——规则在场也是死的，checkbox 照旧被撑宽、标签折成竖条（c_o5s667）", s, setCtlSizingSel))
				beats = false
			}
		}
		if !strings.Contains(body, "flex: none") {
			probs = append(probs, "开关 checkbox 宽度规则少了 flex: none——行宽不够时它跟着收缩，481–580px 的窄行里被压到 11px（c_o5s667）")
		}
		if w := cssWidthOf(body); w != baseW {
			probs = append(probs, fmt.Sprintf("开关 checkbox 宽度规则写 width: %s，基线 %s 是 %s——两条各写各的会漂成扁盒（c_o5s667）", w, setSwitchBaseSel, baseW))
		}
		if beats {
			winners++
		}
	}
	if winners == 0 { // A
		probs = append(probs, "没有压得过 .set-row .set-ctl 的开关 checkbox 宽度规则——checkbox 重新被撑成占满宽度的 flex 项、标签折成竖条（规则被删、只剩注释，或选择器退回了基线）（c_o5s667）")
	}
	// C：只修宽度规则——成因规则整条原样，基线三个声明仍在。
	// 成因规则多出任何一条声明都会经 0,2,0 压过基线（加个 height 就是扁盒），
	// 所以比的是剥注释后的整条声明体，不是两条 Contains。
	if rule := cssRuleAt(code, setCtlSizingSel+" {"); rule != "" {
		_, body, _ := strings.Cut(rule, "{")
		if got := strings.Join(strings.Fields(body), " "); got != "width: 100%; max-width: 22rem;" {
			probs = append(probs, fmt.Sprintf("成因规则 %s 的声明体不再是「width: 100%%; max-width: 22rem;」（得 %q）——别的控件的定宽被改；多出的声明会压过开关基线，选择器变了的话夺回规则还要重新比过特异性（c_o5s667）", setCtlSizingSel, got))
		}
	} else {
		probs = append(probs, fmt.Sprintf("成因规则 %s { … } 不见了——别的控件失去定宽；夺回规则成了死代码，要一并收（c_o5s667）", setCtlSizingSel))
	}
	for _, need := range []string{"width: 18px;", "height: 18px;", "accent-color: var(--seek-brand);"} {
		if !strings.Contains(baseRule, need) {
			probs = append(probs, fmt.Sprintf("开关基线 %s 少了 %s——基线一字未动是本卡的前提：高与 accent-color 仍由它给，宽度是夺回规则的对照值（c_o5s667）", setSwitchBaseSel, need))
		}
	}
	// D：载体——规则两侧对得上
	js := mainScriptOf(page)
	for _, id := range []string{"set-yolo", "set-compact"} {
		if !setSwitchBuiltViaSetCtl(js, id) {
			probs = append(probs, fmt.Sprintf("#%s 不再经 setCtl 造成 checkbox——带不上 .set-ctl，夺回规则成了死代码：要么恢复，要么连规则一起删并同步本断言（c_o5s667）", id))
		}
	}
	if strings.Count(js, "className = 'set-switch'") < 2 {
		probs = append(probs, "主脚本里 .set-switch 载体不足两处——开关盒没了或改了名，.set-row .set-switch input.set-ctl 永远不命中（c_o5s667）")
	}
	for _, need := range []string{"el.className = 'set-ctl'", "row.className = 'set-row';"} {
		if !strings.Contains(js, need) {
			probs = append(probs, fmt.Sprintf("主脚本丢了 %q——checkbox 带不上 .set-ctl 或行不再是 .set-row，夺回规则的选择器对不上（c_o5s667）", need))
		}
	}
	return probs
}

// TestWeb_PageSetSwitchCheckboxBox is the GOOD state: the embedded page as
// shipped satisfies all four groups. The paired Detect* test proves each
// group goes red on constructed corruption.
func TestWeb_PageSetSwitchCheckboxBox(t *testing.T) {
	if probs := setSwitchProblems(webPage); len(probs) > 0 {
		t.Errorf("设置开关 checkbox 守卫对当前页面报红（好样本应绿）：\n%s", strings.Join(probs, "\n"))
	}
}

// TestWeb_SetSwitchGuardDetects: constructed regressions, one per failure
// shape the guard exists for. Every case transforms the real page (no fixture
// files — the guard can never rot behind a stale sample) and must both
// actually change it and go red naming the lost piece.
func TestWeb_SetSwitchGuardDetects(t *testing.T) {
	page := string(webPage)
	const rule = ".set-row .set-switch input.set-ctl { width: 18px; flex: none; }"
	for _, tc := range []struct {
		name, from, to, want string
		all                  bool
	}{
		{name: "夺回规则被删", from: rule + "\n", to: "", want: "没有压得过"},
		{
			// 规则被删、只在注释里留了原文：搜原始页面会命中注释，规则其实已经不在了。
			name: "夺回规则只剩注释", from: rule, to: "/* " + rule + " */", want: "没有压得过",
		},
		{
			// 规则还在，但输回给 .set-row .set-ctl：在场也是死的。
			name: "选择器退回基线", from: rule, to: ".set-switch input { width: 18px; flex: none; }",
			want: "压不过",
		},
		{
			name: "少了 flex: none", from: rule, to: ".set-row .set-switch input.set-ctl { width: 18px; }",
			want: "flex: none",
		},
		{
			// 两条各写各的：基线 18px、夺回 16px，checkbox 漂成扁盒。
			name: "宽与基线漂移", from: "width: 18px; flex: none; }", to: "width: 16px; flex: none; }",
			want: "基线 .set-switch input 是 18px",
		},
		{
			// 将来有人为别的控件提高成因规则的特异性：夺回规则跟着输，先在这里红。
			name: "成因规则被提特异性", from: ".set-row .set-ctl { width: 100%;", to: "#set-body .set-ctl { width: 100%;",
			want: "成因规则",
		},
		{
			name: "成因规则的限宽被顺手改", from: "max-width: 22rem; }", to: "max-width: 20rem; }",
			want: "成因规则",
		},
		{
			// 多一条声明同样经 0,2,0 压过基线：加个 height，checkbox 就成了 18×32 的扁盒。
			name: "成因规则被加了别的声明", from: "max-width: 22rem; }", to: "max-width: 22rem; height: 32px; }",
			want: "成因规则",
		},
		{
			name: "基线丢了高", from: ".set-switch input { width: 18px; height: 18px;", to: ".set-switch input { width: 18px;",
			want: "开关基线",
		},
		{
			name: "基线丢了 accent-color", from: " height: 18px; accent-color: var(--seek-brand); }", to: " height: 18px; }",
			want: "开关基线",
		},
		{
			// 卡面另一条改法（checkbox 不走 setCtl）：规则成了死代码，得连规则一起收。
			name: "checkbox 改手造、不再经 setCtl",
			from: "const cb = setCtl('input', { id: 'set-yolo', name: 'yolo', 'data-key': 'serve.yolo', type: 'checkbox' });",
			to:   "const cb = document.createElement('input'); cb.type = 'checkbox'; cb.id = 'set-yolo';",
			want: "set-yolo",
		},
		{
			name: "开关类名改名 CSS 没跟", from: "lab.className = 'set-switch';", to: "lab.className = 'set-toggle';",
			want: ".set-switch 载体", all: true,
		},
		{name: "setCtl 不再打 set-ctl", from: "el.className = 'set-ctl' +", to: "el.className = 'ctl' +", want: "el.className = 'set-ctl'"},
		{name: "setRow 的行不再带 set-row", from: "row.className = 'set-row';", to: "row.className = 'row';", want: "row.className = 'set-row'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			corrupt := page
			if tc.all {
				corrupt = strings.ReplaceAll(corrupt, tc.from, tc.to)
			} else {
				corrupt = strings.Replace(corrupt, tc.from, tc.to, 1)
			}
			if corrupt == page {
				t.Fatalf("锚点漂了：%q 在页面上不存在——换仍存在的锚点", tc.from)
			}
			probs := setSwitchProblems([]byte(corrupt))
			if len(probs) == 0 {
				t.Fatalf("破坏后未检出——断言对这种形状是空的")
			}
			if !strings.Contains(strings.Join(probs, "\n"), tc.want) {
				t.Errorf("失败信息应点名 %q，得：%s", tc.want, strings.Join(probs, "\n"))
			}
		})
	}

	// 规则整条搬进断点块 = 只修了手机宽、桌面照旧破：规则在页面上还在，只是不在块外。
	// 「字符串在场」式断言对此是绿的，所以位置必须单独断。
	t.Run("规则搬进断点块", func(t *testing.T) {
		moved := strings.Replace(page, rule+"\n", "", 1)
		if moved == page {
			t.Fatalf("锚点漂了：%q 在页面上不存在", rule)
		}
		moved = strings.Replace(moved, "@media (max-width: 480px) {", "@media (max-width: 480px) {\n"+rule, 1)
		probs := setSwitchProblems([]byte(moved))
		joined := strings.Join(probs, "\n")
		for _, want := range []string{"落在 @media (max-width: 480px) 块里", "没有压得过"} {
			if !strings.Contains(joined, want) {
				t.Errorf("规则搬进断点块应报 %q，得：%s", want, joined)
			}
		}
	})

	// 反向：属性换序、多一个属性——载体没变，守卫不许红（否则同批往 setCtl 里
	// 加个 aria 钩子就要来改这条断言）。
	t.Run("属性换序不误红", func(t *testing.T) {
		relaxed := strings.Replace(page,
			"setCtl('input', { id: 'set-yolo', name: 'yolo', 'data-key': 'serve.yolo', type: 'checkbox' })",
			"setCtl('input', { type: 'checkbox', cls: 'x', id: 'set-yolo', name: 'yolo', 'data-key': 'serve.yolo' })", 1)
		if relaxed == page {
			t.Fatalf("锚点漂了：#set-yolo 的 setCtl 调用在页面上不是这个形状——换仍存在的锚点")
		}
		if probs := setSwitchProblems([]byte(relaxed)); len(probs) > 0 {
			t.Errorf("属性换序不改变载体，守卫不该红，得：%s", strings.Join(probs, "\n"))
		}
	})
}
