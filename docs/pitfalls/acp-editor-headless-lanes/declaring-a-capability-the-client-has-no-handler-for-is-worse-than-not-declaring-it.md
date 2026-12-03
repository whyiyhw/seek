### 客户端「声明」一个自己没实现的能力，比不声明更糟——-32601 会被读成「用户跳过了」
- **Saw**: Paseo 的 `ask_user` 恒返 `ErrDisabled`。`app.asar` 里 `BASE_ACP_CLIENT_CAPABILITIES` 写死 `{fs:{readTextFile:false,writeTextFile:false},terminal:true}`，客户端类 9 个 method 都在，独缺 createElicitation（该类 ±20KB 区域 `elicitation` 0 命中）；`/tmp/seek-acp.log` 345MB / 10170 次握手，`elicitation/create` 0 帧。
- **Why**: 能力闸只读客户端自述，provider schema 是 `.passthrough()`：`providerOptions.clientCapabilities ?? this.clientCapabilities` 能原样上线，但服务端无 handler → `-32601` → `acp_askuser.go` 判成 `Cancelled`，比 `ErrDisabled`（明确指示改写进正文）更差。
- **Fix**: `docs/guide-zed.md` §5.7 删掉「配置里加 `clientCapabilities.elicitation.form` 试试」，改写实测结论。代码不动：错在文档教人撒谎。
- **Lesson**: 补能力申报前先证明对方有那个 method 的 handler；packaged 客户端（`app.asar`）直接读产物验证。`-32601` 与真正的 `decline`/`cancel` 都合流成「没答」，所以「客户端没实现」必须在入口挡。
- **Refs**: `internal/acp/elicitation.go`、`cmd/seek/acp_askuser.go`、`docs/guide-zed.md` §5.7、卡 c_7bqiq5
