### placeholder 不计入 textarea 自增高——长文案在窄屏折成第二行，被 rows=1 的 24px 内容高整行裁掉
- **Saw**: 390px 已绑定态占位「直接发消息；/ 看指令，@ 引用历史会话」折两行，第二行露半截（11-26 版）或不见。
- **Why**: ≤640px `#input { font-size: 16px }`（防 iOS 聚焦缩放）把 283px 文案塞进 260px 内容宽；`grow()` 按 `scrollHeight` 长高，但 **textarea 的 scrollHeight 不含 placeholder**，rows=1 时 contentH 恰 24px。桌面 740px 内容宽放得下。
- **Fix**: ≤640px 换 `PLACE_NARROW = '发消息，/ 看指令'`（实测 120.75px）；只在 `applyWsChip()` 切换，转屏靠 `matchMedia('(max-width: 640px)').addEventListener('change')`；`TestWeb_PageComposerMobilePlaceholder` 钉文案，`webPageSHA256` 同 commit 更新。
- **Lesson**: 放长提示先量 textW vs contentW；placeholder 只借首行空间，窄屏换短文案或移出框。
- **Refs**: `internal/controlplane/webfrontend.html`（`@media (max-width: 640px)`）、`internal/controlplane/webfrontend_test.go`、`out/probe-xhwykc/probe.mjs`
