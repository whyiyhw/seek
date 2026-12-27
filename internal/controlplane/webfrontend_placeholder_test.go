package controlplane

// 占位符颜色的对比度守卫（卡 c_f6jjze）。
//
// 背景（page-review 2026-12-12，镜头 19/24/25 与亮色 05）：页面 <style> 里
// ::placeholder 规则 0 条，占位符一律是浏览器默认灰 #757575——暗色 composer
// 底 3.74:1、设置输入框与审计过滤框底 3.96:1、亮色 composer 底 4.41:1，
// 破 references/color.md「对比度硬底」正文/UI 文本 4.5:1（阈值含等号、
// 不许四舍五入）。这些占位符承载的是说明（「/ 看指令」「留空 = 按已配 key
// 自动选」「token 数，≥1000」），不是装饰，所以按正文文本判。
//
// manifest 的 visual.low_contrast_pairs 只查 7×4 个 token 配对，看不见
// UA 默认色，所以一直报 0——这条通道得由这组守卫补上。
//
// 两半：
//
//	P 载体：全页有一条 ::placeholder 规则走调色板 token（不是字面色），且带
//	  opacity: 1（Firefox 对只给 color 的占位符还会再淡一档）；别处不得再
//	  给占位符换色。
//	C 数值：两套主题的该 token 对占位符实际落座的底面（composer 表单的
//	  --seek-panel、输入框的 --seek-inset、次级底的 --seek-soft）实算
//	  >= 4.5:1。token 改值只要守住底线就放行，掉过线就红。

import (
	"fmt"
	"strings"
	"testing"
)

const (
	placeholderRuleSel = "::placeholder"
	// placeholderMinRatio：正文/UI 文本的硬底（WCAG 1.4.3 / color.md）。
	placeholderMinRatio = 4.5
)

// placeholderSurfaces：占位符实际落座的底面 token。composer 表单底是 panel，
// 设置 .set-ctl / #hk-filter / #side-search / #menu .dirfilter 的底是 inset，
// 次级控件底是 soft。
var placeholderSurfaces = []string{"--seek-inset", "--seek-panel", "--seek-soft"}

// placeholderProblems returns one entry per broken piece of the placeholder
// colour rule; empty means the page is in the good state.
func placeholderProblems(page []byte) []string {
	var probs []string
	code := styleCode(page)
	rule := cssRuleAt(code, placeholderRuleSel+" {")
	if rule == "" {
		return []string{"没有 ::placeholder 规则——占位符退回浏览器默认灰（暗色输入底约 3.74–3.96:1、亮色 composer 底 4.41:1），压不到 4.5:1（c_f6jjze）"}
	}
	body := rule[strings.Index(rule, "{")+1:]

	// P：颜色必须走 token，且不许被别处改回去。
	colour := cssDecl(body, "color")
	switch {
	case colour == "":
		probs = append(probs, "::placeholder 规则里没有 color——规则在场也只是个空壳，占位符仍是浏览器默认灰（c_f6jjze）")
	case !strings.HasPrefix(colour, "var(--seek-"):
		probs = append(probs, fmt.Sprintf("::placeholder 的 color 是 %q 而不是 var(--seek-*) token——字面色绕过了两套主题，换主题时占位符不再跟着走（c_f6jjze）", colour))
	}
	if !strings.Contains(body, "opacity: 1") {
		probs = append(probs, "::placeholder 规则少了 opacity: 1——Firefox 对只给 color 的占位符还会再淡一档，实际渲出来的对比低于实算值（c_f6jjze）")
	}
	for _, r := range styleRules(page) {
		if !strings.Contains(r.sel, "placeholder") || r.sel == placeholderRuleSel {
			continue
		}
		if c := cssDecl(r.body, "color"); c != "" {
			probs = append(probs, fmt.Sprintf("规则 %s 另行给占位符换色（%s）——覆盖掉全页 ::placeholder 的取色，占位符颜色重新分裂（c_f6jjze）", r.sel, c))
		}
	}
	if !strings.HasPrefix(colour, "var(--seek-") {
		return probs // 取不到 token 就无从实算，不再编造比值
	}
	tok := strings.TrimSuffix(strings.TrimPrefix(colour, "var("), ")")

	// C：按主题实算。
	for _, theme := range setFormThemes {
		block, err := cssBlockAt(string(page), theme.anchor)
		if err != nil {
			probs = append(probs, fmt.Sprintf("%s token 块：%v", theme.name, err))
			continue
		}
		fgRaw, ok := cssToken(block, tok)
		if !ok {
			probs = append(probs, fmt.Sprintf("%s：token 块里缺 %s——占位符颜色无处取色（c_f6jjze）", theme.name, tok))
			continue
		}
		for _, surface := range placeholderSurfaces {
			bg, ok := cssToken(block, surface)
			if !ok || !strings.HasPrefix(bg, "#") {
				probs = append(probs, fmt.Sprintf("%s：底面 %s 不是不透明的 hex token（%q）", theme.name, surface, bg))
				continue
			}
			fg, err := blendOver(fgRaw, bg)
			if err != nil {
				probs = append(probs, fmt.Sprintf("%s：占位符色 %s %q 解析不了：%v", theme.name, tok, fgRaw, err))
				continue
			}
			if r := wcagContrast(fg, bg); r < placeholderMinRatio {
				probs = append(probs, fmt.Sprintf("%s：占位符 %s 对 %s %s = %.2f:1，want >= %.1f:1（正文/UI 文本硬底，阈值含等号、不许四舍五入；c_f6jjze）", theme.name, fg, surface, bg, r, placeholderMinRatio))
			}
		}
	}
	return probs
}

// TestWeb_PagePlaceholderContrast is the GOOD state: the embedded page as
// shipped satisfies both halves.
func TestWeb_PagePlaceholderContrast(t *testing.T) {
	if probs := placeholderProblems(webPage); len(probs) > 0 {
		t.Errorf("占位符对比度守卫对当前页面报红（好样本应绿）：\n%s", strings.Join(probs, "\n"))
	}
}

// TestWeb_PlaceholderGuardDetects: constructed regressions, one per failure
// shape the guard exists for. Every case transforms the real page (no fixture
// files — the guard can never rot behind a stale sample).
func TestWeb_PlaceholderGuardDetects(t *testing.T) {
	t.Parallel()
	page := string(webPage)
	const rule = `::placeholder { color: var(--seek-fg-dim); opacity: 1; }`
	if !strings.Contains(page, rule) {
		t.Fatalf("锚点漂了：%q 在页面上不存在——换仍存在的锚点", rule)
	}
	for _, tc := range []struct{ name, from, to, want string }{
		{name: "规则被删", from: rule + "\n", to: "", want: "没有 ::placeholder 规则"},
		{
			// 规则被删、只在注释里留了原文：搜原始页面会命中注释，规则其实已经不在了。
			name: "规则只剩注释", from: rule, to: "/* " + rule + " */", want: "没有 ::placeholder 规则",
		},
		{name: "颜色退回字面量", from: rule, to: `::placeholder { color: #757575; opacity: 1; }`, want: "而不是 var(--seek-*)"},
		{name: "颜色声明被拿掉", from: rule, to: `::placeholder { opacity: 1; }`, want: "没有 color"},
		{name: "少了 opacity: 1", from: rule, to: `::placeholder { color: var(--seek-fg-dim); }`, want: "少了 opacity: 1"},
		{
			// token 改值掉过 4.5:1 底线：亮色 #969ba2 对白底只剩 2.9:1 级。
			name: "token 改值掉线", from: "--seek-fg-dim: #666b71;", to: "--seek-fg-dim: #a8adb4;",
			want: "want >= 4.5:1",
		},
		{
			// 另起一条规则给某个控件换色：更具体的选择器盖掉全页取色。
			name: "某控件另给占位符换色", from: rule, to: rule + "\n  #input::placeholder { color: #757575; }",
			want: "另行给占位符换色",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			corrupt := strings.Replace(page, tc.from, tc.to, 1)
			if corrupt == page {
				t.Fatalf("锚点漂了：%q 在页面上不存在——换仍存在的锚点", tc.from)
			}
			probs := placeholderProblems([]byte(corrupt))
			if len(probs) == 0 {
				t.Fatalf("破坏后未检出——断言对这种形状是空的")
			}
			if !strings.Contains(strings.Join(probs, "\n"), tc.want) {
				t.Errorf("失败信息应点名 %q，得：%s", tc.want, strings.Join(probs, "\n"))
			}
		})
	}
}

// TestWeb_PlaceholderRatioBites: the numeric half is only worth anything if its
// floor can fail. The retired UA default grey and the pre-fix light composer
// surface go through the same 4.5:1 floor and come out red on exactly the
// pairs the review measured; the shipped token clears every surface.
func TestWeb_PlaceholderRatioBites(t *testing.T) {
	for _, c := range []struct {
		name, fg, bg string
		wantPass     bool
	}{
		{"UA 默认灰对暗色 composer 底", "#757575", "#1b1b1c", false},
		{"UA 默认灰对暗色输入框底", "#757575", "#151517", false},
		{"UA 默认灰对亮色 composer 底", "#757575", "#f9fafb", false},
		{"修补后的暗色 fg-dim 对输入框底", "#979da6", "#151517", true},
		{"修补后的亮色 fg-dim 对次级底", "#666b71", "#ebeef2", true},
	} {
		r := wcagContrast(c.fg, c.bg)
		if (r >= placeholderMinRatio) != c.wantPass {
			t.Errorf("%s：%.3f:1，want %s %.1f:1", c.name, r, map[bool]string{true: ">=", false: "<"}[c.wantPass], placeholderMinRatio)
		}
	}
}
