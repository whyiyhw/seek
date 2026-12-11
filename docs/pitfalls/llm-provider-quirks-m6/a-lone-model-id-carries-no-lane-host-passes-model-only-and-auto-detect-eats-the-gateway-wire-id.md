### 宿主只传模型名时 lane 落到 auto-detect —— 网关 wire id 被送进官方 DeepSeek 车道，上游 400 报支持名单
- **Saw**: Paseo（`opendesign:deepseek-v4.1-flash-eco`）两次报 `deepseek api error: invalid_request_error: The supported API model names are deepseek-flash, deepseek-v4-pro, but you passed deepseek-v4.1-flash-eco`。
- **Why**: `eco` 是 OpenDesign wire id；`buildProvider` 的 auto-detect 见 deepseek key 即选 deepseek，`LaneOf` 解出 `opendesign` 却无校验。
- **Fix**: c_dxrjjl：`acpStartupLaneGate`（pin 后、`buildProvider` 前）在 `LaneOf` 给出第二梯队 lane 而 provider 不符时报 `set SEEK_ACP_PROVIDER=opendesign`；auto-detect 抽成 `resolveProviderName`；增 `Serves(lane, model)`。c_tnzudu：菜单单源 `pricing.OpenCodeGoModels`/`OpenDesignModels`，仅收录时给 `pass provider=`。
- **Lesson**: 孤立模型 id 先过 `LaneOf` × 生效 provider 一致闸；「谁拥有」「能否发」由 `LaneOf`/`Serves` 分答。
- **Refs**: `cmd/seek/acp_lane_gate.go`、`cmd/seek/main.go`、`internal/subagent/routing.go`、`cmd/seek/subagent_glue.go`、`internal/modelcap/lane.go`、`internal/tools/agent/agent.go`、`second-subscription-lane-sharing-a-wire-id-capability-tables-have-no-provenance.md`
