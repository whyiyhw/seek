### 客户端「声明」一个自己没实现的能力，比不声明更糟——-32601 会被读成「用户跳过了」
- **Saw**: ① Paseo `ask_user` 恒返 `ErrDisabled`：`app.asar` 的 `BASE_ACP_CLIENT_CAPABILITIES` 写死 `{fs:{…:false},terminal:true}`，9 个 method 独缺 createElicitation；10170 次握手 `elicitation/create` 0 帧。② bash 外委终端（c_jvz5cu）后每轮 `terminal/create` 吃 `-32601`。
- **Why**: 能力闸只信自述，schema `.passthrough()` 原样上线；`-32601` 与 `decline`/`cancel` 合流，`acp_askuser.go` 判 `Cancelled`，不如 `ErrDisabled`（指示改写进正文）；每条命令多一次必败 round-trip。
- **Fix**: guide-zed §5.7 删「加 `clientCapabilities.elicitation.form` 试试」改写实测；create 失败 → 会话级 `broken`，本地执行 + stderr 一行，不回切（重复副作用）；`cmd/seek/acp_terminal_test.go` 断言只 create 一次。
- **Lesson**: 申报前先证明对方有 handler（读 `app.asar`）；申报只当「可能」，一败即熔断。
- **并入**（c_ftnfpp）: 「terminal/create 失败必须熔断，release 早于 update 卡片必空」。

### terminal/release 早于最后一条 tool_call_update，卡片必空
- **Saw**: `terminal/release` 先于收尾 `tool_call_update`，Paseo 终端块空白（completed、rawOutput 都在）。
- **Why**: 客户端按 `terminalId` 查自有活表（`extractTerminalContent`），表项已删，output/exitCode 全空。
- **Fix**: `releaseAfterUpdate`（ToolExecEnd 触发）；`acp_terminal_e2e_test.go` 断言顺序。
- **Lesson**: 引用客户端资源的块，清理晚于最后引用帧。
- **Refs**: `internal/acp/elicitation.go`、`internal/acp/terminal.go`、`cmd/seek/acp_terminal.go`、Paseo `getTerminalEntry`、`docs/guide-zed.md` §5.7 / §5.9、c_7bqiq5
