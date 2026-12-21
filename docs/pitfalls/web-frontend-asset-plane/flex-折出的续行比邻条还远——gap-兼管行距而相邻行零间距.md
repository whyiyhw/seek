### flex 折出的续行比邻条还远——gap 兼管行距而相邻行零间距
- **Saw**: 390px 审计行折两行后，同条两行相距 29px、邻条只隔 19px，续行读成下一条的开头。
- **Why**: `.hk-row` 的 `gap` 兼管列距与行距，折出的第二行吃到 10px，而相邻行零间距。
- **Fix**: 断点块内 `row-gap: 0` + 条间 `margin-top: 8px`；续行缩进 2ch（写法与取值理由见页面注释）。桌面不动（c_6iuinc）。
- **Lesson**: 给 flex 加折行，`gap` 就是行距——只验「尾巴可读」不够，还要量归属：同条两行 < 邻条两行。
- **Refs**: `internal/controlplane/webfrontend.html`（≤480px 块 `.hk-row` 注释）、`internal/controlplane/webfrontend_test.go` `TestWeb_PageHooksAuditRowGrouping`、同面板前一条「审计行四段全 flex:none」
