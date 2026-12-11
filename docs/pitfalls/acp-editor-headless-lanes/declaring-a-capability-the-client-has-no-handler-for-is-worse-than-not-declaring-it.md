### 客户端「声明」一个自己没实现的能力，比不声明更糟——-32601 会被读成「用户跳过了」
- **Saw**: ① Paseo 的 `ask_user` 恒返 `ErrDisabled`：`app.asar` 里 `BASE_ACP_CLIENT_CAPABILITIES` 写死 `{fs:{…:false},terminal:true}`，客户端类 9 个 method 都在、独缺 createElicitation；10170 次握手日志里 `elicitation/create` 0 帧。② bash 外委到客户端终端（c_jvz5cu）后每轮 `terminal/create` 都吃 `-32601`——申报 `terminal:true` 却没实现 handler。
- **Why**: 能力闸只读客户端自述，provider schema 是 `.passthrough()`，申报原样上线但服务端无 handler；`-32601` 与真正的 `decline`/`cancel` 都合流成「没答」，`acp_askuser.go` 判成 `Cancelled`，比 `ErrDisabled`（明确指示改写进正文）更差；每条命令重试 create 就多一次必败 round-trip。
- **Fix**: guide-zed §5.7 删掉「配置里加 `clientCapabilities.elicitation.form` 试试」，改写实测结论（错在文档教人撒谎，代码不动）；create 任何失败 → 会话级 `broken`，此后本地执行 + stderr 一行，成功后不再回退本地（会重复副作用）。`cmd/seek/acp_terminal_test.go` 断言 -32601 只 create 一次。
- **Lesson**: 补能力申报前先证明对方有那个 method 的 handler——packaged 客户端（`app.asar`）直接读产物验证；申报只当「可能」，一次失败就熔断，`-32601` 必须在入口挡而非当「用户跳过」。
- **并入**（c_ftnfpp 合二为一，旧标题仍可 grep）: 「terminal/create 失败必须熔断，release 早于 update 卡片必空」。

### terminal/release 早于最后一条 tool_call_update，卡片必空
- **Saw**: `terminal/release` 排在收尾 `tool_call_update` 之前，Paseo 卡片一片空白（completed、rawOutput 都在，终端块无内容）。
- **Why**: 客户端按 `terminalId` 查它自己的活表（`extractTerminalContent`），release 删掉表项后块查不到 entry，output/exitCode 全空。
- **Fix**: release 排在最后一条 `tool_call_update` 之后（`releaseAfterUpdate`，Prompt 循环按 ToolExecEnd 触发）；`acp_terminal_e2e_test.go` 断言顺序。
- **Lesson**: 「内容块引用客户端自有资源」的协议形状，清理必须晚于最后一个引用它的帧。
- **Refs**: `internal/acp/elicitation.go`、`internal/acp/terminal.go`、`cmd/seek/acp_terminal.go`、Paseo `getTerminalEntry`、`docs/guide-zed.md` §5.7 / §5.9、卡 c_7bqiq5 / c_jvz5cu
