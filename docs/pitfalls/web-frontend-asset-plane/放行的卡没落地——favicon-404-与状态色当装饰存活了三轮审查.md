### 放行的卡没落地 —— favicon 404 与状态色当装饰存活了三轮审查
- **Saw**: `/favicon.ico` 每轮加载都 404（三轮 console.txt 都有）；hooks 审计行 hook 名一律 `--seek-ok` 绿、事件名一律 `--seek-warn` 琥珀。两张卡（c_ugz7n7 / c_25qyta）拍板「放行」后即被收口，事件只有建卡 + 放行两条，页面一字未动。
- **Why**: 「拍板」被当成了「完成」——放行只表示同意改法，收活闸和审查脚本都不核对拍板结论与产物，于是页面照旧，下一轮审查重新发现同一问题并开新卡。两处本身都是低成本漏项：`<head>` 没有 `rel="icon"`，浏览器就无条件 GET `/favicon.ico`；审计行拿状态 token 当装饰色（见「状态色当装饰」条）。
- **Fix**: `internal/controlplane/webfrontend.html`：`<title>` 旁加 `<link rel="icon" href="data:image/svg+xml,…">`（内联 data-URI，不加路由）；`.hk-hook` 走 `--seek-fg`、`.hk-ev` 走 `--seek-fg-soft`，状态色只剩 `.hk-row.denied .hk-rest` 的 `--seek-err`。两条新测试 `TestWeb_PageFaviconInline` / `TestWeb_PageHooksAuditColorRoles` 把「有 icon」「装饰列不带状态色」钉死，同步 `webPageSHA256`（c_6dmrkv）。
- **Lesson**: 「放行」是决策，不是交付——收口前必须能指出产物里哪一行是这条结论的落地；视觉/资源类结论尤其要靠能红的断言才留得住，否则下一轮审查只是把它重新发现一遍。
- **Refs**: `internal/controlplane/webfrontend.html`（`<head>` 与 `.hk-row` 规则）、`internal/controlplane/webfrontend_static_test.go`、`internal/controlplane/webfrontend_test.go`、`skills/butler-page-review/references/color.md`（四层调色板 / 状态色被当装饰用）
