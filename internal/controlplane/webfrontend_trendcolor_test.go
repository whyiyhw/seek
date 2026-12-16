package controlplane

import (
	"fmt"
	"strings"
	"testing"
)

// 跨会话趋势卡的「缓存」折线配色（卡 c_4e6y7k）。
//
// 症状（镜头 08/15/22/29，2026-12-15 页面审查）：同一张统计页上，同一个指标
// ——缓存命中——上下两种颜色。「前缀缓存」卡的命中率条（.stat-bar .hit）画
// --seek-ok（亮 #14703c / 暗 #22c55e），而「跨会话趋势」第三条折线「缓存」
// （.tline.cache / .tdot.cache）画的是 --seek-warn（亮 #8a5a00 / 暗 #f59e0b）。
// 缓存命中率在这里不表达任何警告，这是 references/color.md
// 「状态色被当装饰用」+「同一语义出现多个不同色值」两条同时踩中；先例
// c_25qyta 只覆盖了审计面板。
//
// 取卡面第一条路：不开新系列色 token，缓存线直接与命中率条同用 --seek-ok。
// 三条趋势线里只有缓存线带状态级色相（tok / 成本走 --seek-fg / --seek-usd），
// 所以这里只钉缓存线的两条规则、它与命中率条的同一 token 关系，以及该色
// 对卡片底（--seek-panel / --seek-inset）的两主题非文本 ≥3:1。
//
// 好样本跑 webPage；坏样本由 Detect 测试对同一份字节做替换而来（不落夹具，
// 页面漂了守卫也不会跟着漂），证明这条断言不是空转。

func trendCacheColorProblems(page string) []string {
	var probs []string

	// ① 缓存线与它的点必须是 --seek-ok，且整条规则里不许再出现状态色
	// （--seek-warn / --seek-err）——同一规则内后写的覆盖行也要被抓住，
	// 所以查整条规则而不是揉成子串。
	for _, sel := range []string{".tline.cache {", ".tdot.cache {"} {
		rule := cssRuleAt(page, sel)
		if rule == "" {
			probs = append(probs, fmt.Sprintf("页面找不到规则 %q —— 抽样锚点漂了（趋势图配色守卫无从运行）", sel))
			continue
		}
		if !strings.Contains(rule, "var(--seek-ok)") {
			probs = append(probs, fmt.Sprintf("%s 不与命中率条同用 --seek-ok：%q", sel, rule))
		}
		if strings.Contains(rule, "seek-warn") || strings.Contains(rule, "seek-err") {
			probs = append(probs, fmt.Sprintf("%s 仍把状态色当装饰用（缓存命中率不表达警告）：%q", sel, rule))
		}
	}

	// ② 同一语义同一色值：命中率条与缓存线必须解析到同一个 token，否则
	// 「同屏两种颜色」会以别的方式回来（例如日后把条子改成第三条线）。
	hit := cssRuleAt(page, ".stat-bar .hit {")
	if !strings.Contains(hit, "var(--seek-ok)") {
		probs = append(probs, fmt.Sprintf("命中率条 .stat-bar .hit 不再走 --seek-ok：%q", hit))
	}

	// ③ 数值半边：两主题下 --seek-ok 对趋势卡所在底（trend-card 是
	// .stat-card，底 --seek-panel；页面主底 --seek-inset）非文本 ≥3:1。
	// 比例从 token 块里现算，日后重新调色只要门槛还在就放行。
forTheme:
	for _, theme := range []struct {
		name   string
		anchor string
	}{
		{"dark", `  :root {`},
		{"light", `  :root[data-theme="light"] {`},
	} {
		block, err := cssBlockAt(page, theme.anchor)
		if err != nil {
			probs = append(probs, fmt.Sprintf("%s token 块：%v", theme.name, err))
			continue
		}
		ok, found := cssToken(block, "--seek-ok")
		if !found || !strings.HasPrefix(ok, "#") {
			probs = append(probs, fmt.Sprintf("%s：--seek-ok 不是不透明 hex token（%q）", theme.name, ok))
			continue forTheme
		}
		for _, surface := range []string{"--seek-panel", "--seek-inset"} {
			hex, found := cssToken(block, surface)
			if !found || !strings.HasPrefix(hex, "#") {
				probs = append(probs, fmt.Sprintf("%s：%s 不是不透明 hex token（%q）", theme.name, surface, hex))
				continue
			}
			if r := wcagContrast(ok, hex); r < 3 {
				probs = append(probs, fmt.Sprintf("%s：缓存线色 %s 对 %s %s = %.2f:1，want >= 3:1（图形元素对卡底，c_4e6y7k）",
					theme.name, ok, surface, hex, r))
			}
		}
	}
	return probs
}

// TestWeb_PageTrendCacheLineColorRoles 是好样本：内嵌页面必须零问题。
func TestWeb_PageTrendCacheLineColorRoles(t *testing.T) {
	if probs := trendCacheColorProblems(string(webPage)); len(probs) > 0 {
		t.Errorf("趋势卡配色守卫对当前页面报红（好样本应绿）：%s", strings.Join(probs, "; "))
	}
}

// TestWeb_TrendCacheColorDetectsStatusColor 是坏样本（本卡修之前的形状）：
// 把缓存线换回 --seek-warn，守卫必须点名它；顺带把命中率条换成 warn，
// 证明「同屏两色」这一半也确实咬得住——否则整组断言可能只是碰巧为绿。
func TestWeb_TrendCacheColorDetectsStatusColor(t *testing.T) {
	t.Run("cache line back to warn", func(t *testing.T) {
		corrupt := strings.Replace(string(webPage),
			".tline.cache { stroke: var(--seek-ok); }",
			".tline.cache { stroke: var(--seek-warn); }", 1)
		if corrupt == string(webPage) {
			t.Fatal("锚点漂了：.tline.cache 不再是单行 `stroke: var(--seek-ok)` 形状")
		}
		probs := trendCacheColorProblems(corrupt)
		joined := strings.Join(probs, "; ")
		if !strings.Contains(joined, ".tline.cache") || !strings.Contains(joined, "seek-warn") {
			t.Errorf("缓存线换回 --seek-warn 未被检出（c_4e6y7k 的原始形状）：%s", joined)
		}
	})
	t.Run("hit bar repainted", func(t *testing.T) {
		corrupt := strings.Replace(string(webPage),
			".stat-bar .hit { height: 100%; background: var(--seek-ok); }",
			".stat-bar .hit { height: 100%; background: var(--seek-warn); }", 1)
		if corrupt == string(webPage) {
			t.Fatal("锚点漂了：.stat-bar .hit 不再是单行 `background: var(--seek-ok)` 形状")
		}
		if probs := trendCacheColorProblems(corrupt); len(probs) == 0 {
			t.Error("命中率条改画 --seek-warn 未检出——「同一语义同一色值」这一半是空转")
		}
	})
}
