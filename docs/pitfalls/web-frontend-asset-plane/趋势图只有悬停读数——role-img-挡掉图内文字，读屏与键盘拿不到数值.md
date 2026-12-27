### 趋势图只有悬停读数——role=img 挡掉图内文字，读屏与键盘拿不到数值
- **Saw**: 趋势卡逐点数值只在 #trend-tip，tip 只挂在不可聚焦 rect 的 pointermove 上；测试与无头套件全绿（都不读可访问树），页面审查才抓到（c_3yepjb）。
- **Why**: role=img 令后代对读屏不存在（可聚焦后代豁免各家不一）；hover-only 交互没有键盘入口。
- **Fix**: 图形下沉 `<g role=img>`（名字 + `<desc>` 摘要经 `aria-describedby`），游标留其外：rect `tabindex=0`、`role=slider`；不写 `<title>`。
- **Lesson**: 图表三件套：名字、长描述、键盘入口。
- **Refs**: `internal/controlplane/webfrontend.html`（`renderTrend`）、`internal/controlplane/webfrontend_trenda11y_test.go`（头注：机制与取舍）、`scripts/web-trend-headless.mjs`
