package controlplane

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

var (
	// #side-nav 容器的静态标记。容器里不套 div，第一个 </div> 就是它的收尾。
	sideNavBlockRE = regexp.MustCompile(`(?s)<div id="side-nav">(.*?)</div>`)
	// 一个按钮的整段静态标记：开标签属性 + 内容。
	sideNavBtnRE = regexp.MustCompile(`(?s)<button\b([^>]*)>(.*?)</button>`)
	// 开标签上的 id / aria-label；内容里的可见文字 .lbl（在场看类名，文字只认「纯文字一个 span」）。
	sideNavIDRE        = regexp.MustCompile(`\bid="([^"]*)"`)
	sideNavAriaLabelRE = regexp.MustCompile(`\baria-label="([^"]*)"`)
	sideNavLblTextRE   = regexp.MustCompile(`<span class="lbl">([^<]*)</span>`)
	sideNavLblClassRE  = regexp.MustCompile(`\bclass="(?:[^"]*\s)?lbl(?:\s[^"]*)?"`)
	// 静态标记里的 HTML 注释：整段注释掉的入口钮不算在场。
	sideNavHTMLCommentRE = regexp.MustCompile(`(?s)<!--.*?-->`)
	// 裸 setBtn() 吃面板钮：首参以 .btn 结尾（p.btn / panes[name].btn）。
	sideNavRawSetBtnRE = regexp.MustCompile(`\bsetBtn\(\s*[\w.\[\]]+\.btn\b`)
)

// sideNavNamedIDs：卡面点名的五个入口钮。少一个，守卫就少了前提——宁可红。
var sideNavNamedIDs = []string{"mem-btn", "stat-btn", "agents-btn", "hk-btn", "set-btn"}

// setPaneBtnSrc：名称同步 helper 的全文（钉的是「setBtn 之后写 aria-label」这个契约）。
const setPaneBtnSrc = `function setPaneBtn(btn, icon, text) {
  setBtn(btn, icon, text);
  btn.setAttribute('aria-label', text);
}`

const sideNavNameHint = "图标轨态（body.side-rail）把 #side .lbl 设 display:none，文字随之掉出可访问树，名称只能来自 aria-label（c_n6zir2）"

func sideNavNameProblems(page []byte) []string {
	var problems []string
	// 注释换成等量换行：剥了注释，报出的行号仍指得回源文件。
	keepLines := func(s string) string { return strings.Repeat("\n", strings.Count(s, "\n")) }
	// M：静态标记。HTML 注释先剥——整段注释掉的入口钮不算在场。
	m := sideNavBlockRE.FindSubmatch([]byte(sideNavHTMLCommentRE.ReplaceAllStringFunc(string(page), keepLines)))
	if m == nil {
		return []string{`页面上找不到 <div id="side-nav">…</div>——名称守卫的前提破了，要挪走就连断言一起改（c_n6zir2）`}
	}
	seen := map[string]bool{}
	for _, b := range sideNavBtnRE.FindAllSubmatch(m[1], -1) {
		open, inner := string(b[1]), string(b[2])
		id := ""
		if im := sideNavIDRE.FindStringSubmatch(open); im != nil {
			id = im[1]
		}
		seen[id] = true
		// .lbl 在场而文字认不出（嵌了子元素等）：是红，不是放行——放行等于同文检查
		// 对这个钮静默失效。
		lbl, hasLbl := "", sideNavLblClassRE.MatchString(inner)
		if tm := sideNavLblTextRE.FindStringSubmatch(inner); tm != nil {
			lbl = tm[1]
		}
		lm := sideNavAriaLabelRE.FindStringSubmatch(open)
		switch {
		case lm == nil:
			problems = append(problems, fmt.Sprintf("#side-nav 按钮 #%s 没有 aria-label——%s", id, sideNavNameHint))
		case lm[1] == "":
			problems = append(problems, fmt.Sprintf("#side-nav 按钮 #%s 的 aria-label 是空串——空名称等于没名称（c_n6zir2）", id))
		case hasLbl && lbl == "":
			problems = append(problems, fmt.Sprintf("#side-nav 按钮 #%s 的 .lbl 不是「纯文字一个 span」——同文检查认不出这个形状；确属有意就连断言一起改（c_n6zir2）", id))
		case lbl != "" && lm[1] != lbl:
			problems = append(problems, fmt.Sprintf("#side-nav 按钮 #%s 的 aria-label「%s」与可见文字「%s」不同文——念出来的名字里没有看得见的字（WCAG 2.5.3，c_n6zir2）", id, lm[1], lbl))
		}
	}
	for _, id := range sideNavNamedIDs {
		if !seen[id] {
			problems = append(problems, fmt.Sprintf("#side-nav 里不见了 #%s——卡面点名的五个入口钮之一；要挪走就连断言一起改（c_n6zir2）", id))
		}
	}

	// J：改写路径。注释里的代码不算在场：先剥块注释、再剥整行 //（顺序同 a11yform 的
	// setFormJS；块注释带换行，换成等量换行）。扫整页而不只扫主脚本，也是为了行号
	// 指得回 webfrontend.html。
	js := jsLineCommentRE.ReplaceAllString(jsBlockCommentRE.ReplaceAllStringFunc(string(page), keepLines), "")
	if !strings.Contains(js, setPaneBtnSrc) {
		problems = append(problems, "setPaneBtn() 不在了或不再同步 aria-label——面板打开、按钮重建成「聊天」后读屏还念原名（c_n6zir2）")
	}
	for _, at := range sideNavRawSetBtnRE.FindAllIndex([]byte(js), -1) {
		line := strings.Count(js[:at[0]], "\n") + 1
		problems = append(problems, fmt.Sprintf("webfrontend.html 第 %d 行拿裸 setBtn() 改面板入口钮——名称不跟着文字换，走 setPaneBtn()（c_n6zir2）", line))
	}
	return problems
}

// TestWeb_PageSideNavNamed is the GOOD state: the embedded page as shipped
// names every #side-nav button. The paired Detect* test proves each check
// goes red on constructed corruption.
func TestWeb_PageSideNavNamed(t *testing.T) {
	if probs := sideNavNameProblems(webPage); len(probs) > 0 {
		t.Errorf("侧栏入口钮名称守卫对当前页面报红（好样本应绿）：\n%s", strings.Join(probs, "\n"))
	}
}

// TestWeb_SideNavNameGuardDetects: constructed regressions, one per failure
// shape the guard exists for. Every case transforms the real page and must
// both actually change it and go red naming the lost piece.
func TestWeb_SideNavNameGuardDetects(t *testing.T) {
	t.Parallel()
	page := string(webPage)
	const memOpen = `<button id="mem-btn" type="button" aria-label="记忆">`
	const memFull = memOpen + `<svg class="ic" aria-hidden="true"><use href="#i-brain"/></svg><span class="lbl">记忆</span></button>`
	const setFull = `<button id="set-btn" type="button" aria-label="设置"><svg class="ic" aria-hidden="true"><use href="#i-settings"/></svg><span class="lbl">设置</span></button>`
	for _, tc := range []struct{ name, from, to, want string }{
		{name: "aria-label 被删", from: memOpen, to: `<button id="mem-btn" type="button">`, want: "#mem-btn 没有 aria-label"},
		{name: "aria-label 是空串", from: memOpen, to: `<button id="mem-btn" type="button" aria-label="">`, want: "#mem-btn 的 aria-label 是空串"},
		{name: "aria-label 与 .lbl 不同文", from: memOpen, to: `<button id="mem-btn" type="button" aria-label="回忆">`, want: "#mem-btn 的 aria-label「回忆」与可见文字「记忆」不同文"},
		{name: "入口钮挪出 #side-nav", from: setFull + "\n      </div>", to: "</div>\n      " + setFull, want: "不见了 #set-btn"},
		{name: "入口钮被整段注释掉", from: memFull, to: "<!-- " + memFull + " -->", want: "不见了 #mem-btn"},
		{name: ".lbl 里嵌了子元素", from: `<span class="lbl">记忆</span></button>`, to: `<span class="lbl">记<b>忆</b></span></button>`, want: ".lbl 不是"},
		{name: "setPaneBtn 不再同步名称", from: "  setBtn(btn, icon, text);\n  btn.setAttribute('aria-label', text);\n}", to: "  setBtn(btn, icon, text);\n}", want: "setPaneBtn() 不在了"},
		{name: "setPaneBtn 只剩注释", from: "function setPaneBtn(btn, icon, text) {", to: "// function setPaneBtn(btn, icon, text) {", want: "setPaneBtn() 不在了"},
		{name: "关闭改写点退回裸 setBtn", from: "setPaneBtn(p.btn, p.icon, p.label);", to: "setBtn(p.btn, p.icon, p.label);", want: "裸 setBtn()"},
		{name: "打开改写点退回裸 setBtn", from: "setPaneBtn(panes[name].btn, 'chat', '聊天');", to: "setBtn(panes[name].btn, 'chat', '聊天');", want: "裸 setBtn()"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			corrupt := strings.Replace(page, tc.from, tc.to, 1)
			if corrupt == page {
				t.Fatalf("锚点漂了：%q 在页面上不存在——换仍存在的锚点", tc.from)
			}
			probs := sideNavNameProblems([]byte(corrupt))
			if len(probs) == 0 {
				t.Fatalf("破坏后未检出——断言对这种形状是空的")
			}
			if !strings.Contains(strings.Join(probs, "\n"), tc.want) {
				t.Errorf("失败信息应点名 %q，得：%s", tc.want, strings.Join(probs, "\n"))
			}
		})
	}

	// 新加进轨里的图标钮同样受管：没有可见文字时名称只能全靠 aria-label。
	t.Run("新图标钮不带名称", func(t *testing.T) {
		corrupt := strings.Replace(page, memFull, memFull+"\n        "+`<button id="x-btn" type="button"><svg class="ic" aria-hidden="true"><use href="#i-x"/></svg></button>`, 1)
		probs := sideNavNameProblems([]byte(corrupt))
		if len(probs) != 1 || !strings.Contains(probs[0], "#x-btn 没有 aria-label") {
			t.Errorf("新图标钮缺名称应恰报一条并点名 #x-btn，得：%s", strings.Join(probs, "\n"))
		}
	})

	// 反向：这些变换不动名称来源，守卫不许红。
	for _, tc := range []struct{ name, from, to string }{
		{"属性换序", memOpen, `<button id="mem-btn" aria-label="记忆" type="button">`},
		{"可见文字与 aria-label 一起改名", memFull, strings.Replace(memFull, "记忆", "回忆", 2)},
		{"新图标钮自带名称", memFull, memFull + "\n        " + `<button id="x-btn" type="button" aria-label="X"><svg class="ic" aria-hidden="true"><use href="#i-x"/></svg></button>`},
	} {
		t.Run(tc.name+"不误红", func(t *testing.T) {
			relaxed := strings.Replace(page, tc.from, tc.to, 1)
			if relaxed == page {
				t.Fatalf("锚点漂了：%q 在页面上不存在——换仍存在的锚点", tc.from)
			}
			if probs := sideNavNameProblems([]byte(relaxed)); len(probs) > 0 {
				t.Errorf("名称来源没变，守卫不该红，得：%s", strings.Join(probs, "\n"))
			}
		})
	}
}
