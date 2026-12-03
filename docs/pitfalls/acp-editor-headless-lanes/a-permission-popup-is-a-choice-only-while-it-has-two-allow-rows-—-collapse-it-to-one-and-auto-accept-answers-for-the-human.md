### 权限弹窗「像选择题」靠的是两个同种 allow 行——折成一个，auto-accept 就会替人答题
- **Saw**: 给无 `elicitation/create` handler 的 ACP 客户端（Paseo 0.17.4）把多选拆成每项一对 Include/Skip：无人值守宿主（`paseo run`）把每对当 `[allow_once, reject_once]` 审批对，`auto_accept` 直接选 allow，模型收到「全选了」而人没见弹窗。
- **Why**: `session/request_permission` 是 yes/no 门，客户端只看**选项形状**：`isACPChooserRequest(options)` 仅在**两次或以上**同种 allow kind 时为 true，`requestAcceptsAutoAccept` 挂其反面。单选安全只因 2–4 个选项给出 ≥2 个同种 allow 行。
- **Fix**: `cmd/seek/acp_askuser.go` 的 `askViaPermission` / `buildAskPermissionParams` 只承载单选（全 `allow_once` + 末尾 `seek:skip` 作 `reject_once`）；`multi_select:true` **不发帧**，回 `cancelled:true` + stderr 一行（用例 `TestBuildAskPermissionParams` + `TestACPAskUser_FallbackMultiSelectCancelled`）。
- **Lesson**: 借语义被钉死的协议方法，先找对方**怎么识别你要的用法**。「≥2 个同种 allow」既是 chooser 识别信号，也是 auto-accept 豁免条件——兜底不做多选不是偷懒，是唯一能保证「答案来自人」的形状：宁可 cancelled，不可伪造。
- **Refs**: `cmd/seek/acp_askuser.go`、`internal/acp/permission.go`（`ParsePermissionSelection`）、`docs/guide-zed.md` §5.7、Paseo `app.asar` 的 `isACPChooserRequest` / `requestAcceptsAutoAccept`、卡 c_7bqiq5
