### 占位符没写 ::placeholder 规则就走浏览器默认灰——统计口径看不见，四镜头实测已破 4.5:1

- **Saw**: page-review 2026-12-12 的 19/24/25 与亮色 05：composer「直接发消息；/ 看指令…」、设置输入框、审计过滤框的占位符一律 `#757575`。暗色 composer 底 3.74:1、设置/审计输入底 3.96:1、亮色 composer 底 4.41:1，都低于 4.5:1（阈值含等号、不许四舍五入），而 manifest 的 `visual.low_contrast_pairs` 一直报 0。
- **Why**: 页面 `<style>` 里 `::placeholder` 规则 0 条 → 取 UA 默认灰；`low_contrast_pairs` 只算 7×4 个 `--seek-*` token 配对，UA 默认色根本不在样本里，所以计数永远是 0（统计口径的盲区不是「没问题」）。占位符承载的是说明（「/ 看指令」「留空 = 按已配 key 自动选」），按正文文本判。
- **Fix**: `<style>` 加 `::placeholder { color: var(--seek-fg-dim); opacity: 1; }`（暗 #979da6 / 亮 #666b71，对 inset/panel/soft 底 5.75–6.68 / 4.62–5.14:1）；`opacity: 1` 压掉 Firefox 对只给 color 的占位符再淡一档。守卫 `webfrontend_placeholder_test.go`（载体 + 两主题实算，好样本绿 + 构造破坏检出）。
- **Lesson**: token 配对统计只能证明「token 之间没打架」，UA 默认样式（placeholder / selection / 原生控件）是另一条通道，得靠实算那条底面才抓得住；改页面后必须同步 `webPageSHA256`。
- **Refs**: `internal/controlplane/webfrontend.html`、`webfrontend_placeholder_test.go`、`webfrontend_static_test.go`（hash pin），卡 c_f6jjze。
