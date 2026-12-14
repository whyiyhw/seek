### terminal/release 早于最后一条 tool_call_update，卡片必空
- **Saw**: `terminal/release` 先于收尾 `tool_call_update`，Paseo 终端块空白（completed、rawOutput 都在）。
- **Why**: 客户端按 `terminalId` 查自有活表（`extractTerminalContent`），表项已删，output/exitCode 全空。
- **Fix**: `releaseAfterUpdate`（ToolExecEnd 触发）；`acp_terminal_e2e_test.go` 断言顺序。
- **Lesson**: 引用客户端资源的块，清理晚于最后引用帧。
- **Refs**: `internal/acp/terminal.go`（`releaseAfterUpdate`）、`cmd/seek/acp_terminal.go`、`cmd/seek/acp_terminal_e2e_test.go`、Paseo `extractTerminalContent`/`getTerminalEntry`、`docs/guide-zed.md` §5.9
