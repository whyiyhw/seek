### placeholder 不计入 textarea 自增高——长文案在窄屏折成第二行，被 rows=1 的 24px 内容高整行裁掉
- **Saw**: 390px 已绑定态 #input 的占位「直接发消息；/ 看指令，@ 引用历史会话」折成两行，第二行只露上半截（11-26 版）或整行不见。
- **Why**: ≤640px 的 `#input { font-size: 16px }`（防 iOS 聚焦缩放）把 283px 文案塞进 260px 内容宽；`grow()` 按 `scrollHeight` 长高，而 **textarea 的 scrollHeight 不含 placeholder**，rows=1 时 contentH 恰 24px = 一行 → 第二行被裁。桌面 740px 内容宽一行放得下，所以只有手机宽中招。
- **Fix**: ≤640px 换 `PLACE_NARROW = '发消息，/ 看指令'`（实测 120.75px），宽屏保留长文案；切换点只在 `applyWsChip()`，转屏靠 `matchMedia('(max-width: 640px)').addEventListener('change')`；`TestWeb_PageComposerMobilePlaceholder` 钉文案，`webPageSHA256` 同 commit 更新。
- **Lesson**: 输入框放长提示先量 textW vs contentW——placeholder 不参与自增高，只借用首行空间；窄屏要么换短文案，要么把提示提到框外。
- **Refs**: `internal/controlplane/webfrontend.html`（`#input`、`@media (max-width: 640px)`）、`internal/controlplane/webfrontend_test.go`、`out/probe-xhwykc/probe.mjs`
