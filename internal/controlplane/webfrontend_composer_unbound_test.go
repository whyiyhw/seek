package controlplane

// 手机宽未绑定态 composer 工具条（卡 c_rhfhxq）：≤480px 块从 c_whhdvj 起把
// #model-tag 钉成刚性（flex:none）保「模型」两字、让 #ws-chip 做唯一让位方。
// 未绑定态（modelTag.disabled = !id && !boundProject）反了：禁用的模型 chip
// 没有内容可保却仍刚性占 63px，「选择工作区」被截成「选择工…」，两枚 36×36
// 圆钮（#attach-btn / #mic 没写 flex:none）先被压成 30×36 椭圆。
//
//	U1 圆钮不让位：基线的 #attach-btn / #mic 规则各自带 flex: none——少了它，
//	   行宽不够时它们先被压扁（无头实拍 30px 宽 × 36px 高）；
//	U2 未绑定态模型 chip 退场：≤480px 块里 #model-tag:disabled 是 display: none；
//	   别的断点/桌面不许出现这条（桌面不动）；
//	U3 未绑定态工作区 chip 不吃伸缩也不抢宽：≤480px 块里
//	   .frow:has(#model-tag:disabled) #ws-chip 是 flex: 0 1 auto——grow 0 / basis
//	   auto 让 360–480px 取自然宽 104px（五字完整），shrink 1 留作 320px 的最后
//	   退路（无头实测：改回 flex: none 时 320px 行内溢出 20px、发送键被挤出
//	   输入框；留 0 1 auto 时 360–480 五字完整、320 无溢出）；只在 ≤480px 块；
//	U4 载体：renderModelChip 仍把 disabled 绑在 !id && !boundProject（没绑定且没
//	   跑过会话），否则 U2/U3 挂空；已绑定态的刚性/让位规则由 composerNarrowProblems 守着。
//
// 静态管不到真实像素，390px 镜头 02/04 与 01/03/05/19、12/26、13/27 的对照由
// scripts/web-page-review.sh 出图 + 人眼过目（c_mqz4kg）。

import (
	"fmt"
	"strings"
	"testing"
)

// selNamesExact reports whether the selector list names id as a whole item
// ("#attach-btn, #mic" yes; "#attach-btn .ic" no).
func selNamesExact(sel, id string) bool {
	for _, part := range strings.Split(sel, ",") {
		if strings.TrimSpace(part) == id {
			return true
		}
	}
	return false
}

// composerUnboundProblems returns one entry per broken piece of the unbound
// composer-row fix (U1–U4 above); empty means the page is in the good state.
func composerUnboundProblems(page []byte) []string {
	var probs []string
	rules := styleRules(page)
	shrink := map[string]float64{"#attach-btn": -1, "#mic": -1}
	hidden, wsRigid := false, false
	for _, r := range rules {
		for _, id := range []string{"#attach-btn", "#mic"} {
			if !selNamesExact(r.sel, id) {
				continue
			}
			if r.media != "" {
				probs = append(probs, fmt.Sprintf("圆钮规则 %s { … } 出现在 %s——圆钮的盒模型只在基线定义（c_rhfhxq）", r.sel, r.whereName()))
				continue
			}
			switch s := cssShrinkOf(r.body); {
			case s == 0:
				shrink[id] = 0
			case s > 0:
				shrink[id] = s
			}
		}
		if r.sel == "#model-tag:disabled" && cssDecl(r.body, "display") == "none" {
			if r.media != narrowClipBP {
				probs = append(probs, fmt.Sprintf("#model-tag:disabled 的 display: none 出现在 %s——未绑定态退场只许在 %s 块，桌面与已绑定态不动（c_rhfhxq）", r.whereName(), narrowClipBP))
				continue
			}
			hidden = true
		}
		if strings.Contains(r.sel, "#ws-chip") && strings.Contains(r.sel, ":has(#model-tag:disabled)") {
			if r.media != narrowClipBP {
				probs = append(probs, fmt.Sprintf("未绑定态工作区 chip 规则 %s 出现在 %s——只许在 %s 块（c_rhfhxq）", r.sel, r.whereName(), narrowClipBP))
				continue
			}
			switch f := strings.Fields(cssDecl(r.body, "flex")); {
			case len(f) == 1 && f[0] == "none" || len(f) == 3 && f[1] == "0" || cssDecl(r.body, "flex-shrink") == "0" || cssDecl(r.body, "flex-shrink") == "0.0":
				probs = append(probs, fmt.Sprintf("≤480px 块里 %s 写死了不收缩——320px 下该行溢出、发送键被挤出输入框（无头实测 20px）；要 flex: 0 1 auto（c_rhfhxq）", r.sel))
				continue
			case len(f) != 3 || f[0] != "0" || f[1] != "1" || f[2] != "auto":
				probs = append(probs, fmt.Sprintf("≤480px 块里 %s 不是 flex: 0 1 auto——grow 0 / basis auto 才让 360–480px 取自然宽 104px 保住「选择工作区」五字（c_rhfhxq）", r.sel))
				continue
			}
			wsRigid = true
		}
	}
	// U1
	for _, id := range []string{"#attach-btn", "#mic"} {
		switch s := shrink[id]; {
		case s < 0:
			probs = append(probs, fmt.Sprintf("基线里 %s 的规则没写 flex: none——行宽不够时 36×36 圆钮被压成 30×36 椭圆（c_rhfhxq）", id))
		case s > 0:
			probs = append(probs, fmt.Sprintf("基线里 %s 的规则给了 flex-shrink %g——圆钮会跟着行宽收缩（c_rhfhxq）", id, s))
		}
	}
	// U2
	if !hidden {
		probs = append(probs, "≤480px 块里没有 #model-tag:disabled { display: none }——未绑定态禁用的模型 chip 仍占 63px，挤掉「选择工作区」五字（c_rhfhxq）")
	}
	// U3
	if !wsRigid {
		probs = append(probs, "≤480px 块里没有 .frow:has(#model-tag:disabled) #ws-chip 的 flex: 0 1 auto——未绑定态工作区 chip 退回让位方，标签截成「选择工…」（c_rhfhxq）")
	}
	// U4
	if fn := funcBody(mainScriptOf(page), "function renderModelChip() {"); !strings.Contains(fn, "modelTag.disabled = !id && !boundProject;") {
		probs = append(probs, "renderModelChip 不再把 disabled 绑在 !id && !boundProject——未绑定态退场的载体没了着落（c_rhfhxq）")
	}
	return probs
}

// TestWeb_PageComposerUnbound is the GOOD state for the c_rhfhxq fix.
func TestWeb_PageComposerUnbound(t *testing.T) {
	if probs := composerUnboundProblems(webPage); len(probs) > 0 {
		t.Errorf("未绑定态 composer 守卫对当前页面报红（好样本应绿）：\n%s", strings.Join(probs, "\n"))
	}
}

// TestWeb_ComposerUnboundDetects: constructed regressions, each must flip
// the guard red naming the lost piece.
func TestWeb_ComposerUnboundDetects(t *testing.T) {
	page := string(webPage)
	const (
		attachFlex = "background: var(--seek-soft);\n                      flex: none; }"
		hideRule   = "    #model-tag:disabled { display: none; }\n"
		wsRule     = "    .frow:has(#model-tag:disabled) #ws-chip { flex: 0 1 auto; }\n"
	)
	for _, tc := range []struct {
		name, from, to, want string
	}{
		{name: "圆钮丢了 flex:none", from: attachFlex, to: "background: var(--seek-soft); }", want: "#attach-btn 的规则没写 flex: none"},
		{name: "圆钮改成可缩", from: attachFlex, to: "background: var(--seek-soft); flex: 1 1 auto; }", want: "圆钮会跟着行宽收缩"},
		{name: "禁用模型 chip 不藏", from: hideRule, to: "", want: "没有 #model-tag:disabled { display: none }"},
		{name: "隐藏改成 opacity", from: "#model-tag:disabled { display: none; }", to: "#model-tag:disabled { opacity: .55; }", want: "没有 #model-tag:disabled { display: none }"},
		{name: "隐藏规则只剩注释", from: hideRule, to: "    /* " + strings.TrimSpace(hideRule) + " */\n", want: "没有 #model-tag:disabled { display: none }"},
		{name: "未绑定态工作区 chip 规则被删", from: wsRule, to: "", want: "没有 .frow:has(#model-tag:disabled) #ws-chip 的 flex: 0 1 auto"},
		{name: "未绑定态工作区 chip 写死 flex:none", from: wsRule, to: "    .frow:has(#model-tag:disabled) #ws-chip { flex: none; }\n", want: "320px 下该行溢出"},
		{name: "未绑定态工作区 chip 改成抢宽", from: wsRule, to: "    .frow:has(#model-tag:disabled) #ws-chip { flex: 1 1 auto; }\n", want: "不是 flex: 0 1 auto"},
		{name: "未绑定态工作区 chip 又缩回让位方", from: wsRule, to: "    .frow:has(#model-tag:disabled) #ws-chip { min-width: 0; }\n", want: "不是 flex: 0 1 auto"},
		{name: "载体不再看 boundProject", from: "modelTag.disabled = !id && !boundProject;", to: "modelTag.disabled = !id;", want: "renderModelChip 不再把 disabled 绑在"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			corrupt := strings.Replace(page, tc.from, tc.to, 1)
			if corrupt == page {
				t.Fatalf("锚点漂了：%q 在页面上不存在——换仍存在的锚点", tc.from)
			}
			probs := composerUnboundProblems([]byte(corrupt))
			if len(probs) == 0 {
				t.Fatalf("破坏后未检出——断言对这种形状是空的")
			}
			if !strings.Contains(strings.Join(probs, "\n"), tc.want) {
				t.Errorf("失败信息应点名 %q，得：%s", tc.want, strings.Join(probs, "\n"))
			}
		})
	}

	// 规则整条搬进桌面基线：串还在，位置错了照样红。
	t.Run("隐藏规则搬到桌面", func(t *testing.T) {
		moved := strings.Replace(page, hideRule, "", 1)
		moved = strings.Replace(moved, "</style>", "  #model-tag:disabled { display: none; }\n</style>", 1)
		if moved == page {
			t.Fatalf("锚点漂了")
		}
		probs := composerUnboundProblems([]byte(moved))
		joined := strings.Join(probs, "\n")
		for _, want := range []string{"只许在 @media (max-width: 480px) 块", "没有 #model-tag:disabled { display: none }"} {
			if !strings.Contains(joined, want) {
				t.Errorf("搬到桌面应报 %q，得：%s", want, joined)
			}
		}
	})
	t.Run("工作区刚性规则搬到桌面", func(t *testing.T) {
		moved := strings.Replace(page, wsRule, "", 1)
		moved = strings.Replace(moved, "</style>", "  .frow:has(#model-tag:disabled) #ws-chip { flex: 0 1 auto; }\n</style>", 1)
		if moved == page {
			t.Fatalf("锚点漂了")
		}
		probs := composerUnboundProblems([]byte(moved))
		joined := strings.Join(probs, "\n")
		for _, want := range []string{"只许在 @media (max-width: 480px) 块", "没有 .frow:has(#model-tag:disabled) #ws-chip 的 flex: 0 1 auto"} {
			if !strings.Contains(joined, want) {
				t.Errorf("搬到桌面应报 %q，得：%s", want, joined)
			}
		}
	})
}
