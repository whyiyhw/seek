### 审计行四段全 flex:none —— 窄屏溢出时被挤死的是「最重要」的那段

- **Saw**: 390px 下 hooks 审计行的耗时 · 退出码 · 裁决截成「…」，第 3 行「project-notes pre_prompt_inject」被切掉（`#hk-log` scrollWidth 354 vs clientWidth 334，溢 20px）；桌面 1440 完整。
- **Why**: `.hk-ts` / `.hk-hook` / `.hk-ev` 都是 `flex: none`，302px 可用宽吃掉 ~270px；`.hk-rest`（结论：duration · exit · denied）只剩 0–62px，`sw=195 / cw=55` 的 ellipsis 读不出；`.hk-ev` 的 `overflow` 可见会顶出容器——`nowrap` 的 flex 里重要性靠 `min-width:0` / 换行位置表达。
- **Fix**: `@media (max-width: 480px)` 内 `.hk-row { flex-wrap: wrap }` + `.hk-row .hk-ev { flex: 0 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis }`——结论独占第二行；桌面不动（`webfrontend_test.go` 的 `TestWeb_PageHooksAuditRowMobile` 把断言钉在断点块**内**）。`out/probe-lf2qrc`：前 `#hk-log` 溢 20px、`hk-rest` cw 0–62，后 `cw≈sw`、溢 0。
- **Lesson**: 审查 dump（`dom-chat-rich.html`）只给`根因形状`，改法落在 `.hk-row` 基线 CSS 段、只在 `≤480px` 块里加才不动桌面；「结论不可见」用 `scrollWidth > clientWidth` 量。
- **Refs**: `internal/controlplane/webfrontend.html`（`.hk-row`、`≤480px`）；`internal/controlplane/webfrontend_test.go` `TestWeb_PageHooksAuditRowMobile`；卡 c_lf2qrc。
