package controlplane

import (
	"fmt"
	"strings"
	"testing"
)

// 跨会话趋势图的读数面：读屏 / 键盘拿得到数值（卡 c_3yepjb，WCAG 2.2 A 级
// 两条：1.1.1 Non-text Content、2.1.1 Keyboard）。
//
// 症状（2026-12-24 页面审查，镜头 08/15/22/29）：svg 只有 role="img" + 一句
// aria-label。role=img 把图内 <text>（tok 23K 等峰值标签）挡在可访问树外，
// 逐点数值只活在 #trend-tip 里；而 tip 只接在透明 hit rect 的 pointermove
// 上，rect 不可聚焦，键盘用户够不着。go test 与全部无头套件照绿——这条
// 缺陷面此前没有任何断言看得见（无头断言读 textContent / dataset，不读
// 可访问树）。
//
// 修法两块，这里逐件钉住：
//	  ① 图形整体下沉到内层 <g role="img" aria-label aria-describedby>，
//	     <desc>（三条线首 / 末 / 峰摘要）是它的长描述。role=img 只挂内层
//	     <g>、不挂 svg 根：它令后代对读屏不存在，「可聚焦后代豁免」各家
//	     UA 不一，键盘游标必须是它的兄弟而不是后代。
//	  ② hit rect tabindex="0" + role="slider"（读屏的浏览模式只对滑块类
//	     控件放行方向键）+ keydown（←/→）驱动 show(i)、聚焦即出读数、
//	     #trend-tip 带 role="status" 让读屏逐点播报、rect 自带焦点指示器
//	     （2.4.7 Focus Visible——SVG 子元素上 outline 各家渲染不一，用
//	     stroke）、卡被整块换成提示时焦点还给窗口钮（不掉回 body）。
// 另钉一条「不做」：不写 <title>——浏览器把它当原生 tooltip，悬停时与
// #trend-tip 出双气泡；可访问名由 aria-label 承担。
//
// 好样本跑 webPage；坏样本由 Detect 测试对同一份字节做替换而来（不落夹具，
// 页面漂了守卫也不会跟着漂），证明每条断言不是空转。

// trendA11yPieces: 每件都是读数面的一块承重件；needle 是页面源码里的唯一
// 形状（Detect 靠 Replace 掉第一处来造假样本，不唯一就会抽错地方）。
var trendA11yPieces = []struct{ needle, what string }{
	{`svgEl('g', { role: 'img', 'aria-label': alt, 'aria-describedby': 'trend-desc' })`, "内层 <g role=img> 的可访问名与 aria-describedby（1.1.1）"},
	{`svgEl('desc', { id: 'trend-desc' })`, "<desc>（三条线首/末/峰摘要，1.1.1）"},
	{`svgEl('svg', { viewBox: '0 0 ' + W + ' ' + H, width: W, height: H });`, "不带 role 的 svg 根（role=img 挂根上会把游标关进可访问树外）"},
	{`svg.append(pic, hit);`, "图形与游标互为兄弟（游标不在 role=img 里面）"},
	{`fill: 'transparent', tabindex: '0', role: 'slider'`, "hit rect 的 tabindex=0 + role=slider（2.1.1）"},
	{`hit.addEventListener('keydown'`, "hit rect 的 keydown 监听（2.1.1）"},
	{`'ArrowLeft'`, "← 键"},
	{`'ArrowRight'`, "→ 键"},
	{`hit.addEventListener('focus'`, "聚焦即出读数"},
	{`tip.setAttribute('role', 'status')`, "#trend-tip 的 role=status（读屏逐点播报）"},
	{`#trend-plot rect[tabindex]:focus-visible { stroke:`, "hit rect 的焦点指示器（2.4.7）"},
	{`trendHint('还没有历史会话，先跑几个会话再来看', keep >= 0)`, "空态时把焦点还给窗口钮"},
	{`trendTools.querySelector('.tbtn.on').focus()`, "焦点交还的落点（当前窗口钮）"},
}

func trendA11yProblems(page string) []string {
	var probs []string
	for _, p := range trendA11yPieces {
		if !strings.Contains(page, p.needle) {
			probs = append(probs, fmt.Sprintf("趋势图读数面缺%s：页面上找不到 %q", p.what, p.needle))
		}
	}
	if strings.Contains(page, "svgEl('title'") {
		probs = append(probs, "趋势图 svg 写了 <title>：浏览器把它当原生 tooltip，悬停时与 #trend-tip 出双气泡——可访问名走 aria-label")
	}
	return probs
}

// TestWeb_PageTrendA11yReadout 是好样本：内嵌页面必须零问题。
func TestWeb_PageTrendA11yReadout(t *testing.T) {
	if probs := trendA11yProblems(string(webPage)); len(probs) > 0 {
		t.Errorf("趋势图读数面守卫对当前页面报红（好样本应绿）：%s", strings.Join(probs, "; "))
	}
}

// TestWeb_TrendA11yDetects 是坏样本（本卡修之前的形状）：逐件抽掉，守卫必须
// 恰报一条并点名那一件——证明每条断言各自咬得住；再塞一个 <title> 回去，
// 「不做」那条也要红。
func TestWeb_TrendA11yDetects(t *testing.T) {
	for _, p := range trendA11yPieces {
		corrupt := strings.Replace(string(webPage), p.needle, "", 1)
		if corrupt == string(webPage) {
			t.Fatalf("锚点漂了：页面上找不到 %q", p.needle)
		}
		probs := trendA11yProblems(corrupt)
		if len(probs) != 1 || !strings.Contains(probs[0], p.what) {
			t.Errorf("抽掉 %q 应恰报 1 条并点名%s，得 %d 条：%s", p.needle, p.what, len(probs), strings.Join(probs, "; "))
		}
	}
	anchor := "pic.appendChild(desc);"
	withTitle := strings.Replace(string(webPage), anchor, anchor+" pic.appendChild(svgEl('title', {}));", 1)
	if withTitle == string(webPage) {
		t.Fatalf("锚点漂了：页面上找不到 %q", anchor)
	}
	probs := trendA11yProblems(withTitle)
	if len(probs) != 1 || !strings.Contains(probs[0], "<title>") {
		t.Errorf("给图形加 <title> 应恰报 1 条点名 <title>，得 %d 条：%s", len(probs), strings.Join(probs, "; "))
	}
}
