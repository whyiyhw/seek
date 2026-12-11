### terminal/create 失败必须熔断，release 早于 update 卡片必空
- **Saw**: bash 外委到 ACP 客户端终端（c_jvz5cu）：①客户端申报 `terminal:true` 却没实现 handler，每轮 `terminal/create` 吃 `-32601`；②`terminal/release` 早于收尾 `tool_call_update`，Paseo 卡片空白（completed、rawOutput 都在，终端块无内容）。
- **Why**: ①能力申报是承诺不是证据——Paseo `BASE_ACP_CLIENT_CAPABILITIES` 写死 `terminal:true`；每条命令重试 create 就多一次必败 round-trip。②客户端按 `terminalId` 查自己的活表（`extractTerminalContent`），release 删掉表项后块查不到 entry。
- **Fix**: create 任何失败 → 会话级 `broken`，此后本地执行 + stderr 一行；create 成功后不再回退本地（会重复副作用）。release 排在最后一条 `tool_call_update` 之后（`releaseAfterUpdate`）。测试：`cmd/seek/acp_terminal_test.go` + `acp_terminal_e2e_test.go`（release 在 update 后、-32601 只 create 一次）。
- **Lesson**: 客户端申报的能力只当「可能」，一次失败就熔断；内容块引用客户端自有资源时，清理必须晚于最后一个引用它的帧。
- **Refs**: `internal/acp/terminal.go`、`cmd/seek/acp_terminal.go`、`internal/tools/bash/bash.go`（`WithRunner`）、Paseo `acp-agent.js` 的 `getTerminalEntry`、`docs/guide-zed.md` §5.9
