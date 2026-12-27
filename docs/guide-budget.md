# seek Context Budget — 上下文窗口预算 / Context window budget

seek 内置了**上下文窗口预算系统**，在你接近模型限制时提前给出警告——避免"写到一半突然报 token 超限"的中断。

> seek has a built-in context budget system that warns you before hitting model context limits — preventing mid-turn token overflow.

---

## 1. 模型上下文限制 / Context limits

seek 维护了一份各模型的上下文窗口大小硬编码表（来源：各厂商文档）。未知模型使用 128K 的安全默认值。

| 模型 | 上下文窗口 |
|------|-----------|
| `deepseek-flash` | 1,000,000 |
| 旧名（`deepseek-v4-*`，已退役） | 128,000（按未知模型的保守默认值） |
| `claude-3-5-sonnet-20241022` | 200,000 |
| `claude-sonnet-4-20250514` | 200,000 |
| `gpt-4o` | 128,000 |
| `gpt-4o-mini` | 128,000 |
| `gemini-2.0-flash` | 1,000,000 |
| `gemini-1.5-pro` | 2,000,000 |
| 未知模型 | 128,000（保守默认值） |

> 表格是硬编码的，**不自动探测**。vendor 发布新限制时手动更新——过时的表安全地少报容量（fallback 到保守值），比运行时探测引入的 OSC-11 / TTY 问题要好。

### 1.1 单次补全上限 / Completion cap per call

第二张模型键表：每个模型**单次调用最多能输出多少 token**。它不是给状态栏看的，而是给**请求参数**用的——`max_tokens` 送超过模型自身上限就是硬 400。

| 模型 | 单次补全上限 |
|------|-------------|
| `deepseek-flash` / `deepseek-v4.1-flash` / `deepseek-v4-pro` | 384,000 |
| `claude-sonnet-4-20250514` | 64,000 |
| `claude-3-5-sonnet-20241022` | 8,192 |
| `gpt-4o` / `gpt-4o-mini` | 16,384 |
| `gemini-2.0-flash` / `gemini-1.5-pro` | 8,192 |
| `claude-haiku-5.5` | 64,000 |
| 其它模型 | 未知 = 不钳制 |

规则（`pkg/agent.turnMaxTokens`）：

- **推导出来的**预算会被钳到这张表。默认 16k；`/effort max` 抬到 64k——但 gpt-4o 只收 16k、gemini 只收 8k，不钳制就是第一轮 400。我们自己编的数字不能把请求打挂。
- **显式 `--max-tokens` 不钳制**。表可能过时（这张表和上下文表同一纪律：过时只许少报），静默削掉用户明确给的数字会把"表过期"伪装成"神秘截断"；照发则拿到厂商自己那句清晰的 "max_tokens too large"。
- **未知模型不钳制**（`budget.OutputLimit` 返回 `ok=false`，不是 0——把未知当 0 会把每个请求打成零输出）。
- OpenCode / OpenDesign 车道的目录里带 `limit.output` 的，运行时覆盖这张表（`internal/opencatalog` 的既有安装通道）。

### 1.2 effort 与 temperature 的启动旗标 / `--effort` and `--temperature`

`/effort` 只是 TUI 斜杠命令，`-p` 车道此前**无处可设**——于是每个批处理进程（含判读车道）都在用最深推理等级跑一行分类。2026-11-24 实测：同一判据同一样本，低 effort 输出 ~150 tok、max ~600 tok，**3.2×** 差（`docs/notes/2026-11-24-judge-format-baseline.md` §4）。两个旗标把选择权交回调用方：

| 旗标 | 取值 | 语义 |
|---|---|---|
| `--effort` | `off` \| `low` \| `high` \| `max`（别名 `none`，同 TUI `/effort`） | **缺省 = `max`**（历史行为不变）。`off` 等同 `reasoning_effort` 键不出现在请求体（模型自己的默认），并把推导上限落回 16k；`low` 是 DeepSeek 官方档位里最便宜的**推理**档（`medium` 是 `high` 的兼容别名，seek 不接受），一次判读要的就是它；`high`/`max` 与 TUI `/effort` 同义 |
| `--temperature` | `0..2` | **缺省 = 不发这个键**（厂商默认，字节与改动前完全相同 → 前缀缓存照常命中）。显式 `0` 是判读车道要的确定性钉；`2` 在 Anthropic（只收 0..1）上由厂商自己 400，seek 不静默钳 |

三条刻意的取舍：

- **`nil` 与 `0` 是两个不同的线上状态**，所以字段是 `*float64` 而不是 `float64`：普通 float 配 `omitempty` 会把「显式 0」吃成「没设」，正是判读车道最需要的那个值。
- **`off` 走 `flag.Visit` 判定，不靠默认值**：`--effort off` 与「没传」解析出来都是空串，只有 flag 包知道用户到底敲了哪个。同一个 visited 表让它和 `--resume` 的继承关系变成「显式旗标赢」，与 `--model`/`--yolo`/`--plan` 一致。**但显式传空值（`--effort ""` / `--effort=`）仍算「没传」**——同 `-tools ""` 的 EmptyEqualsAbsent 口径，脚本插值一个可能没设的变量不该把默认从 max 悄悄掉到 16k。
- **坏值 exit 2，且在任何 provider 握手之前**：`--effort turbo` / `--temperature 3` 属用法错误（同 `-tools` 未知名的通道），不烧一次 API 调用。

子代理继承 `--temperature`（启动期定值，不像 `/effort` 会被中途改写）；`--effort` 经既有的 `getEffort` 闭包继承。

**持久化的不对称是刻意的**：`effort` 进会话头（`session.Effort`），因为 `/effort` 会中途改写它、`--resume` 必须还原；`temperature` **不**进会话头，它与 `--max-tokens` 同族——启动期的请求参数，不是可被 slash 命令改写的会话状态。判读车道跑 `--no-save`，本来也无头可写。

---

## 2. 预算警告 / Budget warnings

当上下文使用量接近模型限制时，TUI 状态栏会显示警告：

- **琥珀色（amber）**——使用量超过 60%（`WarnFraction = 0.60`）
- **红色 + `/compact soon` 提示**——使用量超过 75%（`CriticalFraction = 0.75`）

> Warning thresholds are hard-coded in `internal/budget/budget.go` (`WarnFraction = 0.60`, `CriticalFraction = 0.75`). They were lowered from the former 0.80/0.95 so the `/compact` nudge fires early enough to be actionable — with a 1 M-token model, 95% would be 950 K tokens, by which point the summary call itself is expensive. No picker is shown; no conversation is interrupted. Budget is recalculated at the start of each new turn.

警告阈值是固定的（硬编码），不会弹出 picker 或打断对话。预算仅在**每个新回合开始时**重新计算。

---

## 2.5 自动压缩 / Auto-compact

到点自动执行 `/compact`（同一套 fork-snapshot 语义：压缩前的完整历史留在磁盘上，新会话带着摘要继续；ACP 例外，见下表——会话 id 在客户端手里，所以原地压缩、归档换新 id）。**默认关**——自动改写对话历史属于行为变更，所以必须显式开启。

**四条车道各自在哪儿判定**（这是行为表，不是承诺清单）：

| 车道 | 判定点 | 行为 |
|---|---|---|
| 交互式 TUI | 回合结束、真的空闲时 | 触发即压缩。排队消息 / 待发 steer / `/goal` 循环中 / Esc 取消的回合都不判，交给下一回合 |
| `-p`（print） | 进程收尾（答案已输出、最后一回合已定稿） | 触发即压缩：写快照 → fork 子会话 → 历史换成摘要对；stderr 一行 `compacted: …` |
| `-json` | 同 print | 同 print，另外 stdout 多一行 `{"type":"compact",…}`，且 `agent_end.session_id` 指向**新子会话**——控制面按这个 id 回绑，所以 web 会话下一条消息就按摘要历史继续 |
| ACP | 回合正常结束、回 `PromptResult` 之前（仍持有回合闸） | **原地压缩**：客户端手里的 `sessionId` 不变，会话继续在摘要对上跑；完整历史另存到一个新 id 的归档会话，当前会话的 `ParentID` 指向它（磁盘形状与分叉子会话相同）。压缩期间客户端看到的仍是「回合进行中」。提示按客户端能力走 `internal/acp/compaction.go`：`clientCapabilities.session.compaction` 为对象时发协议 `compaction_update`（`in_progress` → `completed`/`failed`/`cancelled`，同一 `compactionId`，客户端据此画压缩标记）；未声明的客户端（当前 Paseo）降级成一条**独立可见**的 `agent_message_chunk`（带自己的 `messageId`，不并入答案正文；不再走会被折叠隐藏的 `agent_thought_chunk`）。`session/cancel` 中止摘要、历史不动；出错或取消的回合不判。未生成标题的会话会把压缩前推导出的标题写进头部，免得列表标题跳变 |
| ACP：回合中途 | 每个**工具轮**之后（读数 = 本轮 prompt+completion + 刚追加的工具结果估算）；另有兜底：主请求被窗口以 400/413 拒绝时 | **同样原地压缩，然后在同一回合里接着跑**，客户端不用发「继续」。压缩后的历史 = 摘要对 + 一条机器续跑消息（引用本次请求原文与期间插话）+ 已批准 plan 的状态调用 + 最近一个工具轮原样。提示同走压缩标记通道（能力门控）：`in_progress` 带 `Context reached N tokens mid-task … the turn will continue automatically…`，随后一帧回落的 `usage_update`，`completed` 带 `Context compacted — continuing the task. Full history archived as session <id>.`；未声明能力的客户端看到的是独立可见的 `agent_message_chunk`。防风暴：每次 prompt 最多尝试 2 次、两次至少隔 2 个模型轮、任何一次失败即本 prompt 不再尝试、压缩后首个读数仍超阈值也不再尝试。摘要上限 120s；`session/cancel` 照常中止 |
| TUI / `-p` / `-json`：回合中途 | 同 ACP（agent 主循环在工具轮后判定） | 同样在同一回合里接着跑，不用发「继续」；差别是 **fork 子会话**（与回合尾压缩同形）：完整历史留在父会话（快照），回合在子会话上续跑——TUI 滚动区一行 `compacted mid-turn: snapshot <父> → continuing on <子> …`，print 走 stderr 同句，json 在 stdout 发 `{"type":"compact","trigger":"auto",…}` 且 `agent_end.session_id` 指向子会话。防风暴参数与 ACP 相同；`--no-save` 不武装（无快照可回退） |

`seek serve` 的每轮子进程就是 `seek -p <msg> --json --no-cron-tick`，所以**面板里打开自动压缩对 web 会话是真的生效**（写口把它归在 `live` 组即为此意）。

```json
{
  "auto_compact": { "at_tokens": 350000 }
}
```

两种写法，回答的是两个不同的问题：

| 字段 | 含义 |
|------|------|
| `at_tokens` | **与模型无关**的绝对阈值。`350000` 就是 35 万 token，换车道不跟着变；与 `at_fraction` 同时设置时**它优先** |
| `at_fraction` | 按**当前模型窗口**的比例。`0.35` 在 1M 窗口上就是 35 万；`/model` 换到小窗口模型时触发点跟着下移 |

- 两者都缺省 = 关。低于 1000 token 的值一律按关处理（摘要调用本身比重放那点历史还贵）。
- `at_fraction` **不做上限钳制**：填 `1.5` 只是永远不会触发，不会造成压缩风暴。
- 临时覆盖（一次启动）：`SEEK_AUTO_COMPACT=0.35` / `=350000` / `=off`。带小数点的按比例，纯整数按 token 数，空值或无法解析时沿用配置文件的值。
- 触发时机：TUI 车道在**回合自然结束、且真的空闲**时检查（排队消息、待发送的 steer、`/goal` 循环进行中、以及用户 Esc 取消的回合都不触发——那些状态下已经有另一个回合在路上，它自己的回合结束会再判一次）；print/json 车道在**进程收尾**时检查一次，取消/超时的进程不动历史。两种车道读的都是**本回合的 prompt+completion**（`tracker.Last()`），所以一条 `-resume` 进来的会话要先有一回合真实读数才判。
- 压缩中状态栏的 ctx% 段变成 `! ctx N% — auto-compact`（红），warn 段落在触发点的 80% 处；配置了自动压缩时百分比仍按**模型窗口**算，触发点只决定颜色。这条是 TUI 专有显示。
- 摘要模型回了 200 但内容为空白，按压缩失败处理（四条车道都一样，在任何写盘之前拒绝），不会把对话换成一段空摘要。
- 一次会话里压缩失败不会关闭该功能：TUI 会打印一行错误、下一个回合结束继续按阈值判；print/json 车道打一行 `warning: auto-compact … failed` 到 stderr，退出码不变（答案已经输出，压缩是收尾增值）。
- `--no-save` 下不自动压缩（没有快照就没有退路）；TUI 里手动 `/compact` 仍可用。ACP 车道（c_bhoej5）也受理用户敲的 `/compact` 作为 prompt 前缀：命中即跑与回合尾触发同一条原地压缩（同一 turn gate；不占模型回合，只有一次摘要请求）；`--no-save` 下它同样被拒（无归档可回退），另外「历史 ≤2 条」「已有压缩在跑」「带附件」「轮内到达」也都按可读的拒绝口径回到客户端。
- **回合中途的有效阈值**按窗口封顶：模型窗口已知时取 `min(配置阈值, 窗口 − max_tokens − 4096)`，所以 `at_tokens` 填得比窗口还大也会在撑爆前触发；窗口未知的模型不封顶（未知模型的 128k 只是回落值，按它封顶会让 1M 模型每轮都压），靠 400/413 溢出兜底。TUI、`-p`/`-json` 与 ACP 都做回合中途压缩（2026-12-19 统一）；RPC / goal / 子代理仍只在各自原有判定点。
- ACP 车道是长驻进程，`auto_compact` 配置在 `seek acp` 启动时读一次：改了配置要重启 ACP 进程（客户端重连）才生效；`SEEK_AUTO_COMPACT` 环境变量照常每次判定时重读。ACP 判定读的是本次 prompt 里**最后一个模型回合**的 prompt+completion。

---

## 2.6 回合级安全上限 / Round-level safety bounds

上下文预算（上一节）管的是**单个请求**塞不下；还有一个失控方向是**一个回合里无限转**——模型反复调工具，每轮都重发历史，一圈下来烧掉几百万 token。`pkg/agent` 的 `Config` 有三个回合级上限，`cmd/seek` 把它们接到旗标上：

| 字段 | 旗标 | 默认 | 语义 |
|---|---|---|---|
| `MaxTurns` | `--max-turns <n>` | `200` | 一个 `Prompt()` 回合内的模型 turn 数上限（ACP 车道用 env `SEEK_ACP_MAX_TURNS` 改，flag 到不了 `seek acp`） |
| `MaxTotalTokens` | `--max-total-tokens <n>` | `100M` | 一个 `Prompt()` 回合内**所有 turn 的 usage 累计**上限 |
| `MaxWallClock` | `--max-wall-clock <dur>` | `2h` | 一个 `Prompt()` 回合的墙钟上限（含模型调用与工具执行） |

- **`<= 0` 用默认**（0 是「没设」；旗标校验把负值当用法错误，exit 2）。
- **计划停止，不是错误**：不产生 `error` 事件，`--json` 的 `agent_end.finish_reason` 是 `token_budget` / `wall_clock` / `max_turns`，进程 exit 0；人类 print 车道在 stderr 打一行 `[budget]`，TUI 在回合页脚后加一行提示。
- **在 turn 边界判定**（工具结果已提交、下一次模型调用之前），所以停下来时历史里不会留下没有结果的 `assistant.tool_calls`；最后一轮正好是最终答案、跨线也照常落定。墙钟上限另有一层 deadline 会切断进行中的模型调用。`MaxTurns` 只在**跑满仍未落定最终答案**（每个 turn 都是工具轮或续跑）时记 `max_turns`；最后一轮给出了答案就是模型自己的 finish。mid-turn 压缩不重置 turn 计数（按 `Prompt()` 调用计）。
- 上限默认值远高于正常任务（2026-12 实测 ~1085 会话里 100M 只在约 5 个会话触发），定位是**失控刹车**，不是日常工作预算——调用方想要真预算就显式传值。
- ACP 车道：`_seek_turn_stop` 帧的 `stopReason` 保留 `token_budget` / `wall_clock` / `max_turns`，响应枚举分别落到规范的 `max_tokens` / `cancelled` / `max_turn_requests`（[guide-zed.md](guide-zed.md) §4.1）；`max_turns` 另发一条可见 `agent_message_chunk` 提示（paseo 把 `max_turn_requests` 也显示成完成）。

---

## 3. 如何查看当前使用量

```bash
# TUI 状态栏（右上角）
# 显示当前上下文占比百分比，如：
#   ctx 42%          ← 安全区，显示为低调灰色
#   ⚠ ctx 63%        ← 超过 60%，琥珀色警告
#   ⚠ ctx 77% — /compact soon  ← 超过 75%，红色加粗
#   ⚠ ctx 35% — auto-compact   ← 配了 auto_compact 时，到点变红
#
# The label format is "ctx N%" (integer percent), driven by
# internal/budget.Fraction → internal/tui/statusbar.go:formatBudget.
```

---

## 4. 预算耗尽后的行为

当达到模型上下文限制时：

1. **seek 不会静默截断历史**——截断会破坏前缀缓存
2. 建议使用**会话管理**功能（`/branch` 分叉 / `/compact` 压缩）来缩小上下文；配置了 [`auto_compact`](#25-自动压缩--auto-compact) 则到点自动压
3. 也可以使用 `--resume` 在新会话中继续，旧会话作为参考

参见 [guide-sessions.md](guide-sessions.md) 了解如何管理会话上下文。

---

## 5. 设计要点 / Design notes

- **硬编码优于自动探测**——vendor 文档可能变化，但过时的表安全地少报容量，远好于运行时探测引入的 TTY 类问题
- **没有动态预算分配**——预算系统是**被动的**（仅警告），不由 agent 主动管理
- **预算与 token 计数**——预算基于 LLM API 返回的 token 使用量（`usage` 字段），不是本地估算
