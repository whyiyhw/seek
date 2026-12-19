### 权限弹窗「像选择题」靠的是两个同种 allow 行——折成一个，auto-accept 就会替人答题
- **Saw**: 给无 `elicitation/create` 的客户端（Paseo 0.17.4，0.21.5 仍如此——它走内置 `GenericACPAgentClient` 线）把多选拆成每项一对 Include/Skip：`paseo run` 把每对当 `[allow_once, reject_once]` 审批，`auto_accept` 选 allow，模型收到「全选了」而人没见弹窗。
- **Why**: `session/request_permission` 是 yes/no 门；客户端的 `isACPChooserRequest` 仅在 ≥2 个同种 allow kind 时为 true，`requestAcceptsAutoAccept` 挂其反面——单选安全只因 2–4 个选项给出 ≥2 个 allow 行。
- **Fix**: `cmd/seek/acp_askuser.go` 的兜底只承载单选（全 `allow_once` + 末尾 `seek:skip` 作 `reject_once`）；`multi_select:true` 不发帧，回 `cancelled:true` + stderr 一行（`TestACPAskUser_FallbackMultiSelectCancelled`）。
- **Lesson**: 借语义被钉死的协议方法，先找对方怎么识别你的用法；宁可 cancelled，不可伪造「答案来自人」。
- **Refs**: `internal/acp/permission.go`、`docs/guide-zed.md` §5.7、卡 c_7bqiq5
