### 审计行四段全 flex:none —— 窄屏溢出时被挤死的是「最重要」的那段
- **Saw**: 390px 下 hooks 审计行的耗时 · 退出码 · 裁决截成「…」（`#hk-log` scrollWidth 354 vs clientWidth 334）；桌面完整。
- **Why**: `.hk-ts` / `.hk-hook` / `.hk-ev` 都是 `flex: none`，吃掉 ~270px，结论段 `.hk-rest` 只剩 0–62px；`nowrap` 的 flex 里重要性只能靠 `min-width:0` / 换行位置表达。
- **Fix**: `@media (max-width: 480px)` 内 `.hk-row { flex-wrap: wrap }` + `.hk-ev { flex: 0 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis }`，结论独占第二行；桌面不动，`TestWeb_PageHooksAuditRowMobile` 把断言钉在断点块内（c_lf2qrc）。
- **Lesson**: 「结论不可见」用 `scrollWidth > clientWidth` 量；窄屏修法只加在断点块里才不动桌面。
- **Refs**: `internal/controlplane/webfrontend.html`、`internal/controlplane/webfrontend_test.go`
