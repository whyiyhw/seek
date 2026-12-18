### Paseo 有两条 ACP 客户端线路，seek 拿到的是没有 elicitation 的那条——同一份 asar 里两个文件互相打脸
- **Saw**: 0.21.5 里 `@getpaseo/server/.../providers/acp-agent.js` 的 `BASE_ACP_CLIENT_CAPABILITIES = {fs:{…:false},terminal:true}` 且 `createElicitation` 0 命中；同包 `@getpaseo/plugin/dist/server/acp-internal/connection.js` 却硬编码 `clientCapabilities:{elicitation:{form:{}}}` 并自带 `AcpFormElicitation`。`/tmp/seek-acp.log` 当日全部 0.21.5 真实握手（15/15）`elicitation/create` 0 帧——seek 走的前者。
- **Why**: `~/.paseo/config.json` 的 `"extends":"acp"` 解析到 `GenericACPAgentClient`（`providers/generic-acp-agent.js`）→ 内置 provider 线；插件 SDK 的 `runAcpProvider()`（`plugin/dist/server/acp.js`）是另一条线路，seek 挂不上去。能力闸在 initialize 就定了，事后没有补救点。
- **Fix**: `docs/guide-zed.md` §5.7「客户端现状」按 0.21.5 重写（旧文写 0.17.4 + 「那个 ACP session 客户端类 ±20KB 无 elicitation」，定位和版本都过时）；同节补多选两条落点（`items.anyOf` = TitledMultiSelectItems；`minItems:1` 让 `pairOtherFields` 判 `mustSelectPrimary`，`_other` 不折叠）。
- **Lesson**: 判断「某客户端支持 X 吗」不能只读一个文件——同一份 asar 里可能并存两条线路，先确认**这个具体 config 解析到哪条**（读 `extends` → provider 类 → 那个类的 `clientCapabilities`），再读能力。
- **Refs**: `docs/guide-zed.md` §5.7、`internal/acp/elicitation.go`、`cmd/seek/acp_askuser.go`、c_7bqiq5
