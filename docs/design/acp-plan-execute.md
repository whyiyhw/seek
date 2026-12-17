# ACP 车道接上 plan 执行子态（propose 批准 → plan-execute）

> 状态：✅ 已实现（2026-12-13 用户拍板 D1–D3 全按推荐；设计 c_hzq6q4，实现 c_ai7m6p）。
> 放在 `docs/design/` 而不是 `docs/prd/`：`docs/prd` 预算只剩约 2.7KB 余量。

## 1. 现状：批准了也执行不了（缺陷，不只是缺功能）

ACP 车道已经有 plan 的大部分零件：

| 零件 | 位置 | 状态 |
|---|---|---|
| `plan` 模式（只读分析） | `SetMode` / `acpSessionModes`（`cmd/seek/main.go:4076/4115`） | 已有 |
| propose 工具挂载 | `mountsAskTools` 对 ACP 恒为 true（`asktools_lane.go:45`） | 已有 |
| propose 审批表单 | `acp_askuser.go`：elicitation 表单，或 request_permission 兜底 | 已有，e2e 只测了 adjust |
| 计划清单推送 | `acp_plan.go`：`PlanStepUpdated` → `plan` update；load 时回放 | 已有 |
| **批准后切到 plan-execute** | 只在 TUI：`internal/tui/update_agent.go:743` 收 `PlanProposalApproved` → `SetPlanSubstate("execute")` | **ACP 没有** |

ACP 的事件循环（`main.go:4461` 起）和 `acpUpdate` 都不处理 `PlanProposalApproved` / `PlanProposalCancelled`，所以：

1. 用户在 plan 模式下批准计划，propose 的工具结果告诉模型「你已进入 plan-execute，可以逐步执行」（`propose.go:445/447`）。
2. 但 `Policy.workflow` 仍是 `WorkflowPlanAnalyze`，write/edit/bash 全部被拒，拒绝文案叫模型去 propose。
3. 模型重新 propose，命中重复检测，返回 `[plan: duplicate]`，又被叫去执行，再被拒……一直绕圈，直到用户手动切回 default。
4. 选「取消」时，TUI 会退出 plan 模式（`SetPlan(false)`），ACP 仍停在 plan，客户端的模式也不变。

证据来自读代码；实现卡的第一步是写一个先失败的 e2e 测试把它复现出来（§6 第 1 条）。

## 2. 目标与不做

**做**：在 ACP 里批准 propose 后，进入和 TUI 一样的 plan-execute 子态，客户端看到的模式同步更新；取消时退出 plan；`session/cancel` 中断执行中的步骤时收回逐步预批准。

**不做**：
- 不新增 ACP 方法，不改 propose / plan 两个工具的 schema 和结果文本（前缀缓存，以及 `[plan: approved]` 这个解析契约）。
- 不改 TUI 的行为。
- 不在 session/load 时从 transcript 恢复 plan-execute。TUI 的 `-resume` 也不恢复，这里保持一致。
- 不做多选或自由文本形式的审批（`acp_askuser.go` 已说明 request_permission 承载不了）。

## 3. 方案

```
plan 模式（wire: plan，PlanAnalyze）
  └─ 模型调用 propose → 审批表单（elicitation）或 request_permission
       ├─ approve / approve_batch → bridge.Approved
       │     ├─ 【同步】ACP 钩子：policy.SetWorkflow(PlanExecute) + ag.SetModeLabel("plan-execute")
       │     ├─ plan.Seed → PlanStepUpdated → 推送 `plan` update（已有）
       │     └─ 发出 PlanProposalApproved → 事件循环推送 current_mode_update（wire 模式按 D1 取值）
       ├─ adjust → 钩子同步置 PlanAnalyze；wire 已是 plan（plan 内进入）
       │            时不推送，从 default 进来时 wire 变为 plan，推送
       │            （acpModeAfterPlanEvent 对 AdjustRequested 同样生效）
       └─ cancel → bridge.Cancelled
             ├─ 【同步】ACP 钩子：SetWorkflow(None) + SetModeLabel("")
             └─ 发出 PlanProposalCancelled → 推送 current_mode_update(default)
执行中：plan(start/complete) 控制 preApproved（已有，planbridge.go:321）
session/cancel → policy.SetPreApproved(false)（对应 TUI 的 Esc，RevokePlanPreApproval）
回合结束 → deactivate 把 policy.Workflow() 写回 st.workflow（已有，多会话自然隔离）
```

协议依据（agentclientprotocol.com/protocol/session-modes，2026-12-13 读过）：
- 规范允许 agent 自己切换模式，再用 `current_mode_update` 通知客户端（"The Agent can also change its own mode and let the Client know…"）。
- 规范的「Exiting plan modes」一节给的例子就是本方案的形状：用户批准退出 plan，工具执行后切换模式并发出通知。
- `availableModes` 没有「不可选」的标记（影响 D1）。
- 规范预告专用的 mode 方法将来会被 Session Config Options 取代。本方案只用现有的 mode 通道，以后迁移时一起改。

改动面（估算约 80–120 行代码，测试另算）：

- `planbridge.go`：新增可选的 `onSubstate func(string)` 钩子，在 `Approved` / `Cancelled` 里、发事件之前同步调用。TUI 不设置这个钩子，行为不变。
- `main.go` 的 ACP 装配：给钩子设置「改 workflow + 改提醒词」的实现。事件循环新增两个 case，只负责推送 wire 上的 `current_mode_update`。
- `acpSessionModes`：只有 `PlanAnalyze` 映射为 `plan`，`PlanExecute` 映射为 D1 选定的值。
- 取消路径：Prompt 因 ctx 取消而结束时调用 `SetPreApproved(false)`。

## 4. 待拍板

**D1：批准后，客户端显示什么模式？**
- **A（推荐）：只保留 default / plan 两个模式，批准后推送 `default`。** seek 内部仍是 PlanExecute：提醒词是 plan-execute，逐步预批准照常生效。理由：PlanExecute 在没有预批准的步骤上和 None 的判定完全一样（由 pref 决定）。下拉框里不会出现一个用户点了也没用的选项。执行进度由已有的 `plan` 清单展示。代价：客户端看不出「正在按计划执行」这个状态，只能从清单推断。
- B：加第三个模式 `plan-execute`（名称「执行计划」），状态最直观。代价：协议的 availableModes 没有「不可选」的标记，用户在下拉框里直接选它时只能报错（没有已批准的计划就无从执行）。在 Zed 里这会弹一个错误提示。

**D2：在哪里切 workflow？**
- **A（推荐）：在 bridge 里用同步钩子切**（如 §3）。事件通道有 32 的缓冲（`agent.go:742`），事件循环可能滞后。同步切换保证批准后的第一个写调用一定是在 PlanExecute 下做判定。
- B：照搬 TUI，在事件循环里切。实际上一次 LLM 往返足以覆盖滞后，但不是确定的。TUI 里有同样的潜在竞态，不在本卡范围。

**D3：在 default 模式（没进 plan）下，模型直接调用 propose 并被批准，要不要也进 PlanExecute？**
- **A（推荐）：要，和 TUI 一致。** wire 上已经是 default，不推送模式更新，只切换内部状态，用来启用 approve_batch 的逐步预批准。
- B：不切，批准只用来种下计划清单。这样 approve_batch 在 ACP 的 default 模式下就失效了。

## 5. 风险

- **自动批准的客户端**（例如 Paseo 的 bypass 模式）：走 request_permission 兜底时会自动选第一个 allow 选项，也就是 `approve`（逐次确认），不是 `approve_batch`。客户端本来就选择了全部自动接受，结果符合预期，不会额外放开预批准。
- **非回答等同取消**：`acp_askuser.go` 把超时、关表单、断连、畸形回答都当作 Cancelled，propose 再把 Cancelled 当作「取消并退出 plan」。所以这几种情况都会回到 default 模式，并通知客户端。这和 TUI 的 Esc 语义一致，模型收到的是 `[plan: cancelled] … Do not execute`。修复前 ACP 停在 plan，同时又告诉模型「已退出 /plan」，是另一个方向的不一致。
- adjust 一律回到 analyze（与 TUI 一致）。所以在 default 模式下 propose 然后选 adjust，会进入 plan 模式，并推送 `plan`。
- SetWorkflow 会清空 always-allow 和 always-deny。这和 TUI 一致，也是 permission 包既有的不变式（AGENTS.md「Permission model」）。需要在 guide-zed 里写明：批准计划会重置本会话「总是允许/总是拒绝」的选择。

## 6. 测试（按 AGENTS.md 的失败模式清单）

1. **先写的失败测试**（真实二进制 e2e，复用 `acp_askuser_e2e_test.go` 的脚本化后端）：set_mode plan → 模型调用 propose → 客户端回答 approve → 模型调用 write → 文件写到磁盘上，并且收到 `current_mode_update`。修复前应当失败（写入被拒）。
2. approve_batch + plan(start)：写调用不弹 request_permission。plan(complete) 之后再写，恢复逐次询问。（门本身已由 `internal/permission/preapproved_test.go` 覆盖；ACP 这边只需保证批准后确实进了 PlanExecute，由第 1、5 条覆盖。）
3. cancel：workflow 回到 None，推送模式 default，提醒词清空。adjust：保持 plan，不推送模式更新。
4. **中断**：步骤执行到一半时 session/cancel → 下一轮的写调用回到逐次询问（预批准已收回）。
5. **并发 / 多会话**（`-race`）：会话 A 批准计划，不影响会话 B 的 workflow。切回 A 后仍是 PlanExecute。
6. **兜底通道**：没有 elicitation 能力的客户端，经 request_permission 批准，结果同第 1 条。
7. **畸形输入**：表单返回未知选项 id 或空回答等非回答，按取消处理并退出 plan（workflow → None，wire 推 default）——与 §5 的超时/断连/畸形语义同一条路径（e2e `MalformedAnswerIsCancel`）。
8. load：`acpSessionModes(PlanExecute)` 返回 D1 选定的模式（单元测试）。
9. **取消时「进行中的工具调用」与「进行中的步骤」各有一帧**（c_ypfwjz，实机取证 c_n4p44k run13 的 §F4）：
   - 收尾的 `tool_call_update` **不得报 `completed`**。ACP v1 的 `ToolCallStatus` 没有 `cancelled` 成员，所以 status 取 `failed`（诚实的字面是「没跑完」），并在模型可见的 `rawOutput.output` 里带 `, CANCELLED — the user cancelled the turn; this command did not finish`（`bash.CancelledAnnotation`，常量、可解析，同 `[plan: approved]` 的先例）。**两半都要**：只有 failed 等于说「它坏了」，只有文本等于给一个没跑完的命令发成功卡。超时（`TIMED OUT`）走另一条路，绝不写成 cancelled——截止时间是命令的判决，取消是人的动作。
   - 取消之后必须再发一个 `plan` 帧，把 `in_progress` 那步标回 `pending`（`planTool.AbandonInProgress()` 直接由 Prompt 收尾处发帧：那时 agent 的事件通道已经关掉，`EmitEvent` 不再可用）。否则客户端的任务行一直转圈，直到下一回合的 `plan(start)` 顺手 reset——那是 bug 的巧合掩盖，不是契约。
   - e2e：`TestACPPlanExecE2E_CancelMarksToolCallAndReleasesPlanStep`（真二进制 + 脚本化后端，approve_batch → plan(start,1) → bash `sleep 60` → 执行中 `session/cancel`），单元侧 `TestBash_CancelledResult` / `TestACPUpdate_Mapping`（cancelled 与 TIMED OUT 两个方向）/ `TestAbandonInProgress_*`。

## 7. 要同步的文档

`docs/guide-zed.md`（§5.3 表格的「后续若接 propose…」一行和第 219 行的语义映射）、`docs/guide-architecture.md:95`、`acpSessionModes` 和 `internal/acp/mode.go` 的注释、`pkg/agent/agent.go:397` 里「TUI flips the label」的注释。

## 8. 顺带发现（不在本卡范围，请决定要不要开卡）

`LoadSession` 新建会话条目时（`main.go:3764`），workflow、grants 和 denials 取的是进程当前 policy 的值。也就是说，加载会话 B 时会继承当时已装载的会话 A 的 plan 模式，以及 A 的「总是允许/总是拒绝」。在单会话时代这是「load 不改语义」的有意选择。多会话之后，这等于把一个会话的授权漏给了另一个会话。修法可以是：load 一律从 None 和空列表开始，再推送正确的 `modes`。（已由 c_zovzdr 修复，857d147a：load 一律从 None + 空列表起步；本进程已持有的会话保留它自己的轴。）

## 9. 评审复核记录（2026-12-13，c_c3g5np）

网页 Gemini（Neon）对本稿做了红队评审（4 P0 / 3 P1 / 2 P2）。逐条对照实现核实后，三条被证伪；两条属实但属文档而非代码问题，已在本次修正。Open 问题一个：非回答的 fail-open（退 default，现状，c_ai7m6p 有意选择、与 TUI Esc 一致）vs fail-closed（停 PlanAnalyze）是真正的设计讨论，改与否待拍板。

**复核后排除**（评审主张 → 代码事实）：

| 评审主张 | 代码事实 |
|---|---|
| P0#1 default→propose→adjust 没接钩子、不推送、无测试 | `AdjustRequested` 同样同步调 `substate("analyze")`（planbridge.go:247）；事件循环与 Approved/Cancelled 同 case 处理（main.go:4209），`acpModeAfterPlanEvent` 对 adjust 同样计算并推送；e2e `AdjustFromDefaultAnnouncesPlan` 钉死 |
| P0#2 残留：preApproved 跨会话泄漏 | activate 的 `SetWorkflow` 清 exec state（main.go:4715「grants, denials + exec state」）；load 继承问题已由 c_zovzdr 修复（857d147a） |
| P1#7 自动批准客户端可能误选 `approve_batch`（若映射为 allow_always） | 审批选项全部 `OptionAllowOnce`（acp_askuser.go:335），不存在 allow_always 优先匹配 |
| 「有进无出」：PlanExecute 无法退出 | `set_mode default` 无条件置 `WorkflowNone`（main.go ModeDefault case），SetWorkflow 连带清 preApproved；e2e `SetModeDefaultRevokesStepPreApproval` 钉死 |

**记录在案的评审观点（未采纳为缺陷）**：P1#5 cancel 时已入队模式更新可能被排空吞掉——e2e `CancelWhilePendingAnnouncesDefault` 以实证检验；P1#6 SetWorkflow 对同值调用仍清 grants（幂等保护建议——与 TUI 现状一致，保留）；P2#8 onSubstate 字符串钩子/双轨时序的迁移成本——将来迁 Session Config Options 时一并处理。
