# 回合中途自动压缩并原地续跑（mid-turn auto-compact）

| 项 | 值 |
|---|---|
| 主题 | mid-turn auto-compact：回合内越过（有效）压缩阈值时压缩，并在同一回合自动续跑 |
| 创建 | 2026-12-17 |
| 状态 | done（第一批 ACP 2026-12-18；第二批 TUI、第三批 print/json 2026-12-19 统一，卡 c_tmtksv） |
| 批准记录 | 2026-12-17 用户批准第一批步骤 1–4（「d0 做，实施吧」）；D0 做，D1–D7 按 §8 倾向。Web Gemini 事前咨询未做（桥未运行，用户未选起桥，按未做记录）。2026-12-18 用户确认按现状发布（含 §3 实施偏离与 web-gate pin 抬升），随 v0.17.1 发版 |

## 八关进度

| 关 | 记录摘要 |
|----|----------|
| 1 定档 | 2026-12-17 会话内定档；无 PRD（缺陷驱动的后续项，用户会话内口头确认要做）。动机经第 3 关评审修正，见 §1 |
| 2 方案 | 本文件 |
| 3 方案评审 | 2026-12-17 triage-review：第 1 轮设计工程师 + 红队并行只读，14 条全部合入（6 条两方互证）；第 2 轮修复验证员，11 条全部合入；第 3 轮验证员 4 条（2 坏功能）已合入。已到三轮上限，第 3 轮的合入未再验，实施第 1 步先复核。记录见 §9 |
| 4 实施 | 2026-12-18 第一批步骤 1–4 已实施（worktree `seek-wt-midturn-plan`，未提交）；`go test -race ./...` 108 包全绿。实施中偏离方案（均已回写 §3，待用户确认）：①`CompactStart` 加 `Ready()` 握手（§3.3 第 1 步，验收 13 的 ACP 测试抓到 hook 晚于摘要）；`CompactEnd.Estimate` 改为「触发读数 − 旧历史估算 + 新历史估算」（真实路径抓到纯历史估算偏低 12k）；③ 第 5 关后：ack 无条件等待、续跑消息带附件与 hook 改写文本、无溢出措辞的 413 需历史够大（§9 #30–35） |
| 5 代码评审+简化 | 2026-12-18：独立子代理只读评审 5 条（1 打得穿 / 2 坏功能 / 2 不阻塞）全部修复并补测试，见 §9 #30–34；简化：`InPlace` 与 `InPlaceMidTurn` 共用 `inPlace` 写序列（包文档点名的「顺序别复制」），阈值/估算改用 `min`/`max`。修复后派全新验证员复核：4 条确认、1 条新发现（#35）已修，按刹车规则第 2 轮修复属单点改动、带回归测试，不再派第 3 轮 |
| 6 本机真实路径 | 2026-12-18：(a) 用 stdio ACP 客户端驱动本 worktree 的 `seek acp`（未经 Paseo UI；Paseo 的默认 OpenCode 通道当月额度已满，改经 `session/set_config_option` 选 `deepseek:deepseek-flash`），`SEEK_AUTO_COMPACT=22000`，8 文件逐个读取任务：一个 prompt 内中途压缩 2 次，两条提示与 `usage_update` 齐全，同一 sessionId，`end_turn` 收尾、未发「继续」，答案 8 个 code 全对且顺序正确。(b) 归档 `20261218-030850-02016ac18152b0fc` 截在第 712 / 688 轮重放（真实 deepseek-flash 摘要 7–10s、33–35 万 token；用生产 `InPlaceMidTurn` 组历史 714→6 条、11.4k token；只看下一步、不执行工具，所以没有续跑 3 轮）：712 处下一步 = `grep tw-card-tool… internal/render/svg.go`，与原会话下一步同一动作；688 处下一步 = 读 `internal/stage/turn.go` 开始实现，原会话还多做了一步数据统计，但没有回去从 board / git log 摸底。续跑请求关了 thinking：该归档出自 opendesign eco 通道，约 130 条带工具调用的 assistant 没有 `reasoning_content`，DeepSeek thinking 模式会 400——不压缩的原历史一样会 400，与本功能无关，另报 |
| 7 测试环境 | 本次不部署（seek 无测试环境；发版走 release 流程，不在本方案范围） |
| CI 门（本地全跑） | 2026-12-18：gofmt / vet / `go test -race` / build / `go mod tidy -diff` / 5 目标交叉编译 / layer-lint / doc-budgets / pitfalls 全过；web-gate 二进制体积门超 393B（main 已 over 196,745B，本改动等长短路径实测 +50,474B）→ 按脚本规定 `--ratchet +50474` 并在 `scripts/web-size-baseline.txt` 写理由；短路径复跑 web-gate 通过（over 196,745B / 预算 204,800B） |
| 外审（交付盲审） | 2026-12-18 Web Gemini（Neon）盲审生产 diff + AGENTS.md 硬约束原文：1 阻断 + 5 盲点 + 6 待核实，逐条本地核实见 §9 #36–40；对话已按 chatId 删除、标签页已关 |
| 8 收工反思 | 2026-12-18。**卡点**：① 事件通道有 32 格缓冲，「先发事件」≠「lane 先做完」——hook 顺序与 ack 竞争两次栽在同一处，方案评审三轮都没抓到，靠 ACP 级测试与 `-race` 复现才露出；② 方案只用 DeepSeek 单一 id 语义推演，没想到 Gemini 每轮重编号；③ 「413 单独成立」是修复引入的新误判，由修复验证员抓到——印证了「修完必派验证员」；④ 一次 python 批量编辑误删了相邻测试，从会话 transcript 找回（未跟踪文件没有 git 底）。**做对的**：先写 ACP 级测试再收尾；真实路径用真实模型 + 真实归档重放，抓到估算偏差。**遗留**：外审第 1 轮的阻断（#36）已修并经真实 API 实测验证，未做第 2 轮复核（规则允许但非必需）；Paseo UI 本身未走（用 stdio 客户端替代）；重放没执行工具、未续跑 3 轮；无关发现「opendesign 通道历史切 DeepSeek thinking 会 400」待用户决定；第二批 TUI / 第三批 print 未开始。**状态**：2026-12-18 用户确认偏离项并要求发 v0.17.1，第一批改 done |

## 1. 要解决的问题

三条 lane 的自动压缩都只在**回合结束 / 进程结束**判定：

- ACP：`cmd/seek/acp_compact.go` `maybeAutoCompact`
- TUI：`internal/tui/update_agent.go` `maybeAutoCompact`
- print/json：`cmd/seek/compact_lane.go`

所以一个多轮工具调用的回合可以一路越过阈值。

**本方案真正换来的是两件事**（评审 M6 修正后的口径）：

1. **窗口安全**：小窗口模型（128k / 200k）上，一个长回合会直接撑爆窗口，回合以 `ErrorEvent` 死掉，用户发「继续」也照样溢出。主循环目前没有任何溢出处理，只有 `Summarise` 里有（`pkg/agent/agent.go` `isContextOverflowError`）。
2. **阈值有意义**：配置的 `auto_compact` 在长回合里形同虚设。

**本方案换不来的**：2026-12-18 那次事故（ACP 会话 `20261217-090646-ab7ae880c84128a3`），回合在 02:32:59 越过 350k，跑到 400,604，**正常结束**（`end_turn` 03:08:50），之后才压缩。用户 42 分钟后发的「继续」是新请求，不是续跑被中断的回合。那次真正的体验问题有两个：

- 回合尾压缩的提示语让人以为被中断了：由 worktree `fix/acp-compact-notice` 单独修，未提交；
- 压缩后，一句裸「继续」让模型花约 66k tokens 重新摸底：由 D3 的摘要 prompt 改动缓解。

中途压缩不会消掉那一次的「继续」。

## 2. 现状与约束

- **切入点**：`pkg/agent/agent.go` `PromptFiles` 主循环，工具分支里 `a.appendMessage(batch...)`、`TurnEnd`、`NotifyPostTurn`、`settledTurns++` 之后（循环体末尾），**下一次迭代顶部的 `commitInjected` / `commitGuidance` 之前**。此时历史以本批工具结果结尾；`TurnEnd` 和压缩点之间没有任何 append。
- **新增的跨迭代状态 `tailFrom`**：原循环不持有消息下标，本方案新增一个，规则写死：
  - 只在**最终进入工具分支**的那一轮更新，值为 `a.appendMessage(assistant)`（工具 / 非工具分叉之前那一次 append）**之前**的 `len(a.messages)`；
  - 非工具轮不更新；
  - 每个 Prompt 开始时初值为 −1，表示「没有可保留的工具轮」；
  - 发 `CompactCommit` 前记下 `tailLen = len(a.messages) − tailFrom`。ack 为 nil 后改写为 `tailFrom = len(a.messages) − tailLen`（−1 保持 −1）。这样不依赖有没有 system prompt（`Reset` 只在 `SystemPrompt != ""` 时补 system），也不需要 agent 知道携带了几条。
- **单一 agent、多 lane（阻断级约束）**：`cmd/seek/main.go` 只建一个 `mainCfg` → 一个 `ag`，TUI / print / json / RPC（`internal/rpc/server.go`）/ goal / ACP（`runACP(ctx, acpOptions{ag: ag, …})`）共用；`rebuildAgentConfig` 还会复制基础 config。**不存在「只给 ACP 设 Config 字段」的位置**，不处理握手事件的 lane 一旦被开启就会永远卡在 ack 上（print/json 没有取消途径）。
- **写盘竞态**：ACP 消费 goroutine 在每个 `TurnEnd` 上 `saveTurn()`。落盘与 `Reset` 必须在消费端这一个 goroutine 完成，agent 等其回执，否则会违反 `internal/compact` 的铁律「完整历史先落盘，再重置」。
- **单一实现**：压缩 / 归档 / 改写历史只在 `internal/compact`。bootstrap pair 是 prompt，改措辞就是改 prompt。
- **前缀缓存**：压缩那一刻缓存必然整体失效。**未开启中途压缩的 lane，主对话请求必须逐字节不变**。摘要请求是旁路调用，不受此约束，但改它要显式写出（D3）。
- **机器写的 user 消息要登记**：`internal/machineuser` `KindOf` 按开头文本识别机器写的 user 消息，否则 ACP 回放（`acp_replay.go`）、记忆 / skill 蒸馏、标题、suggester、导出都会把它当成人话。
- **DeepSeek 推理回放**：带 `tool_calls` 的 assistant 消息回放时必须带着 `ReasoningContent`（`pkg/deepseek/stream.go` `StripReasoningContent` 的注释），尾巴必须整条原样拷贝。
- **plan 状态从 transcript 折叠**：`internal/tools/plan/reconstruct.go` `ReconstructFromTranscript` 在 `session/load` 与会话切换时用。它依赖最近一次 `[plan: approved]` 的 propose 结果及其后的 `plan(...)` 调用。普通压缩会把它们摘要掉：这是回合尾压缩已有的问题，但中途压缩恰好在 plan-execute 长回合里触发。
- **ACP 回合内注入**：`PromptDuringTurn`（`main.go`）会在回合中把用户消息排进注入队列，在下一次迭代顶部 `commitInjected` 时 append。
- **阈值不按窗口封顶**：`budget.AutoCompactAt` 原样返回 `at_tokens`。用户配置是 `at_tokens: 350000`，换到小窗口模型就永不触发。
- **摘要耗时**：400k 历史的摘要实测约 54s（trace 03:07:56 → 03:08:50）；回合尾路径用 60s 的 `summariseCeiling`。
- **复用**：`Agent.Summarise` 已带溢出兜底（`compact_rescue.go`）。
- **ACP 并发纪律**：`session/new` 不持回合闸，可能并发写会话槽的 CWD/Effort，所以必须沿用「拷贝 → 在 `b.mu` 下只回写压缩负责的字段」的写法。

## 3. 方案设计

### 3.1 开启方式：setter，只在答握手的车道调

- `pkg/agent` 新增 `func (a *Agent) SetMidTurnCompact(c *MidTurnCompact)`，nil 表示关。
- `MidTurnCompact{At func(model string) int; SummariseTimeout time.Duration}`，**不放进 `Config`**，`rebuildAgentConfig` 也不会复制它。
- 唯一调用点是 `cmd/seek/compact_midturn.go` 的共享 helper `armLaneMidTurnCompact(ag, store, noSave, at)`（`noSave` / `store == nil` / `at == nil` 时不调用）。
- 它的调用者（2026-12-19 统一后，卡 c_tmtksv）：`acp_compact.go:armMidTurnCompact`（ACP）、`main.go:run` 的 TUI 入口与 `RebuildAgent` 闭包（TUI——重建的 agent 要重新武装，因为 setter 不是 Config 字段）、`main.go:runPrint`、`main.go:runJSON`（print/json，`ec.noSave` 或 `ec.threshold == nil` 时不武装）。
- guard（验收 9）用 `go/ast` 按**所在函数**判定，按文件判定不行，因为 `mainCfg`、`runACP`、ACP 消费循环都在 `main.go` 里：
  - 非测试代码中 `SetMidTurnCompact(` 的唯一调用者是 `armLaneMidTurnCompact`；
  - `armLaneMidTurnCompact` 的调用者集合固定为上面五个（`internal/guards/midturn_test.go` 钉住）。

### 3.2 触发判定（agent 侧）

- **有效阈值**：
  - `budget.Known(model)` 为真时，`eff = min(at(model), window − turnMaxTokens() − margin)`；margin 取 4096，与 `rescueOutputReserve` 同量级。
  - 模型未知时，`eff = at(model)`，**不封顶**：`budget.Limit` 对未知模型回落到 128k，封顶会让 1M 模型每回合都被误压。
  - `at ≤ 0` 或 `eff ≤ 0`（例如显式 `--max-tokens` 接近窗口）视为关。
  - 已知模型上，即使 `at_tokens` 大于窗口，也会在撑爆前触发；未知模型靠 §3.7 的溢出兜底。
- **读数** `reading = usage.PromptTokens + usage.CompletionTokens + estimateTokens(本批 append 的消息)`。复用 `compact_rescue.go` 的 `estimateTokens`，补上「刚 append 的工具结果不在 usage 里」这一块。
- 其余条件：`reading ≥ eff`、`ctx.Err() == nil`、`turn < MaxTurns-1`、过防风暴闸（3.6）。

### 3.3 握手

1. `out <- CompactStart{Used: reading, At: eff, ready}`，然后阻塞在 `select { case <-ready: … ; case <-ctx.Done(): … }`；lane 做完摘要前的事（PreCompact hook）后调 `Ready()`。out channel 有 32 格缓冲，不握手的话摘要请求会抢在 hook 前面（实施时 ACP 测试抓到，验收 13）。ctx 结束 → `CompactEnd{Err}`，不发摘要请求。
2. 用 `context.WithTimeout(ctx, SummariseTimeout)` 调 `a.Summarise`。lane 传 **120s**：400k 实测 54s，60s 偏紧。
   - 回合 ctx 被取消 → 走现有 canceled 退出，历史不动；
   - 只是子 deadline 到期或其它错误 → `CompactEnd{Err}`，继续跑。
3. `out <- CompactCommit{Summary, Usage, Request, Images, Files, TailFrom, ack}`，然后**无条件**等 ack（不听 `ctx.Done`）：commit 发出后 lane 可能正在对 agent 历史做 `Reset`，被取消放行的循环会与它竞争（代码评审复现了 `-race` 报警，且会把已完成的压缩误报为失败）。lane 每条路径都 Ack，`handleMidTurnCommit` 自己先查 ctx。
   - `Images` / `Files` 是本 Prompt 用户消息的附件：那条消息被摘要掉、摘要只有文字，lane 把附件挂到续跑消息上。
   - `TailFrom` 取 §2 规则维护的 `tailFrom`，不靠向后扫描。
   - `Request` 是本 Prompt 经 PrePrompt hook 改写后的 userText 加上本 Prompt 内已经 `commitInjected` 的人类注入消息文本，按时间顺序拼接。
   - `ack` 的缓冲为 1，`Ack` 只取第一次。
4. ack 为 nil：按 §2 改写 `tailFrom`，然后 `out <- CompactEnd{Estimate}`。`Estimate` 是 agent 用 `estimateTokens(a.messages)` 算出的压缩后估算，供 lane 发 `usage_update`，`estimateTokens` 不必导出。ack 非 nil：`out <- CompactEnd{Err}`，视为未压缩，继续跑。

agent **不落盘、不自调 `Reset`**。等 ack 期间 agent goroutine 不持 `a.mu`，所以消费端调 `Reset` / `Messages()` 是安全的。消费端处理握手时不往 agent 的 out channel 发东西，32 格缓冲不会死锁。

### 3.4 压缩后的历史形状（`internal/compact`）

新增：

- `MidTurnContinuePrefix = "[compact: mid-turn] "` 常量，在 `internal/machineuser` 登记新 kind `CompactMidTurn` 及开头识别，并补钉住测试。全文大意：*Context was compacted in the middle of the current task. The request you are working on was: «原请求». Continue the task from where you left off; the work carried over below is verbatim.*
- **原请求**：取 `CompactCommit.Request`，按 4 KiB 截断（截断处标 `…[truncated]`）。
- **plan 携带**（D6）：**只从 `history[:TailFrom]` 里取**，避免与尾巴重复。若其中有 `[plan: approved]`，按原顺序**原样**携带：最近一次批准的 propose assistant 消息及其 tool 结果，加上其后所有 `plan` 工具的 assistant 消息及结果。
  - 同一 assistant 消息里混有其它工具调用时，整条连同全部结果、以及该批的工具图片 user 消息一起带上，保证配对合法。
  - `ReconstructFromTranscript` 只依赖相对顺序（按 ID 匹配 propose 调用），不依赖绝对下标，所以这样携带足够。
- **尾巴**：`TailFrom ≥ 0` 时 `history[TailFrom:]` 原样拷贝，包括 `ReasoningContent`、工具图片 user 消息、同批所有 tool 结果，以及溢出兜底场景下其后已 commit 的注入 / guidance user 消息。`TailFrom == −1` 时尾巴为空。
- `MidTurnBootstrap(summary, continueMsg, carry, tail)` 产出：

```
[system] [U: BootstrapUserPrefix+summary] [plan 携带(A,T…)…] [A: BootstrapAssistantReply + ReinjectBlock]
[U: MidTurnContinuePrefix…+ModeReminder] [A: 本批 tool_calls] [T: 结果…] ([U: 工具图片])
```

  `ReinjectBlock`（`internal/compact/reinject.go`，c_e4th3j）是确定的（不调模型、不读时钟）规则块，接在回执句之后：压缩后到下一句话之间没有任何用户回合，memory / hook 的 `Prepend` 与每回合 `ModeReminder()+workflowReminder` 都不会触发，这段补在最近处。它只重申「只存在于每回合注入」的规则，不复制 system prompt（第三份 prompt 副本就是漂移源）。

  消息按 user/assistant 交替，tool 结果紧跟其 assistant。最后一条通常是 tool 结果或工具图片 user 消息；溢出兜底场景下可能是已 commit 的注入或 guidance user 消息；尾巴为空时是续跑 user 消息。DeepSeek 与二线 provider 都合法。

- `InPlaceMidTurn(live, store, ag, summary, request, reminder, tailFrom)`：与 `InPlace` 同序，先存归档，再 `Reset`，再存 live。

### 3.5 ACP lane（第一批）

消费循环新增三个分支：

- `CompactStart`：触发 PreCompact hook（`Trigger: "auto"`，与回合尾一致，在摘要**之前**），随后 `e.Ready()` 放行摘要，并发压缩提示：`Context reached N tokens mid-task (auto-compact at M) — compacting; the turn will continue automatically…`（能力门控：客户端声明 `session.compaction` 时发 `compaction_update` `in_progress` 并返回该 `compactionId`；否则发独立可见的 `agent_message_chunk`，见 `internal/acp/compaction.go`）
- `CompactCommit` → `handleMidTurnCommit`：
  - **先查 `ctx.Err()`**：已取消就 `Ack(ctx.Err())`，什么都不写。
  - 否则作为**一个整体**跑完：拷贝会话槽 → `InPlaceMidTurn` → 在 `b.mu` 下只回写压缩负责的字段 → `ctxMeter.reset()` → Ack。
  - **Ack 语义**：
    - `archive == nil`（归档没存上，Reset 未发生）→ `Ack(err)`；
    - `archive != nil` 但 live 保存失败（Reset 已发生）→ stderr 记一条警告，然后 `Ack(nil)`。与回合尾 `maybeAutoCompact` 的处理一致，下一次 `saveTurn` 会重写 live 文件。
- `CompactEnd`：
  - 回合已取消时 `CompactStart` 只放行、不触发 hook 不发提示，失败的 `CompactEnd` 不发提示（回合正在以 cancelled 结束，「继续跑」是假话）。
- 成功后：按 `Estimate` 补发一帧 `usage_update`（客户端仪表立即回落），再以同一 `compactionId` 发终态 `completed`（摘要文本 `Context compacted — continuing the task. Full history archived as session <id>.`）；未声明能力的客户端发独立可见的 `agent_message_chunk`。
  - 失败：`failed` 终态（`error` 文本 `Auto-compact failed mid-task; continuing without compaction.`）。
  - 回合已取消：已打开的 `in_progress` 标记必须关掉（`cancelled`，不带文本），避免客户端一直转圈；未声明能力的客户端什么都不发。

### 3.6 防风暴（agent 内，单个 Prompt 作用域）

- **数尝试，不数成功**：单个 Prompt 最多 2 次尝试；任何一次失败（摘要错误或超时、ack 报错）后，本 Prompt 不再尝试。
- 两次尝试之间至少隔 2 个模型轮。
- 压缩后第一轮读数仍 ≥ eff（尾巴或携带本身就超）→ 本 Prompt 不再尝试，交给回合尾或 3.7。

### 3.7 溢出兜底（红队 M2）

触发条件同时满足以下几项：

- `runTurn` 返回的错误带 HTTP 状态 413（请求过大，正文常是 "Request Entity Too Large"，不含溢出措辞），或 400 且下一条成立。不带溢出措辞的 413 还要求历史估算 ≥ 阈值的一半：它可能是字节超限（大附件、代理的 body 上限），压缩缩不了附件（附件随续跑消息带上），压了只会丢历史再 413 一次：DeepSeek lane 看 `*deepseek.APIError.StatusCode`；二线 lane 看新增的导出类型 `llm.HTTPStatusError{Status int}`（D7）。现状是 openai 的 `statusError` 未导出，anthropic / gemini 只返回 `fmt.Errorf`，而预算表里的小窗口模型（Claude 200k、gpt-4o 128k）恰好全在二线，DeepSeek 条目全是 1M；
- （仅 400）错误文本命中 `isContextOverflowError` 的子串；
- 本 Prompt 还有尝试额度；
- 中途压缩已开启。

只看子串的话，误判会付出一次有损压缩，所以加状态码这一条，新增 helper `isMainRequestOverflow`。现有 `isContextOverflowError` 不改，它的调用方（摘要重试）语义不变。

处理：

- 按 3.3–3.5 压缩一次，然后在**同一次循环迭代内**再调一次 `runTurn`（`turn` 不变，不重发 `TurnStart` / `NotifyPreTurn`，属于同一逻辑轮）；
- 重试仍失败 → 照旧 `ErrorEvent`。

状态说明：失败的 `runTurn` 不 append 任何东西（错误在 `appendMessage(assistant)` 之前返回）。本迭代顶部 commit 的注入 / guidance 消息位于上一批工具轮之后，被 `history[tailFrom:]` 原样带上，历史合法。`tailFrom` 已按 §2 规则在上次压缩后改写，不会指向旧历史。

### 3.8 回合尾压缩保留

逻辑不改。

### 已知取舍

| 取舍 | 为什么可接受 |
|---|---|
| 每次中途压缩缓存整体失效 + 一次 ~54s 的摘要调用 | 不压的代价是撑爆窗口，或带着巨大前缀跑每一轮；防风暴闸限制每个 Prompt 最多 2 次 |
| 摘要有损，续跑后可能重复探路 | 原请求、plan 携带、本批原文三样保留，再加 D3 的摘要 prompt |
| `CompactCommit` 带回执，开了却不 Ack 的 lane 会永久卡死（ack 等待不听 ctx） | setter 只在 `runACP` 调用 + guard 9；ACP handler 每条路径都 Ack。听 ctx 的代价是与 lane 的 `Reset` 竞争，更糟 |
| ack 等待中取消时，压缩可能已经完成 | 保证「要么完整压缩、要么原样」，不保证「一定原样」（验收 4）；结果按实际上报 |
| PrePrompt hook 的 `Prepend` 消息（记忆注入等）随原请求一起被摘要掉 | 改写后的请求原文与附件保留；Prepend 是上下文块，摘要承载其要点 |

## 4. 不做什么

- 第一批不改 TUI、print/json、RPC、goal lane（D1；setter 不在那些 lane 调用）。——**2026-12-19 更新（c_tmtksv）**：用户拍板统一行为，TUI 与 print/json 已接入（fork 子会话形态：`ForkSnapshotMidTurn`，父会话保留完整历史，回合在子会话上续跑；ACP 仍是原地 `InPlaceMidTurn`）；RPC / goal lane 仍不接（未答握手）。
- 子代理不做中途压缩（`subagent_glue.go` 自建 config，不调用 setter）。
- 不新增配置项（D4），沿用 `auto_compact` / `$SEEK_AUTO_COMPACT`。
- 不改回合尾压缩的触发逻辑，也不在本方案修回合尾压缩丢 plan 状态的既有问题（另开卡）。
- 不改 bootstrap pair 两条现有措辞。

## 5. 验收标准

1. fake backend（`httptest`），阈值 5000，三轮工具回合、第 2 轮越过阈值：摘要请求恰 1 次；第 3 轮请求的 messages 正好是 §3.4 布局；回合以 `end_turn` 结束，只有一个 `PromptResult`。
2. **读数含本批**：第 1 轮 usage 低于阈值，但其后一个巨大工具结果让估算越过阈值时，第 2 次请求前就会压缩。
3. **有效阈值**：
   - 已知 32k 窗口的模型配 `at_tokens` 350000，越过 `窗口 − maxTokens − margin` 即触发；
   - **未知模型**配 `at_tokens` 350000，读数 200k 时不触发（不按 128k 回落值封顶）；
   - `eff ≤ 0` 时永不触发。
4. **取消**：handler 开始前取消 → 内存与磁盘都不变；handler 开始后取消 → 完整压缩（归档存在、live `ParentID` 等于归档 id、两份文件一致）。绝无半态。
5. **防风暴**：摘要上游持续 500 时，单个 Prompt 摘要请求恰 1 次；尾巴超阈值时恰 1 次；正常情形 ≤ 2 次，且相邻两次至少隔 2 个模型轮。
6. **超时**：摘要上游挂住，到 `SummariseTimeout` 后发出失败提示，回合继续跑完。
7. **未开启**（未调 setter）：主对话请求逐字节不变（照 `TestSummarise_NormalPath_BytesUnchanged`）；TUI / print / json 不会因新事件卡住。
8. **磁盘**：
   - 归档含第 2 轮工具结果在内的完整历史；live `ParentID` 等于归档 id；ACP sessionId 不变；
   - 归档 Save 失败 → 内存历史不变、无 Reset、`Ack(err)`、回合继续；
   - live Save 失败（归档已存）→ `Ack(nil)`、agent 视为已压缩、出现成功提示、stderr 有警告、下一次 `saveTurn` 后 live 文件与内存一致。
9. **guard**（`internal/guards`，`go/ast`）：
   - 非测试代码里 `SetMidTurnCompact` 的唯一调用者是 `armMidTurnCompact`，后者的唯一调用者是 `runACP`；
   - 在 `main.go` 的 `mainCfg` 附近或 `runPrint` 里加一个调用，测试失败。
10. **尾巴与携带**：
    - 多工具批、带工具图片消息、无工具轮（尾巴为空）；
    - assistant 带 `ReasoningContent` 原样保留；
    - 回合中 `PromptDuringTurn` 注入的消息在压缩后仍然存在，位于尾巴之后、下一轮之前；
    - 有已批准 plan 时，`ReconstructFromTranscript(压缩后) == ReconstructFromTranscript(压缩前)`（步骤、下标、批量审批标志）；
    - 批准或 `plan` 调用就在本批时，压缩后历史里没有重复的 `tool_call_id`；
    - `tailFrom` 失效场景：压缩 → 一个非工具轮（auto-continue）→ 溢出兜底，兜底用的尾巴起点是新历史里的位置，不 panic、不以孤立 tool 消息开头；
    - 上一条在 `SystemPrompt == ""` 与有携带两种配置下各跑一遍；
    - `Request` 含本 Prompt 内经 `PromptDuringTurn` 注入的人类消息文本。
11. **机器消息**：`machineuser.KindOf(MidTurnContinue 消息) == CompactMidTurn`；ACP `session/load` 回放不把它渲染成用户消息。
12. **溢出兜底**：
    - fake 上游对第 N 轮返回 400 + context-length 文本 → 压缩后重试成功，且没有第二个 `TurnStart`；
    - 重试再溢出 → `ErrorEvent`，且只压缩 1 次；
    - 返回 200 流内错误或 5xx、文本含 "too long" → **不**压缩。
    - 二线 lane（fake openai 兼容端点）返回 400 + context-length 文本 → 同样触发压缩重试；三个二线 provider 的非 2xx 都能 `errors.As` 成 `*llm.HTTPStatusError`。
13. **ACP 帧**：PreCompact hook 在摘要请求之前触发；两条中途提示出现在对应位置；压缩后立即有一帧回落的 `usage_update`；终止帧之后没有任何帧。
14. **`-race`**：中途压缩期间并发 `session/new`，会话槽 CWD/Effort 不被覆盖（照 `TestACPAutoCompact_FirstNewSessionDuringSummaryKeepsCWD`）。
15. **D3**：摘要 prompt 的新文本由一条字节级测试钉住；该测试注释写明这是旁路请求，不受主对话逐字节约束。
16. **真实路径（第 6 关）**：
    - (a) Paseo 下设 `SEEK_AUTO_COMPACT=20000`，跑一个多轮工具任务：压缩后不用发「继续」就自动跑完，trace 里可见归档 id 与两条中途提示；
    - (b) 真实模型重放：用归档 `20261218-030850-02016ac18152b0fc` 截到越过阈值那一轮，做中途压缩后续跑 3 轮。人工判读：续跑的是那一步正在做的事，而不是从 board/git log 重新摸底。记录写进八关表。
17. 文档：`docs/guide-budget.md` §2.5 lane 表新增「ACP：回合中途」行，并写明有效阈值按窗口封顶；`docs/guide-zed.md` 同步；`internal/compact` 包文档「Three lanes drive it」段补上 mid-turn。
18. `go test -race ./...` 全绿。
19. 本 plan 状态字段改 done。

**验收对照（第一批）**：1 `TestMidTurn_CompactsAndContinuesSameRound`、`TestACPMidTurn_CompactsAndFinishesTheTurn`；2 `…ReadingCountsAppendedBatch`；3 `…EffectiveThreshold`；4 `…CancelDuringSummaryLeavesHistory`、`…CancelDuringCommitWaitsForAck`、`…CancelWhileLaneNeverReady`、`TestACPMidTurn_HandlerSeesCancelWritesNothing`、`…CancelAfterHandlerStartsCompactsWhole`、`…CancelDuringSummary`；5 `…SummaryFailureStopsAttempts`、`…AttemptCapAndTailTooBig`；6 `…SummariseTimeout`；7 `…UnarmedAndUnfiredBytesIdentical`、`TestACPMidTurn_NotArmedWithoutStore`；8 `internal/compact` midturn 测试 + `TestACPMidTurn_ArchiveSaveFailure…`、`…LiveSaveFailureStillCompacted`；9 `TestGuardMidTurnCompactArmedOnlyByACP` + 夹具 `TestGuardCallSites_FixtureCatchesExtraCaller`；10 `internal/compact/midturn_test.go`、`…InjectedMessageSurvivesAndIsQuoted`、`…TailIndexSurvivesCompactionThenOverflow`；11 `TestMachineUserKind_RecognizesEveryKind` 表项、`TestACPMidTurn_ReplayHidesContinuation`；12 `…OverflowFallbackRetriesOnce`、`…OverflowFallbackSecondTier`、`…Overflow413WithoutOverflowWords`、`…OverflowTwiceSurfaces`、`…OverflowWordsWithoutOverflowStatusDoNotCompact`、三个 provider 的 `HTTPStatusOf` 测试；13 `TestACPMidTurn_CompactsAndFinishesTheTurn`；14 `TestACPMidTurn_FirstNewSessionDuringSummaryKeepsCWD`；15 `TestSummariserPrompt_Pinned`；16 见八关表第 6 关；17 文档已改；18 已跑。

**验收对照（第二批 / 第三批，c_tmtksv）**：TUI — `internal/tui/midturn_test.go` 的 `TestMidTurn_TUICompactsAndContinues`（真 agent + httptest，阈值 5000，3 轮工具回合，第 2 轮越阈，摘要恰 1 次，第 3 轮请求 = MidTurnBootstrap 布局，以 AgentEnd 收尾，滚动区两行提示，PreCompact 恰 1 次 auto，父/子两份 transcript）与 `TestMidTurn_TUIUnarmedStaysPut`；print/json — `cmd/seek/compact_midturn_test.go` 的 `TestRunJSON_MidTurnCompactsAndContinues`（另断言 `compact` 行与 `agent_end.session_id` = child）、`TestRunPrint_MidTurnCompactsAndContinues`（child.Turns 归零）、`TestRunPrint_MidTurnUnarmedBytesIdentical`（未武装 / 武装未触发请求逐字节一致）、`TestRunJSON_MidTurnNoSaveNeverArms`；guard 改名 `TestGuardMidTurnCompactArmedOnlyByHandshakeLanes`（白名单五个调用点，夹具保留）。

## 6. 任务拆解（第一批）

### 步骤 1：compact 与 machineuser
- `internal/machineuser/machineuser.go`
  - [x] 新 kind `CompactMidTurn` + 开头常量 + `KindOf` 分支
- `pkg/agent/machineuser.go`
  - [x] 再导出 `MachineCompactMidTurn`（与既有 kind 的再导出同形）
- `internal/compact/machineuser_test.go`（按 `machineuser.go` 头注约定，措辞由拥有方包钉住）
  - [x] 验收 11（识别部分）：`MidTurnContinuePrefix` 构造的消息被识别为 `CompactMidTurn`
- `internal/compact/compact.go`
  - [x] `MidTurnContinuePrefix` 与续跑消息构造（含原请求 4 KiB 截断）
  - [x] plan 携带抽取（依据 `[plan: approved]` 与 `plan` 工具调用；混合批整条带上）
  - [x] `MidTurnBootstrap`、`InPlaceMidTurn`
  - [x] 包文档「Three lanes drive it」段补 mid-turn
- `internal/compact/compact_test.go`
  - [x] 验收 10（形状、尾巴、`ReasoningContent`、plan reconstruct 相等）、验收 8 中归档 Save 失败中止
- 完成标志：`go test -race ./internal/compact/ ./internal/machineuser/` 通过
- 依赖：无

### 步骤 2：agent 侧
- `pkg/agent/events.go`
  - [x] `CompactStart` / `CompactCommit`（`Summary`、`Usage`、`Request`、`TailFrom`、`Ack`）/ `CompactEnd`
- `pkg/agent/agent.go`
  - [x] `MidTurnCompact` 类型 + `SetMidTurnCompact`（在 `a.mu` 下写，循环入口读一次快照）
  - [x] `tailFrom` 维护（§2 规则：`appendMessage(assistant)` 前记录、仅工具轮生效、ack 成功后改写、−1 语义）
  - [x] `settledTurns++` 之后判定（有效阈值含 `budget.Known` 分支 + 估算读数）与握手；`CompactEnd.Estimate`
  - [x] `Request` 拼接：`commitInjected` 改为同时返回本次 commit 的原始文本（现只返回 bool，append 的是 `text + ModeReminder()`），更新两处调用点，循环维护本 Prompt 的注入文本切片
  - [x] `tailFrom` 初值 −1；压缩前记 `tailLen`，ack 成功后按 `len(a.messages) − tailLen` 改写
  - [x] 防风暴计数（数尝试，失败即停）
  - [x] 溢出兜底：新增 `isMainRequestOverflow`（状态码 400/413 + 子串）→ 压缩 + 同迭代重试一次
  - [x] `summariserPrompt` 补「进行中的任务 + 下一步」（D3）
  - [x] `Prompt` 文档注释的 loop 说明补一步
- `pkg/llm`（D7）
  - [x] 新增导出 `HTTPStatusError{Status int; Body string}`（与 `ModelDeprecatedError` 同形），实现 `error`
- `pkg/llm/provider/openai/client.go`、`anthropic/client.go`、`gemini/client.go`
  - [x] 非 2xx 响应返回 `*llm.HTTPStatusError`（`Error()` 文本保持现状，避免改动既有错误展示与测试）
- `pkg/agent/midturn_compact_test.go`（新）
  - [x] 验收 1（agent 部分）、2、3、4（agent 部分）、5、6、7、12、15
- 完成标志：`go test -race ./pkg/agent/` 通过
- 依赖：步骤 1（生产代码不依赖；测试用的假 lane 用 `compact`）

### 步骤 3：ACP lane
- `cmd/seek/acp_compact.go`
  - [x] `armMidTurnCompact()`（`store` 与 `autoCompactAt` 非 nil 才调 `SetMidTurnCompact`，`At: b.autoCompactAt`，`SummariseTimeout: 120s`）
  - [x] `handleMidTurnCommit`（先查 ctx，再整体执行，按 `archive` 是否为 nil 决定 Ack）+ 三条提示 + PreCompact hook 挂在 Start 分支 + `CompactEnd.Estimate` 的 `usage_update`
- `cmd/seek/main.go`
  - [x] `runACP` 内调用 `b.armMidTurnCompact()`
  - [x] ACP 消费循环加三个事件分支
- `cmd/seek/acp_replay.go`
  - [x] 回放识别 `CompactMidTurn`（若 `KindOf` 已覆盖则只加测试）
- `cmd/seek/acp_compact_test.go`
  - [x] 验收 4（ACP 部分）、8、11（回放部分）、13、14
- `internal/guards/`
  - [x] 验收 9
- 完成标志：`go test -race ./cmd/seek/ ./internal/guards/` 通过
- 依赖：步骤 2

### 步骤 4：文档与真实路径
- `docs/guide-budget.md` §2.5、`docs/guide-zed.md`
- 实施中的非显然发现 → `docs/pitfalls/`（对应 section）
- 验收 16(a)(b)，记录进八关表第 6 关
- 依赖：步骤 3

## 7. 工作量

| 块 | 估计 |
|---|---|
| 步骤 1 | 0.6 天（plan 携带是新增量） |
| 步骤 2 | 1.3 天（溢出兜底、有效阈值、`llm.HTTPStatusError` 是新增量） |
| 步骤 3 | 0.6 天 |
| 步骤 4 | 0.4 天（含真实模型重放） |
| **第一批合计** | **约 2.9 天** |
| 第二批 TUI（2026-12-19，c_tmtksv） | `internal/tui/midturn.go`：三个事件分支；`handleMidTurnCompactCommit` 同步 `ForkSnapshotMidTurn` → 采纳 child + `resetSessionCounters` → tracker Record+Seal → `compactedMsgs` → trace → Ack；PreCompact 在 tea.Cmd 里跑完再 `Ready()`。武装点：`cmd/seek/main.go` 的 TUI 入口与 `RebuildAgent`（setter 不是 Config 字段，重建的 agent 要重新武装）。探针结论：流式中途换 `m.opts.Session` 后状态栏 / 持久化 / `--list` 都跟着 `m.opts.Session` 走，无需额外状态 |
| 第三批 print/json（2026-12-19，c_tmtksv） | `cmd/seek/compact_midturn.go`：`midTurnStart` / `midTurnCommit`（`ForkSnapshotMidTurn`，Ack 语义同 ACP：归档成功即 Ack(nil)）/ `midTurnEnd`；`runPrint` / `runJSON` 开头 `armLaneMidTurnCompact`（`ec.noSave` 或阈值 nil 时不武装），消费循环加三分支；json 在 Commit 发 `compact` 行（Trigger auto、SessionID=child、SnapshotID=parent），`agent_end.session_id` 自然指向 child；child 计数归零（预压缩的 turns/toolCalls 不算给子会话） |

## 8. 待拍板的决策点

| | 问题 | 倾向（批准时确认） |
|---|---|---|
| D0 | **还做不做**。评审证实这次事故里那句「继续」中途压缩省不掉；本方案换来的是小窗口模型不撑爆、阈值在长回合里有意义 | 做，但不急：你主力是 1M 窗口模型，事故当天离撑爆还有约 600k。若你基本不用小窗口模型，可以先只合提示语修复（`fix/acp-compact-notice`）+ D3，这份方案搁置 |
| D1 | 范围 | 第一批只做 ACP；TUI、print 各自另批 |
| D2 | 压缩后保留本批工具调用原文 | 保留（另外已固定携带原请求） |
| D3 | 摘要 prompt 补「进行中的任务 + 下一步」 | 补，改共用的 `summariserPrompt`，回合尾压缩同样受益；作为旁路请求的显式例外，用验收 15 钉住 |
| D4 | 中途压缩单独阈值 | 不要，共用 `auto_compact`，加窗口封顶 |
| D5 | 防风暴参数 | 单 Prompt 最多 2 次尝试、失败即停、间隔 ≥ 2 轮、尾巴超阈值即停 |
| D6 | plan 状态携带（评审 M3） | 第一批就做：中途压缩恰在 plan-execute 长回合里触发，丢了步骤表会直接执行错步 |
| D7 | 二线 provider 补导出的 `llm.HTTPStatusError`（第 3 轮评审） | 做，否则溢出兜底只对全是 1M 窗口的 DeepSeek 生效，等于没做；改动面是 `pkg/llm` + 三个 provider 的错误返回，`Error()` 文本不变 |

## 9. 评审记录（第 3 关）

第 1 轮（2026-12-17）：设计工程师 + 红队，全新只读子代理并行。评审员没有改动方案文件（shasum 与留底一致）。

| # | 来源 | 严重度 | 问题 | 状态 |
|---|---|---|---|---|
| 1 | 设计+红队（互证） | 坏功能 | 单一 `mainCfg` 共享给所有 lane，照稿设 Config 字段会让 print/json 永久卡在 ack | 已合入 §3.1 / 验收 9 |
| 2 | 设计+红队（互证） | 坏功能 | 读数只看上一请求 usage，漏掉刚 append 的工具结果；`at_tokens` 不按窗口封顶，小窗口永不触发 | 已合入 §3.2 / 验收 2、3 |
| 3 | 设计+红队（互证） | 坏功能 | 防风暴数成功不数尝试，失败会每轮重付 ~400k 摘要；摘要无超时 | 已合入 §3.3、§3.6 / 验收 5、6 |
| 4 | 设计+红队（互证） | 坏功能 | ack 等待中取消时「历史不变」无法保证 | 已合入 §3.5 / 验收 4（改为要么完整、要么原样） |
| 5 | 设计+红队（互证） | 坏功能 | 切入点含糊：落在 `commitInjected` 之后会吞掉回合内注入的用户消息；尾巴靠向后扫描不可靠 | 已合入 §2、§3.3、§3.4 / 验收 10 |
| 6 | 设计+红队（互证） | 坏功能 | 续跑消息未在 `machineuser` 登记，会被回放 / 蒸馏 / 标题当成人话 | 已合入 §3.4 / 验收 11 |
| 7 | 设计 | 坏功能 | 尾巴必须整条拷贝，保留 `ReasoningContent`，否则 DeepSeek 400 | 已合入 §2、§3.4 / 验收 10 |
| 8 | 红队 | 坏功能 | 压缩丢掉已批准 plan 的步骤表 | 已合入 §3.4 / D6 / 验收 10 |
| 9 | 红队 | 坏功能 | 主循环无溢出兜底 | 已合入 §3.7 / 验收 12 |
| 10 | 红队 | 坏功能 | §1 动机与事故数据不符，验收全绿也达不成「省掉继续」 | 已合入 §1 / D0 / 验收 16(b) |
| 11 | 红队 | 不阻塞 | 续跑未携带本回合原请求 | 已合入 §3.4 |
| 12 | 设计 | 不阻塞 | D3 与「逐字节不变」口径冲突，且未入任务和验收 | 已合入 §2 / D3 / 验收 15 |
| 13 | 设计 | 不阻塞 | PreCompact hook 应在摘要之前触发 | 已合入 §3.5 / 验收 13 |
| 14 | 设计 | 不阻塞 | 压缩后 ctx 仪表到下个 `TurnEnd` 前一直显示旧值 | 已合入 §3.5 / 验收 13 |

第 2 轮（2026-12-17）：修复验证员（全新只读子代理）只查合入本身。0 条打得穿，3 条坏功能，5 条不阻塞，全部合入；方案文件没被改动（shasum 与留底一致）。

| # | 来源 | 严重度 | 问题 | 状态 |
|---|---|---|---|---|
| 15 | 验证员 | 坏功能 | 按文件判定的 guard 抓不到回归：`mainCfg`、`runACP`、消费循环同在 `main.go` | 已合入 §3.1 / 验收 9（改用 `go/ast` 按函数判定 + `armMidTurnCompact` helper） |
| 16 | 验证员 | 坏功能 | 窗口封顶对未知模型按 128k 回落值误触发；`eff ≤ 0` 时每轮都触发 | 已合入 §3.2 / 验收 3（仅 `budget.Known` 时封顶，`eff ≤ 0` 视为关） |
| 17 | 验证员 | 坏功能 | 溢出兜底用的 `TailFrom` 跨迭代且压缩后会失效，可能 panic 或以孤立 tool 消息开头 | 已合入 §2、§3.7 / 验收 10（改写规则写死 + 失效场景测试） |
| 18 | 验证员 | 不阻塞 | `TailFrom` 记录点含糊 | 已合入 §2（`appendMessage(assistant)` 之前） |
| 19 | 验证员 | 不阻塞 | plan 携带与尾巴可能重复 `tool_call_id` | 已合入 §3.4 / 验收 10（只从 `history[:TailFrom]` 携带） |
| 20 | 验证员 | 不阻塞 | live 保存失败时 Ack(err) 会与已发生的 Reset 不符 | 已合入 §3.5 / 验收 8 |
| 21 | 验证员 | 不阻塞 | ACP lane 调不到未导出的 `estimateTokens` | 已合入 §3.3（`CompactEnd.Estimate` 由 agent 算） |
| 22 | 验证员 | 不阻塞 | machineuser 测试位置不存在、缺 `pkg/agent` 再导出 | 已合入步骤 1 |
| 23 | 验证员 | 不阻塞 | 「原请求」漏掉本回合注入的人类消息 | 已合入 §3.3 / 验收 10 |
| 24 | 验证员 | 不阻塞 | 溢出判定只看子串，误判代价变成有损压缩 | 已合入 §3.7 / 验收 12（加状态码条件，新 helper） |
| 25 | 验证员 | 不阻塞 | setter 重读配置 | 已合入 §3.1（用 `acpOptions.autoCompactAt`） |

第 3 轮（2026-12-17）：修复验证员（全新只读）只查 #15–#25 的合入。#15、16、18–22、24、25 确认已解决；#17、#23 只解决了一部分，#24 有一半不成立，相应补出下表 4 条。**已到 triage-review 三轮上限，本轮合入未再验证**：实施第 1 步先由实施者对照代码复核 §2 的 `tailFrom` 规则与 §3.7 的类型化错误。

| # | 来源 | 严重度 | 问题 | 状态 |
|---|---|---|---|---|
| 26 | 验证员 | 坏功能 | `tailFrom` 改写公式在空 SystemPrompt 时差一，且 agent 不知道携带了几条 | 已合入 §2 / 验收 10（改为按 `tailLen` 相对末尾改写，初值 −1），未再验 |
| 27 | 验证员 | 坏功能 | 二线 provider 没有可识别的状态码错误，溢出兜底对小窗口模型（全在二线）失效 | 已合入 §3.7 / 步骤 2 / 验收 12 / D7，未再验 |
| 28 | 验证员 | 不阻塞 | `commitInjected` 只返回 bool，拼不出 `Request` | 已合入步骤 2，未再验 |
| 29 | 验证员 | 不阻塞 | helper 是 `b` 的方法，条件却写成 `o.autoCompactAt` | 已合入 §3.1 / 步骤 3 |

**第 5 关代码评审（2026-12-18，独立子代理只读，5 条，全部已修）**

| # | 严重度 | 问题 | 处置 |
|---|---|---|---|
| 30 | 打得穿 | ack 等待听 `ctx.Done`：取消后循环与 lane 的 `Reset` 竞争（`-race` 复现），已完成的压缩被报成失败，期间 commit 的注入被 Reset 抹掉 | ack 无条件等；`TestMidTurn_CancelDuringCommitWaitsForAck` |
| 31 | 坏功能 | `StateCallIndices` 按全局 id 集匹配，Gemini 每轮从 `gemini_0` 编号 → plan 携带几乎复制所有工具轮 | 改为按位置找最近的调用方；`TestMidTurnCarry_RepeatingCallIDs` |
| 32 | 坏功能 | 续跑消息只引原始 userText：本 Prompt 的图片/文档与 hook 改写后的文本被丢 | `CompactCommit.Images/Files`，Request 用改写后文本；`TestMidTurn_ContinuationKeepsAttachmentsAndHookText` |
| 33 | 不阻塞 | 取消后 lane 仍触发 hook、发「会继续」/「失败继续」提示 | lane 查 ctx 后静默；`TestACPMidTurn_CancelDuringSummary` 断言 |
| 34 | 不阻塞 | 413 正文常无溢出措辞，兜底几乎不触发 | 413 单独成立；`TestMidTurn_Overflow413WithoutOverflowWords` |
| 35 | 坏功能 | （修复验证员）#34 引入误判：附件字节导致的 413 也会压掉整段历史，续跑带回附件后再 413 | 无溢出措辞的 413 需历史估算 ≥ 阈值一半；`TestMidTurn_Bare413OnSmallHistoryDoesNotCompact` |

**交付盲审（Web Gemini，2026-12-18）逐条核实**

| # | 结论 | 问题 | 处置 / 依据 |
|---|---|---|---|
| 36 | 已核实·阻断 | plan 携带放在续跑 user 消息之后，旧工具调用落进当前回合；无推理的旧调用在 thinking 模式下 400 | 真实 API 实测：同一条无推理工具调用在最后一条 user 之前 200、之后 400。携带移到摘要 user 与 ack 之间（§3.4），续跑措辞同步；布局测试已改 |
| 37 | 已核实·不阻塞 | hook 执行期间被取消，仍发「会继续」提示 | `startMidTurnCompact` hook 后再查 ctx |
| 38 | 已证伪 | 回写 `b.sess` 时会话可能被置空或替换 | 指针从不重赋值；load/切换在回合闸内，运行中的 Prompt 持闸（`main.go` LoadSession 注释、`*b.sess = *st.sess`）；`maybeAutoCompact` 同模式 |
| 39 | 已证伪 | `midTurnThreshold` 无锁读 `a.cfg.Model` 会竞态 | `Model()` 本身同样无锁读；写只在回合间或循环自身 goroutine；循环里另有 18 处同样读法 |
| 40 | 已证伪 / 已知 | `batchEnd` 只吃一条工具图片；compatible 不走类型化错误；消费循环不排空 | 每批至多一条图片（`agent.go` `*img`）；compatible 包装 openai.Client；消费循环是 `for range` 无提前退出。另：`justCompacted` 跨纯文本轮不清零会让该窗口内的溢出直接报错（偏保守，不丢历史），记为已知限制 |

修复验证员（2026-12-18，全新子代理只读）：#30–33 确认正确（#31 用 20 万条随机 transcript 模糊测试，含 Gemini 式重复 id，plan 状态 0 不一致）；#34 抓出 #35，已修。另补 lane 失败提示前写 stderr 原因。

确认无问题的面：等待期间无锁/无死锁；`tailFrom` 在注入、guidance、auto-continue、溢出重试、空系统提示下均正确；消息序列合法、无重复 call id、推理内容保留；落盘顺序与两种保存失败；未开启的 lane 无新事件、请求字节不变；guard 覆盖。

两方确认无问题的点：等 ack 期间不持 `a.mu`，无死锁；`QueueUserMessage` 只碰注入队列；ACP 不累加会话头计数，`InPlace` 清零无害；二线 provider 的消息交替合法；子代理自建 config；`MaxTurns` / `lastBrief` / hook 计数不受影响；`saveTurn` 先于压缩的顺序成立；`StripReasoningContent` 保留带工具调用的 assistant 的推理。
