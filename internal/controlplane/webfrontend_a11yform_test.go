package controlplane

// 设置表单的可编程标签、标题层级、输入控件框线对比度（卡 c_uolixi）。三条守卫，
// 每条都是「好样本绿 + 构造破坏检出」，形式沿用本包既有的 webfrontend 静态断言：
// 对真实页面做变换，不养夹具文件。
//
// 背景（page-review 2026-12-06：镜头 10/17/24/31 与 dom-chat-rich.html）：
//
//	① 设置表单 0 个 <label>：setRow() 拿 <span class="k"> 当标签、不给控件接名称，
//	   文本框只剩输入后即消失的 placeholder，两个下拉连 placeholder 都没有，两个
//	   checkbox 无可访问名称——违反 references/accessibility-baseline.md「表单标签」
//	   与 WCAG 1.3.1 / 3.3.2 / 4.1.2；
//	② 全页无 <h1>：会话标题与面板标题都是 span——违反基线「每页一个 <h1>，不跳级」；
//	③ 输入框 / 复选框框线 1.3–1.9:1（暗色复选框 2.73:1）——违反 color.md「对比度
//	   硬底」UI 组件对其相邻表面 3:1（WCAG 1.4.11）；亮色下控件填充与弹窗底同为白，
//	   边界只靠这条线识别。
//
// 三条守卫各管一段，缺一条其余两条就成了半截修法：
//
//	L 可编程名称：主脚本里每一个 setCtl() 造的控件都有名称来源——行标签（直接作
//	  setRow 第二参，setRow 给它落 <label for> 并把行说明经 aria-describedby 挂上；
//	  搜索窗按变量名收口到它的下一次声明）、开关盒 <label class="set-switch">
//	  （checkbox 放进盒里）、或自带 aria-label（控件组里没有可见文字可引用的下拉 /
//	  阈值 / 新增框）；.set-row .k 规则仍在（标签靠它保住原视觉）。同 id 的两次构造
//	  只有在 if / else 互斥分支里才算一个控件，判不出就当重复（宁红勿绿）。
//	H 标题层级：静态标记恰一个 <h1>（会话标题 #conv-title）；每个 .pane-bar 的标题是
//	  <h2 class="pane-title">；静态标记里的 <h3> 之前有面板的 h2；主脚本不另造 h1；
//	  两条标题规则带着 margin:0 与原有的字号 / 字重（换标签不改视觉）。面板标题落
//	  h2 而不是卡面建议的 h1：面板打开时会话头 #conv-head 仍可见（body.browsing 只藏
//	  #list / #hist / form），两个 h1 同屏反而违反「每页一个 h1」——会话标题是常驻的
//	  页面主题，面板标题是它下面的节。
//	B 框线对比度：--seek-line-ctl 两套主题都在场，对 modal / inset / panel 实算
//	  >= 3:1；.set-ctl 与开关 checkbox 的框线走它（checkbox 先 appearance:none——
//	  原生框线颜色跟系统主题走，作者管不到）；.set-ctl:focus-visible 的环色对新框线
//	  与底面也 >= 3:1（石板灰的 --seek-line-focus 对新框线只剩约 1.4:1）；自绘的
//	  勾选态填充 --seek-cta 对底面、勾 --seek-cta-fg 对填充 >= 3:1；行分隔线仍走
//	  --seek-line-2，--seek-line / --seek-line-2 两个 token 的值一字未动。
//
// 静态断言管不到真实读屏与像素，那部分由 scripts/web-page-review.sh 的镜头
// 10/17/24/31（1440/390 亮暗）人眼过目。消息 / 记忆正文里的 markdown 标题级别由
// 渲染器决定（static/markdown.js），设置以外的输入框框线被别的卡钉在 --seek-line
// 上（c_jkyu7a / c_whhdvj）——两者都不在本守卫管辖内。

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

const (
	// setInputBorderTok：输入控件框线的 token（本卡引入）。
	setInputBorderTok = "--seek-line-ctl"
	// setStaticMarkupEnd：静态标记到此为止——后面是主脚本，标题只可能由 JS 动态建。
	setStaticMarkupEnd = `<script src="static/markdown.js"></script>`
	// setCbRuleSel：开关 checkbox 的自绘规则。
	setCbRuleSel = `.set-switch input[type="checkbox"] {`
	// setCbRadius：开关的新小控件圆角档（c_npkfa5）。18px 的盒子配 8px 就是圆环，单个
	// 圆形读成 radio——可开可关的开关丢了类型辨识；4px 让外形读回「勾选」。
	setCbRadius = "border-radius: 4px;"
	// setForcedColorsRule：自绘在强制色模式下的回退。
	setForcedColorsRule = `@media (forced-colors: active) { .set-switch input[type="checkbox"] { appearance: auto;`
)

var (
	// 主题 token 块的锚（与 a11yBaselineProblems 同口径）。
	setFormThemes = []struct{ name, anchor string }{
		{"dark", `  :root {`},
		{"light", `  :root[data-theme="light"] {`},
	}
	// 分隔线 token 在两套主题里的原值：本卡只抬输入控件框线，这两档一字未动。
	setSeparatorWant = map[string]map[string]string{
		"dark":  {"--seek-line": "rgba(255,255,255,.12)", "--seek-line-2": "rgba(255,255,255,.06)"},
		"light": {"--seek-line": "rgba(0,0,0,.10)", "--seek-line-2": "rgba(0,0,0,.04)"},
	}

	// 主脚本的整行注释：行尾注释前面就是代码，不存在「只剩注释」；整行的才剥。
	jsLineCommentRE  = regexp.MustCompile(`(?m)^[ \t]*//[^\n]*`)
	jsBlockCommentRE = regexp.MustCompile(`(?ms)^[ \t]*/\*.*?\*/[ \t]*\n?`)
	// 一次控件构造：const X = setCtl('tag', { … })（属性不跨花括号）。
	setCtlDeclRE = regexp.MustCompile(`const (\w+) = setCtl\('(\w+)', \{([^}]*)\}\)`)
	// 属性表里的 id: '…'。
	setAttrIDRE = regexp.MustCompile(`\bid:\s*'([^']+)'`)
	// 属性表里的 aria-label: '…'（值可能为空——空名称等于没名称）。
	setAttrLabelRE = regexp.MustCompile(`'aria-label':\s*'([^']*)'`)
	// setRow 的前两参：字符串字面量与一个裸标识符（= 控件变量）。
	setRowCtlArgRE = regexp.MustCompile(`setRow\('(?:[^'\\]|\\.)*'\s*,\s*(\w+)\s*,`)
	// 开关盒的建盒语句；第三组是随后打 .set-switch 的变量（须与第一组同名）。
	setSwitchBoxOpenRE = regexp.MustCompile(`const (\w+) = document\.createElement\('(\w+)'\);\s*(\w+)\.className = 'set-switch';`)
	jsAppendRE         = regexp.MustCompile(`\.appendChild\((\w+)\);`)
	// createElement 的字符串实参：直接给标签名，或条件表达式里的一支。
	jsCreateTagRE = regexp.MustCompile(`createElement\(\s*(?:'([^']*)'|[^)]*?'([^']*)')`)
	// .htmlFor = <expr>.id
	jsHTMLForRE = regexp.MustCompile(`\.htmlFor\s*=\s*\w+\.id`)

	// 标题开标签，第一组是级别。
	setHeadingRE = regexp.MustCompile(`<h([1-6])[\s>]`)
	setH1Open    = `<h1 id="conv-title">`
	// .pane-bar 的第一行就是它的 h2 标题。
	setPaneHeadRE = regexp.MustCompile(`<div class="pane-bar">\s*<div class="ch-l"><h2 class="pane-title">[^<]*</h2>`)

	// 一条声明：名字与值（声明体已去掉花括号）。
	cssDeclRE = regexp.MustCompile(`(?:^|;)\s*([-\w]+)\s*:\s*([^;]+)`)
	// .set-ctl:focus-visible 的环色 token。
	setOutlineTokRE = regexp.MustCompile(`outline:\s*2px solid var\((--[\w-]+)\)`)
	// HTML 注释（数标记前先剥：注释里也会出现标签名）。
	setHTMLCommentRE = regexp.MustCompile(`(?s)<!--.*?-->`)
)

// setFormJS returns the main script with whole-line comments removed — a rule
// that survives only inside a comment must not satisfy the guards.
func setFormJS(page []byte) string {
	return jsLineCommentRE.ReplaceAllString(jsBlockCommentRE.ReplaceAllString(mainScriptOf(page), ""), "")
}

// jsFuncSrc returns a top-level function's source, from its header through the
// closing brace at column 0; "" when the function is gone.
func jsFuncSrc(js, name string) string {
	i := strings.Index(js, "function "+name+"(")
	if i < 0 {
		return ""
	}
	end := strings.Index(js[i:], "\n}")
	if end < 0 {
		return ""
	}
	return js[i : i+end+2]
}

// jsElseBranch reports whether the code at index b sits inside the else-branch
// of the if-statement whose then-branch holds index a, with control never
// leaving that branch in between — i.e. the two positions cannot both run
// (「默认 provider」的 select 与兜底 input 同 id，但一个在 if 里、一个在 else 里，
// 运行时只存在其一). Braces are counted outside string literals and comments;
// only the stretch between two same-id constructions is ever scanned.
//
// 认不出就判「不互斥」（宁红勿绿）：除法与正则字面量共用一个 /，这里不猜——遇到不是
// 注释开头的 /、或模板字面量的反引号，直接返回 false，由失败信息点名「先扩守卫」。
func jsElseBranch(js string, a, b int) bool {
	depth, inElse := 0, false // depth 相对 a 所在的那一层
	for i := a; i < b; i++ {
		switch c := js[i]; {
		case c == '\'' || c == '"':
			for i++; i < b && js[i] != c; i++ {
				if js[i] == '\\' {
					i++
				}
			}
		case c == '`':
			return false // 模板字面量的插值里什么都可能有，不替它作保
		case c == '/':
			if i+1 >= b || (js[i+1] != '/' && js[i+1] != '*') {
				return false // 除法还是正则字面量，分不清
			}
			block := js[i+1] == '*'
			for i += 2; i < b; i++ {
				if block {
					if js[i-1] == '*' && js[i] == '/' {
						break
					}
				} else if js[i] == '\n' {
					break
				}
			}
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth < 0 { // a 所在的 then 块到此为止：必须紧跟 else
				if !strings.HasPrefix(strings.TrimLeft(js[i+1:b], " \t\r\n"), "else") {
					return false
				}
				inElse, depth = true, 0
			} else if inElse && depth == 0 {
				return false // else 块在到达 b 之前就关上了
			}
		}
	}
	return inElse
}

// TestWeb_JsElseBranch pins the duplicate-id exemption's judge on miniatures:
// only a then/else pair with no early exit counts as exclusive, and syntax the
// scanner cannot read never earns the exemption.
func TestWeb_JsElseBranch(t *testing.T) {
	const (
		thenDecl = `const s = setCtl('select', { id: 'x', text: '{' });`
		elseDecl = `const i = setCtl('input', { id: 'x' });`
	)
	for _, tc := range []struct {
		name string
		js   string
		want bool
	}{
		{"then / else 互斥", "if (a) {\n" + thenDecl + "\n if (b) { f(\"}\"); } else { g('//'); }\n} else {\n" + elseDecl + "\n}", true},
		{"else if 链", "if (a) {\n" + thenDecl + "\n} else if (c) {\n" + elseDecl + "\n}", true},
		{"兜底构造在 if 外面", "if (a) {\n" + thenDecl + "\n}\n" + elseDecl, false},
		{"else 块先关上了", "if (a) {\n" + thenDecl + "\n} else {\n f();\n}\n" + elseDecl, false},
		{"同一个块里", "{\n" + thenDecl + "\n" + elseDecl + "\n}", false},
		{"catch 不是 else", "if (a) {\n" + thenDecl + "\n} catch (e) {\n" + elseDecl + "\n}", false},
		// 正则字面量里的引号 / 花括号会被数错——认不出就不给豁免。
		{"正则字面量", "if (a) {\n" + thenDecl + "\n h(/['{]/);\n} else {\n" + elseDecl + "\n}", false},
		{"除法", "if (a) {\n" + thenDecl + "\n h(n / 2);\n} else {\n" + elseDecl + "\n}", false},
		{"模板字面量", "if (a) {\n" + thenDecl + "\n h(`${a}`);\n} else {\n" + elseDecl + "\n}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := strings.Index(tc.js, thenDecl), strings.Index(tc.js, elseDecl)
			if a < 0 || b <= a {
				t.Fatalf("夹具漂了：a=%d b=%d", a, b)
			}
			if got := jsElseBranch(tc.js, a, b); got != tc.want {
				t.Errorf("jsElseBranch = %v, want %v", got, tc.want)
			}
		})
	}
}

// setSwitchBox is one switch box of the main script.
type setSwitchBox struct {
	tag   string // 盒子的标签名
	inner string // 建盒之后、放进第一个孩子之前的源码
	child string // 第一个被放进盒子的变量名
}

// setSwitchBoxes lists every `const B = createElement(tag); B.className =
// 'set-switch'` box together with the first child appended to B. Go's regexp
// has no backreferences, so "same variable twice" and "B.appendChild" are two
// steps.
func setSwitchBoxes(js string) []setSwitchBox {
	var out []setSwitchBox
	for _, m := range setSwitchBoxOpenRE.FindAllStringSubmatchIndex(js, -1) {
		box, tag, alias := js[m[2]:m[3]], js[m[4]:m[5]], js[m[6]:m[7]]
		if box != alias {
			continue
		}
		rest := js[m[1]:]
		i := strings.Index(rest, box+".appendChild(")
		if i < 0 {
			continue
		}
		am := jsAppendRE.FindStringSubmatch(rest[i:])
		if am == nil {
			continue
		}
		out = append(out, setSwitchBox{tag: tag, inner: rest[:i], child: am[1]})
	}
	return out
}

// checkboxVar returns the variable of the checkbox this box declares between
// creating itself and appending its first child, "" when there is none.
func (b setSwitchBox) checkboxVar() string {
	for _, d := range setCtlDeclRE.FindAllStringSubmatch(b.inner, -1) {
		if strings.Contains(d[3], "type: 'checkbox'") {
			return d[1]
		}
	}
	return ""
}

// TestWeb_SetSwitchBoxes pins the L guard's box parser on a miniature: the
// alias must name the same variable, and the first child is what counts.
func TestWeb_SetSwitchBoxes(t *testing.T) {
	js := "const a = document.createElement('label');\n a.className = 'set-switch';\n const cb = setCtl('input', { id: 'x', type: 'checkbox' });\n a.appendChild(cb);\n" +
		"const b = document.createElement('span');\n z.className = 'set-switch';\n b.appendChild(q);\n" +
		"const c = document.createElement('span');\n c.className = 'set-switch';\n c.appendChild(txt);\n c.appendChild(cb);\n"
	got := setSwitchBoxes(js)
	if len(got) != 2 {
		t.Fatalf("want 2 boxes (the alias mismatch is not a box), got %d: %+v", len(got), got)
	}
	if got[0].tag != "label" || got[0].child != "cb" || got[0].checkboxVar() != "cb" {
		t.Errorf("first box misparsed: %+v", got[0])
	}
	if got[1].tag != "span" || got[1].child != "txt" || got[1].checkboxVar() != "" {
		t.Errorf("second box misparsed (first child is txt, no checkbox declared inside): %+v", got[1])
	}
}

// setFormLabelProblems returns one entry per setting control without a
// programmatic name (and per broken piece of the wiring that gives it one);
// empty means the page is in the good state.
func setFormLabelProblems(page []byte) []string {
	var probs []string
	js := setFormJS(page)

	// setRow 自己：行标签是 <label for>，说明经 aria-describedby 挂到控件。
	body := jsFuncSrc(js, "setRow")
	if body == "" {
		probs = append(probs, "主脚本里找不到 setRow 函数——行式表单的构建点没了，名称守卫无处落脚（c_uolixi）")
	} else {
		createsLabel := false
		for _, m := range jsCreateTagRE.FindAllStringSubmatch(body, -1) {
			createsLabel = createsLabel || m[1] == "label" || m[2] == "label"
		}
		if !createsLabel {
			probs = append(probs, "setRow 不再造 <label> 元素——行标题退回 span，设置控件失去可编程名称（1.3.1 / 3.3.2 / 4.1.2，c_uolixi）")
		}
		if !jsHTMLForRE.MatchString(body) {
			probs = append(probs, "setRow 的 <label> 不接 htmlFor（for = 控件 id）——标签与控件没有关联，读屏仍读不到名称（c_uolixi）")
		}
		if !strings.Contains(body, "setAttribute('aria-describedby'") {
			probs = append(probs, "setRow 不再把行说明经 aria-describedby 挂到控件——格式 / 生效时机这些提示在读到控件时听不到（c_uolixi）")
		}
		if !strings.Contains(body, "className = 'k'") {
			probs = append(probs, "setRow 的行标签丢了 .k——.set-row .k 的字号与颜色不再命中，行标题视觉变了（c_uolixi）")
		}
	}
	if cssRuleAt(styleCode(page), ".set-row .k {") == "" {
		probs = append(probs, ".set-row .k 规则不见了——行标签（现在是 <label>）失去字号与颜色（c_uolixi）")
	}

	// 开关盒：<label class="set-switch">，盒里放进的就是盒内声明的那个 checkbox。
	decls := setCtlDeclRE.FindAllStringSubmatchIndex(js, -1)
	if len(decls) == 0 {
		probs = append(probs, "主脚本里没有「const X = setCtl(…)」——控件工厂的调用形态变了，名称守卫认不出，先扩守卫（c_uolixi）")
	}
	if calls := strings.Count(js, "setCtl('"); calls != len(decls) {
		probs = append(probs, fmt.Sprintf("setCtl(…) 调用 %d 处、「const X = setCtl(…)」只认出 %d 处——有调用不再是这个形态，守卫看不见那些控件（c_uolixi）", calls, len(decls)))
	}
	inBox := map[string]bool{}
	for _, b := range setSwitchBoxes(js) {
		if b.tag != "label" {
			probs = append(probs, fmt.Sprintf("开关盒是 <%s> 而不是 <label>——盒里的 checkbox 没有可访问名称（c_uolixi）", strings.ToUpper(b.tag)))
		}
		cv := b.checkboxVar()
		switch {
		case cv == "":
			probs = append(probs, "开关盒里没有经 setCtl 造的 checkbox——盒与控件脱节，名称守卫认不出这个开关（c_uolixi）")
		case cv != b.child:
			probs = append(probs, fmt.Sprintf("开关盒先放进的是 %s 而不是 checkbox %s——checkbox 在 <label> 外面，拿不到盒里的文字当名称（c_uolixi）", b.child, cv))
		default:
			for _, d := range setCtlDeclRE.FindAllStringSubmatch(b.inner, -1) {
				if d[1] == cv {
					inBox[setAttrID(d[3])] = true
				}
			}
		}
	}

	// 每个控件恰靠三种来源之一拿到名称。
	seen := map[string]int{} // id → 首次构造的位置
	for _, m := range decls {
		varName, attrs := js[m[2]:m[3]], js[m[6]:m[7]]
		id := setAttrID(attrs)
		if id == "" {
			probs = append(probs, fmt.Sprintf("setCtl 造的 %s 不带 id——<label for> 与说明的 id 都指着它（c_uolixi）", varName))
			continue
		}
		if at, dup := seen[id]; dup && !jsElseBranch(js, at, m[0]) {
			probs = append(probs, fmt.Sprintf("设置控件 id %s 重复——两处构造不在 if / else 的互斥分支里，或中间有守卫认不出的语法（除法 / 正则字面量 / 模板字面量）；<label for> 只会指到第一处，确属互斥就先扩守卫（c_uolixi）", id))
		} else if !dup {
			seen[id] = m[0]
		}
		named := strings.Contains(attrs, "'aria-labelledby'") || inBox[id]
		if lm := setAttrLabelRE.FindStringSubmatch(attrs); lm != nil {
			named = named || lm[1] != ""
			if lm[1] == "" {
				probs = append(probs, fmt.Sprintf("#%s 的 aria-label 是空串——空名称等于没名称（c_uolixi）", id))
			}
		}
		// 行标签的搜索窗：到这个变量名下一次声明为止（兄弟块会复用 inp 这个名字）。
		end := setDeclWindowEnd(js, varName, m[1])
		for _, a := range setRowCtlArgRE.FindAllStringSubmatch(js[m[1]:end], -1) {
			named = named || a[1] == varName
		}
		if !named {
			probs = append(probs, fmt.Sprintf("#%s 没有可编程名称来源——既不是 setRow 的第二参（行标签 for），也不在 <label class=\"set-switch\"> 盒里，也不自带 aria-label（c_uolixi）", id))
		}
	}
	for _, id := range []string{"set-yolo", "set-compact"} {
		if _, ok := seen[id]; !ok {
			probs = append(probs, fmt.Sprintf("设置里的 checkbox #%s 不见了——卡面点名的两个开关之一，名称守卫的前提破了；要移走就连断言一起改（c_uolixi）", id))
		}
	}
	return probs
}

// setAttrID reads the id out of a setCtl attribute list.
func setAttrID(attrs string) string {
	if m := setAttrIDRE.FindStringSubmatch(attrs); m != nil {
		return m[1]
	}
	return ""
}

// setDeclWindowEnd returns where the search for a control's row label stops:
// at the next declaration of the same variable name, or the end of the
// script. Bounding by the VARIABLE rather than by the next control lets a
// block declare two controls first and label both afterwards, while a sibling
// block reusing the name (`inp`) still closes the window.
func setDeclWindowEnd(js, varName string, from int) int {
	re := regexp.MustCompile(`\b(?:const|let|var)\s+` + regexp.QuoteMeta(varName) + `\b`)
	if m := re.FindStringIndex(js[from:]); m != nil {
		return from + m[0]
	}
	return len(js)
}

// TestWeb_SetDeclWindowEnd pins the row-label search window on a miniature.
func TestWeb_SetDeclWindowEnd(t *testing.T) {
	js := "const a = setCtl('input', { id: 'a' });\n" +
		"const b = setCtl('input', { id: 'b' });\n" +
		"setRow('A', a, 'x');\nsetRow('B', b, 'x');\n" +
		"const inp = setCtl('input', { id: 'c' });\nsetRow('C', inp, 'x');\n" +
		"const inp = setCtl('input', { id: 'd' });\nsetRow('D', inp, 'x');\n"
	firstInp := strings.Index(js, "const inp =")
	for _, tc := range []struct {
		name     string
		varName  string
		from     int
		hasLabel string // 窗口里必须找得到 / 找不到的 setRow 第二参
		want     bool
	}{
		{"先声明两个控件、再逐个落行标签——第一个的窗口不截在第二个控件上", "a", strings.Index(js, "const b ="), "setRow('A', a,", true},
		{"复用的变量名：前一个 inp 的窗口到下一个 const inp 为止", "inp", firstInp + len("const inp = setCtl('input', { id: 'c' });"), "setRow('D', inp,", false},
		{"复用的变量名：前一个 inp 的窗口里有它自己的行标签", "inp", firstInp + len("const inp = setCtl('input', { id: 'c' });"), "setRow('C', inp,", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			end := setDeclWindowEnd(js, tc.varName, tc.from)
			if got := strings.Contains(js[tc.from:end], tc.hasLabel); got != tc.want {
				t.Errorf("window js[%d:%d] contains %q = %v, want %v", tc.from, end, tc.hasLabel, got, tc.want)
			}
		})
	}
	// 名字是前缀关系时 \b 要拦住：in 的窗口不能停在 const inp 上。
	if end := setDeclWindowEnd(js, "in", 0); end != len(js) {
		t.Errorf("window for %q stopped at %d on a longer identifier, want the end of the script", "in", end)
	}
}

// TestWeb_PageSetFormLabels is the GOOD state: the embedded page as shipped
// gives every setting control a programmatic name. The paired Detect* test
// proves each check goes red on constructed corruption.
func TestWeb_PageSetFormLabels(t *testing.T) {
	if probs := setFormLabelProblems(webPage); len(probs) > 0 {
		t.Errorf("设置表单名称守卫对当前页面报红（好样本应绿）：\n%s", strings.Join(probs, "\n"))
	}
}

// TestWeb_SetFormLabelGuardDetects: constructed regressions, one per failure
// shape the guard exists for. Every case transforms the real page and must
// both actually change it and go red naming the lost piece.
func TestWeb_SetFormLabelGuardDetects(t *testing.T) {
	t.Parallel()
	page := string(webPage)
	for _, tc := range []struct{ name, from, to, want string }{
		{name: "行标签退回 span", from: "document.createElement(direct ? 'label' : 'span')", to: "document.createElement('span')", want: "不再造 <label>"},
		{name: "label 不接 htmlFor", from: "if (direct) kk.htmlFor = v.id;", to: ";", want: "htmlFor"},
		{
			// 被注释掉的代码不算在场：剥注释后整条断言链才认得出。
			name: "htmlFor 只剩注释", from: "if (direct) kk.htmlFor = v.id;", to: "// if (direct) kk.htmlFor = v.id;", want: "htmlFor",
		},
		{name: "说明不再挂到控件", from: "ctl.setAttribute('aria-describedby', dd.id);", to: ";", want: "aria-describedby"},
		{name: "行标签丢了 .k", from: "kk.className = 'k';", to: "kk.className = '';", want: ".k"},
		{name: ".set-row .k 规则改名", from: ".set-row .k {", to: ".set-row .kk {", want: ".set-row .k"},
		{name: "直接控件的行不再是它的标签", from: "setRow('温度', inp,", to: "setRow('温度', other,", want: "#set-temp"},
		{name: "模式下拉的 aria-label 被删", from: ",\n        'aria-label': '自动压缩阈值类型' });", to: " });", want: "#set-compact-mode"},
		{name: "阈值框的 aria-label 是空串", from: "'aria-label': '自动压缩阈值',", to: "'aria-label': '',", want: "#set-compact-val"},
		{name: "新增框的 aria-label 被删", from: "\n        'aria-label': '新增候选项目的绝对路径',", to: "", want: "#set-proj-add"},
		{name: "开关盒退回 span", from: "const lab = document.createElement('label');", to: "const lab = document.createElement('span');", want: "开关盒是 <SPAN>"},
		{name: "checkbox 放在开关盒外面", from: "lab.appendChild(cb);", to: "wrap.appendChild(cb);", want: "#set-yolo"},
		{
			// 同 id 的 select / 兜底 input 本在 if / else 两臂里；把 else 拿掉，
			// 两处就能同时存在，<label for> 只指得到第一处。
			name: "同 id 落到互斥分支之外",
			from: "setRow('默认 provider', sel, '只在已配凭据的车道间选'));\n      } else {",
			to:   "setRow('默认 provider', sel, '只在已配凭据的车道间选'));\n      }",
			want: "id set-provider 重复",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			corrupt := strings.Replace(page, tc.from, tc.to, 1)
			if corrupt == page {
				t.Fatalf("锚点漂了：%q 在页面上不存在——换仍存在的锚点", tc.from)
			}
			probs := setFormLabelProblems([]byte(corrupt))
			if len(probs) == 0 {
				t.Fatalf("破坏后未检出——断言对这种形状是空的")
			}
			if !strings.Contains(strings.Join(probs, "\n"), tc.want) {
				t.Errorf("失败信息应点名 %q，得：%s", tc.want, strings.Join(probs, "\n"))
			}
		})
	}

	// 反向：控件属性换序——名称来源没变，守卫不许红（同批往 setCtl 里加个
	// 属性不该惊动这条断言）。
	t.Run("属性换序不误红", func(t *testing.T) {
		relaxed := strings.Replace(page,
			"const inp = setCtl('input', { id: 'set-temp', name: 'temperature', 'data-key': 'temperature',",
			"const inp = setCtl('input', { 'data-key': 'temperature', name: 'temperature', id: 'set-temp',", 1)
		if relaxed == page {
			t.Fatalf("锚点漂了：#set-temp 的 setCtl 调用在页面上不是这个形状——换仍存在的锚点")
		}
		if probs := setFormLabelProblems([]byte(relaxed)); len(probs) > 0 {
			t.Errorf("属性换序不改变名称来源，守卫不该红，得：%s", strings.Join(probs, "\n"))
		}
	})

	// 反向：块里先声明两个控件、再落行标签——行标签的搜索窗按变量名收口，不截在
	// 下一个控件上（「声明一个、贴一个标签」不是唯一合理的写法）。
	t.Run("先声明后落标签不误红", func(t *testing.T) {
		relaxed := strings.Replace(page,
			"setBody.appendChild(setRow('温度', inp,",
			"const extra = setCtl('input', { id: 'set-extra', 'aria-label': 'x' });\n      setBody.appendChild(setRow('温度', inp,", 1)
		if relaxed == page {
			t.Fatalf("锚点漂了：「温度」行的 setRow 调用在页面上不是这个形状——换仍存在的锚点")
		}
		if probs := setFormLabelProblems([]byte(relaxed)); len(probs) > 0 {
			t.Errorf("先声明后落标签不改变名称来源，守卫不该红，得：%s", strings.Join(probs, "\n"))
		}
	})
}

// headingOutlineProblems returns one entry per broken piece of the heading
// outline (H above); empty means the page is in the good state.
func headingOutlineProblems(page []byte) []string {
	var probs []string
	end := bytes.Index(page, []byte(setStaticMarkupEnd))
	if end < 0 {
		return []string{"找不到主脚本的引入标签——静态标记的边界没了，标题层级守卫无从数起（c_uolixi）"}
	}
	markup := string(setHTMLCommentRE.ReplaceAll(page[:end], nil))

	// h1：全页恰一个，就是会话标题。
	if n := strings.Count(markup, "<h1"); n != 1 {
		probs = append(probs, fmt.Sprintf("静态标记里有 %d 个 <h1>，want 1——每页一个 h1（accessibility-baseline.md「标题层级」；0 个 = 全页无 h1，>1 个 = 同屏两个主题）（c_uolixi）", n))
	}
	if !strings.Contains(markup, setH1Open) {
		probs = append(probs, "会话标题不是 <h1 id=\"conv-title\">——页面失去了它唯一的 h1（c_uolixi）")
	}
	if strings.Contains(markup, "<span id=\"conv-title\"") {
		probs = append(probs, "会话标题退回了 <span>——读屏用户按标题导航时找不到页面主题（c_uolixi）")
	}

	// 面板标题：每个 .pane-bar 的第一行就是 <h2 class="pane-title">。
	bars := strings.Count(markup, `<div class="pane-bar">`)
	if heads := len(setPaneHeadRE.FindAllString(markup, -1)); heads != bars || bars == 0 {
		probs = append(probs, fmt.Sprintf("%d 个 .pane-bar 里只有 %d 个以 <h2 class=\"pane-title\"> 开头——面板标题是该节的 h2（页面 h1 是常驻的会话标题）（c_uolixi）", bars, heads))
	}
	if n := strings.Count(markup, `class="pane-title"`); n != bars {
		probs = append(probs, fmt.Sprintf("class=\"pane-title\" 共 %d 处、.pane-bar 共 %d 处——有面板标题换了标签或丢了类名，视觉规则对不上（c_uolixi）", n, bars))
	}

	// 不跳级：静态标记里 h3 及以下的每个标题，同一个面板里紧挨着它前面的标题
	// 恰高一级（面板标题是 h2，所以卡标题是 h3）。
	for _, m := range setHeadingRE.FindAllStringSubmatchIndex(markup, -1) {
		level := markup[m[2]]
		if level < '3' {
			continue
		}
		sec := strings.LastIndex(markup[:m[0]], "<section ")
		if sec < 0 || !strings.Contains(markup[sec:sec+120], `class="pane"`) {
			probs = append(probs, fmt.Sprintf("静态标记里 %q 处的 <h%c> 不在任何面板里——面板标题 h2 是它在页面上唯一合法的上级，跳级（c_uolixi）", strings.TrimSpace(markup[m[0]:m[0]+40]), level))
			continue
		}
		before := setHeadingRE.FindAllStringSubmatchIndex(markup[sec:m[0]], -1)
		if len(before) == 0 || markup[sec:][before[len(before)-1][2]]+1 != level {
			probs = append(probs, fmt.Sprintf("静态标记里 %q 处的 <h%c> 前面紧挨的标题不是 h%c——面板里跳级（c_uolixi）", strings.TrimSpace(markup[m[0]:m[0]+40]), level, level-1))
		}
	}
	if js := setFormJS(page); strings.Contains(js, "createElement('h1')") {
		probs = append(probs, "主脚本开始自造 <h1>——页面 h1 只能是会话标题那一个（c_uolixi）")
	}

	// 视觉不变：两条标题规则带着 margin:0（清 UA 的标题外边距）与原有的字号 / 字重。
	code := styleCode(page)
	for sel, need := range map[string][]string{
		"#conv-title {": {"margin: 0;", "font-size: 14px;", "font-weight: 600;"},
		".pane-title {": {"margin: 0;", "font-size: 16px;", "line-height: 24px;", "font-weight: 600;"},
	} {
		rule := cssRuleAt(code, sel)
		if rule == "" {
			probs = append(probs, fmt.Sprintf("%s 规则不见了——标题失去样式（c_uolixi）", sel))
			continue
		}
		for _, d := range need {
			if !strings.Contains(rule, d) {
				probs = append(probs, fmt.Sprintf("%s 少了 %q——它现在是标题标签，UA 的外边距 / 2em 字号会顶出来，标题视觉变了（c_uolixi）", sel, d))
			}
		}
	}
	return probs
}

// TestWeb_PageHeadingOutline is the GOOD state.
func TestWeb_PageHeadingOutline(t *testing.T) {
	if probs := headingOutlineProblems(webPage); len(probs) > 0 {
		t.Errorf("标题层级守卫对当前页面报红（好样本应绿）：\n%s", strings.Join(probs, "\n"))
	}
}

// TestWeb_HeadingOutlineGuardDetects: constructed regressions.
func TestWeb_HeadingOutlineGuardDetects(t *testing.T) {
	t.Parallel()
	page := string(webPage)
	for _, tc := range []struct{ name, from, to, want string }{
		{name: "会话标题退回 span（全页无 h1）", from: `<h1 id="conv-title">新会话</h1>`, to: `<span id="conv-title">新会话</span>`, want: "0 个 <h1>"},
		{name: "面板标题也做 h1（同屏两个）", from: `<h2 class="pane-title">统计</h2>`, to: `<h1 class="pane-title">统计</h1>`, want: "2 个 <h1>"},
		{name: "面板标题退回 span", from: `<h2 class="pane-title">审计</h2>`, to: `<span class="pane-title">审计</span>`, want: "pane-title"},
		{name: "面板标题丢了类名", from: `<h2 class="pane-title">记忆</h2>`, to: `<h2>记忆</h2>`, want: `class="pane-title"`},
		{name: "面板 h2 下直接跳 h4", from: `<h3>跨会话趋势</h3>`, to: `<h4>跨会话趋势</h4>`, want: "跳级"},
		{name: "会话标题规则丢了 margin:0", from: "font-size: 14px; font-weight: 600; margin: 0; }", to: "font-size: 14px; font-weight: 600; }", want: "#conv-title {"},
		{name: "面板标题规则丢了 margin:0", from: "white-space: nowrap; margin: 0; }", to: "white-space: nowrap; }", want: ".pane-title {"},
		{name: "主脚本自造 h1", from: "function cardTitle(text) {\n  const h = document.createElement('h3');", to: "function cardTitle(text) {\n  const h = document.createElement('h1');", want: "自造 <h1>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			corrupt := strings.Replace(page, tc.from, tc.to, 1)
			if corrupt == page {
				t.Fatalf("锚点漂了：%q 在页面上不存在——换仍存在的锚点", tc.from)
			}
			probs := headingOutlineProblems([]byte(corrupt))
			if len(probs) == 0 {
				t.Fatalf("破坏后未检出——断言对这种形状是空的")
			}
			if !strings.Contains(strings.Join(probs, "\n"), tc.want) {
				t.Errorf("失败信息应点名 %q，得：%s", tc.want, strings.Join(probs, "\n"))
			}
		})
	}
}

// ctlBorderProblems returns one entry per broken piece of the control-border
// rule (B above); empty means the page is in the good state.
func ctlBorderProblems(page []byte) []string {
	var probs []string
	pageStr := string(page)
	code := styleCode(page)

	// 数值半：按主题实算（token 改值只要守住底线就放行，掉过线就红）。
	ringTok := ""
	if m := setOutlineTokRE.FindStringSubmatch(cssRuleAt(code, ".set-ctl:focus-visible {")); m != nil {
		ringTok = m[1]
	} else {
		probs = append(probs, ".set-ctl:focus-visible 不再是「outline: 2px solid var(--…)」——取不到环色 token，焦点环对未聚焦态的对比无从实算（c_uolixi）")
	}
	for _, theme := range setFormThemes {
		block, err := cssBlockAt(pageStr, theme.anchor)
		if err != nil {
			probs = append(probs, fmt.Sprintf("%s token 块：%v", theme.name, err))
			continue
		}
		for _, tok := range []string{"--seek-line", "--seek-line-2"} {
			if got, ok := cssToken(block, tok); !ok || got != setSeparatorWant[theme.name][tok] {
				probs = append(probs, fmt.Sprintf("%s：分隔线 token %s 的值成了 %q（原值 %s）——本卡只抬输入控件的框线，列表分隔线保持原淡线（c_uolixi）", theme.name, tok, got, setSeparatorWant[theme.name][tok]))
			}
		}
		ctl, ok := cssToken(block, setInputBorderTok)
		if !ok {
			probs = append(probs, fmt.Sprintf("%s：token 块里缺 %s——输入控件框线无处取色（c_uolixi）", theme.name, setInputBorderTok))
			continue
		}
		// surface 实算框线对一块底面的对比，返回该底面的 hex（取不到则空）。
		surface := func(name string) string {
			hex, _ := cssToken(block, name)
			if !strings.HasPrefix(hex, "#") {
				probs = append(probs, fmt.Sprintf("%s：%s 不是不透明的 hex token（%q）", theme.name, name, hex))
				return ""
			}
			line, err := blendOver(ctl, hex)
			if err != nil {
				probs = append(probs, fmt.Sprintf("%s：%s %q 解析不了：%v", theme.name, setInputBorderTok, ctl, err))
				return ""
			}
			if r := wcagContrast(line, hex); r < 3 {
				probs = append(probs, fmt.Sprintf("%s：输入控件框线 %s 对 %s %s = %.2f:1，want >= 3:1（UI 组件对其相邻表面，WCAG 1.4.11）", theme.name, line, name, hex, r))
			}
			return hex
		}
		modal := surface("--seek-modal")
		surface("--seek-inset")
		surface("--seek-panel")
		if ringTok == "" || modal == "" {
			continue
		}
		ringRaw, _ := cssToken(block, ringTok)
		ring, err := blendOver(ringRaw, modal)
		if err != nil {
			probs = append(probs, fmt.Sprintf("%s：焦点环 token %s 解析不了：%v", theme.name, ringTok, err))
			continue
		}
		if line, _ := blendOver(ctl, modal); wcagContrast(ring, line) < 3 {
			probs = append(probs, fmt.Sprintf("%s：焦点环 %s 对未聚焦框线 %s = %.2f:1，want >= 3:1——框线抬到 3:1 以上之后石板灰的环认不出来了（焦点指示器 vs 未聚焦态）", theme.name, ring, line, wcagContrast(ring, line)))
		}
		if r := wcagContrast(ring, modal); r < 3 {
			probs = append(probs, fmt.Sprintf("%s：焦点环 %s 对弹窗底 %s = %.2f:1，want >= 3:1（焦点指示器对相邻色）", theme.name, ring, modal, r))
		}
		// 勾选态是本卡新画的：填充对底面（状态指示）、勾对填充（图形对象）都要过 3:1。
		cta, _ := cssToken(block, "--seek-cta")
		ctaFg, _ := cssToken(block, "--seek-cta-fg")
		ctaHex, err := blendOver(cta, modal)
		if err != nil || !strings.HasPrefix(ctaFg, "#") {
			probs = append(probs, fmt.Sprintf("%s：--seek-cta %q / --seek-cta-fg %q 解析不了：%v", theme.name, cta, ctaFg, err))
			continue
		}
		if r := wcagContrast(ctaHex, modal); r < 3 {
			probs = append(probs, fmt.Sprintf("%s：勾选态填充 %s 对弹窗底 %s = %.2f:1，want >= 3:1（自绘 checkbox 的选中态只靠它识别）", theme.name, ctaHex, modal, r))
		}
		if r := wcagContrast(ctaFg, ctaHex); r < 3 {
			probs = append(probs, fmt.Sprintf("%s：勾色 %s 对勾选态填充 %s = %.2f:1，want >= 3:1（图形对象对其相邻色，WCAG 1.4.11）", theme.name, ctaFg, ctaHex, r))
		}
	}

	// 载体半：规则两侧对得上。
	base := cssRuleAt(code, ".set-ctl {")
	if !strings.Contains(base, "border: 1px solid var("+setInputBorderTok+");") {
		probs = append(probs, fmt.Sprintf(".set-ctl 的框线不走 var(%s)——文本框 / 下拉退回分隔线那档（亮色约 1.3:1），边界又看不出来（c_uolixi）", setInputBorderTok))
	}
	cb := cssRuleAt(code, setCbRuleSel)
	for _, need := range []string{"appearance: none;", "border: 1px solid var(" + setInputBorderTok + ");", setCbRadius} {
		if !strings.Contains(cb, need) {
			probs = append(probs, fmt.Sprintf("开关 checkbox 规则少了 %s——原生框线的颜色作者管不到（亮约 1.9:1、暗约 2.73:1），压不到 3:1（c_uolixi）；4px 圆角是外形辨识的一半（18px 盒配 8px 圆角就成了圆环，读成单选，c_npkfa5）", need))
		}
	}
	if !strings.Contains(code, setForcedColorsRule) {
		probs = append(probs, "少了 forced-colors 回退——Windows 高对比下系统接管填充、渐变勾消失，勾选态看不出来（c_uolixi）")
	}
	if row := cssRuleAt(code, ".set-row {"); !strings.Contains(row, "border-bottom: 1px solid var(--seek-line-2);") {
		probs = append(probs, ".set-row 的行分隔线不再是 var(--seek-line-2)——设置行之间的淡线被抬亮，整张表单变重（c_uolixi）")
	}
	// 设置控件的规则不得拿分隔线 token 画整框（失效态除外：inactive 不在 1.4.11 管辖内）。
	for _, r := range cssRuleRE.FindAllStringSubmatch(code, -1) {
		sel := strings.Join(strings.Fields(r[1]), " ")
		if (!strings.Contains(sel, ".set-ctl") && !strings.Contains(sel, ".set-switch")) || strings.Contains(sel, ":disabled") {
			continue
		}
		for _, d := range cssDeclRE.FindAllStringSubmatch(r[2], -1) {
			if d[1] != "border" && d[1] != "border-color" {
				continue
			}
			for _, sep := range []string{"--seek-line", "--seek-line-2"} {
				if strings.Contains(d[2], "var("+sep+")") {
					probs = append(probs, fmt.Sprintf("设置控件规则 %s 拿分隔线 token var(%s) 画框——输入控件的边界要 >= 3:1，该走 var(%s)（c_uolixi）", sel, sep, setInputBorderTok))
				}
			}
		}
	}
	return probs
}

// TestWeb_PageCtlBorderContrast is the GOOD state.
func TestWeb_PageCtlBorderContrast(t *testing.T) {
	if probs := ctlBorderProblems(webPage); len(probs) > 0 {
		t.Errorf("输入控件框线守卫对当前页面报红（好样本应绿）：\n%s", strings.Join(probs, "\n"))
	}
}

// TestWeb_CtlBorderGuardDetects: constructed regressions.
func TestWeb_CtlBorderGuardDetects(t *testing.T) {
	t.Parallel()
	page := string(webPage)
	for _, tc := range []struct{ name, from, to, want string }{
		{
			// 阈值含等号不含四舍五入：2.98:1 不过线。
			name: "亮色框线压回 3:1 以下", from: "--seek-line-ctl:#7e8797;", to: "--seek-line-ctl:#8e96a4;", want: "want >= 3:1（UI 组件",
		},
		{name: "暗色 token 被删", from: "    --seek-line-ctl:#6d7686;", to: "", want: "缺 --seek-line-ctl"},
		{name: "文本框框线退回分隔线档", from: "background: var(--seek-inset); border: 1px solid var(--seek-line-ctl);\n             border-radius: 8px; padding: 5px 8px;", to: "background: var(--seek-inset); border: 1px solid var(--seek-line);\n             border-radius: 8px; padding: 5px 8px;", want: ".set-ctl 的框线不走"},
		{name: "checkbox 交回原生画法", from: "{ appearance: none; -webkit-appearance: none; margin: 0; padding: 0;", to: "{ margin: 0; padding: 0;", want: "appearance: none;"},
		{name: "checkbox 框线退回分隔线档", from: "border: 1px solid var(--seek-line-ctl); border-radius: 4px; background: var(--seek-inset); }", to: "border: 1px solid var(--seek-line); border-radius: 4px; background: var(--seek-inset); }", want: "拿分隔线 token"},
		{name: "开关圆角退回大圆角档", from: "border-radius: 4px; background: var(--seek-inset); }", to: "border-radius: 8px; background: var(--seek-inset); }", want: "4px 圆角"},
		{name: "焦点环退回石板灰", from: ".set-ctl:focus-visible { outline: 2px solid var(--seek-fg); outline-offset: 1px; }", to: ".set-ctl:focus-visible { outline: 2px solid var(--seek-line-focus); outline-offset: 1px; }", want: "焦点环"},
		{name: "勾选态填充被调淡", from: "--seek-cta:   #3565d2;", to: "--seek-cta:   #9dbcff;", want: "勾选态填充"},
		{name: "勾色与填充靠拢", from: "--seek-cta-fg:#ffffff;", to: "--seek-cta-fg:#9dbcff;", want: "勾色"},
		{name: "行分隔线被抬亮", from: "border-bottom: 1px solid var(--seek-line-2); }\n  .set-row:last-child", to: "border-bottom: 1px solid var(--seek-line-ctl); }\n  .set-row:last-child", want: "行分隔线"},
		{name: "分隔线 token 被改值", from: "--seek-line-2:rgba(0,0,0,.04);", to: "--seek-line-2:rgba(0,0,0,.08);", want: "列表分隔线保持原淡线"},
		{name: "forced-colors 回退被删", from: "@media (forced-colors: active) { .set-switch input[type=\"checkbox\"] { appearance: auto; -webkit-appearance: auto; } }", to: "", want: "forced-colors"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			corrupt := strings.Replace(page, tc.from, tc.to, 1)
			if corrupt == page {
				t.Fatalf("锚点漂了：%q 在页面上不存在——换仍存在的锚点", tc.from)
			}
			probs := ctlBorderProblems([]byte(corrupt))
			if len(probs) == 0 {
				t.Fatalf("破坏后未检出——断言对这种形状是空的")
			}
			if !strings.Contains(strings.Join(probs, "\n"), tc.want) {
				t.Errorf("失败信息应点名 %q，得：%s", tc.want, strings.Join(probs, "\n"))
			}
		})
	}
}
