# 在 Zed 里用 seek — ACP 编辑器集成指南 / Using seek inside Zed (ACP)

seek 实现了 **Agent Client Protocol (ACP)**，可作为一个**自定义 agent** 嵌进 [Zed](https://zed.dev)：在 Agent 面板里直接跟 seek 对话，它的工具调用（read / grep / edit / git…）会渲染成 Zed 原生的步骤卡片。

> seek speaks the Agent Client Protocol, so it plugs into Zed as a **custom agent** — chat with seek in Zed's Agent Panel; its tool calls render as native step cards.

> **定位**：这是 **MVP**。握手 + 流式回复 + 工具调用映射 + **session resume** + 审批门 + 模型选择 + **plan 模式（session modes）** + **多会话复用进程** 已跑通（真 Zed 验证 / 真 stdio e2e），但还简陋——多 session 的完善等见 §5 的优化清单（MCP 透传已于 c_oyt6ft 落地，见 §5.5）。设计见 [`docs/prd/archive/feature-acp.md`](./prd/archive/feature-acp.md)。

---

## 1. 前置 / Prerequisites

1. **一个支持 `acp` 的 seek 二进制**。`seek acp` 是较新的命令——老版本没有。自检：

   ```bash
   printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}' \
     | seek acp 2>/dev/null | head -1
   ```

   应打印 `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{...}}}`。
   如果它反而**像在回答这行文字**（把 JSON 当成 prompt 了），说明你的 `seek` 是不带 ACP 的旧版——重新构建/安装：`go build -o /tmp/seek ./cmd/seek && sudo cp /tmp/seek $(which seek)`。

2. **配好 provider / API key**（`~/.seek/config.json`，或 `DEEPSEEK_API_KEY`）。`seek acp` 跑的是完整 agent，跟 TUI 一样需要 key。

3. **知道二进制的绝对路径**：`which seek`。macOS 的 GUI 应用通常**不继承你 shell 的 `PATH`**，所以 Zed 配置里要写**全路径**，不能只写 `seek`。

---

## 2. 配置 / Configure

⚠️ **不在 Extensions、也不在 ACP Registry 里找 seek**——那两个是**已发布 agent**的市场（OpenCode 之类）。seek 是**自定义本地 agent**，只通过 `settings.json` 注册。

打开 Zed 设置（`cmd-,` 或命令面板 → `zed: open settings`），加：

```json
{
  "agent_servers": {
    "seek": {
      "command": "/usr/local/bin/seek",
      "args": ["acp"],
      "env": {}
    }
  }
}
```

把 `command` 换成你 `which seek` 的输出。Zed 的设置是 **JSONC**，尾随逗号、`//` 注释都允许，所以解析不会因为这些挂掉。

---

## 3. 使用 / Use it

seek 出现在 **Agent 面板**里，不在 Extensions：

1. 打开 Agent 面板：右下角状态栏的 assistant 图标，或命令面板 → **`agent: new thread`**。
2. 面板顶部 **`+ New Thread`** 旁边的**下拉箭头**点开 → **External Agents** 区能看到 **seek**（默认有个 `⌘N` 快捷键）。选它。
3. 正常发消息。read/grep/list_dir/git/edit 等会以步骤卡片流式展示，回复逐字流出。

> Open the Agent Panel → the `+ New Thread` dropdown → **External Agents → seek**.

---

## 4. 能做什么 / What works today

真 Zed（1.4.x）端到端验证过：

- ✅ **握手 + 会话**：`initialize` → `session/new`（cwd = 你打开的项目，**生效**：工具相对路径、bash/git 工作目录都锚到它）→ `session/prompt`。协议版本是**真协商**（P1-3）：响应带的是「客户端请求的版本」与「seek 支持的版本」的交集里最高的那个，不是回显——客户端报 2 会拿到 1，降级在响应里申报，seek 侧另在 stderr 记一行（§5）。
- ✅ **图片输入（P1-3）**：Zed 里给 seek 线程附图，seek 收下 ACP 的 image content block（`type:"image"` + base64 `data` + `mimeType`），**视觉模型原生看图**；非视觉模型则该图不发送、行内注一行「当前模型不支持图片输入，用 /model 选一个支持视觉的模型」，回合照常完成。坏 base64 / 非图 mimeType 静默跳过那一块，不崩（§5.4）。
- ✅ **流式回复**：文本逐 chunk 推送；**思考流走 `agent_thought_chunk` 独立通道**（2026-11-19 用户拍板开放，客户端渲染为可折叠思考区——主模型的 CoT 会出现；代价：CoT 会进客户端侧日志）。二级车道（GLM / OpenCode / OpenDesign，openai 兼容适配器）也透传 `reasoning_content` / `reasoning`（卡 c_7caqcj）；session/load 回放已持久化的思考。主车道的思考/工具流 delta 按 160B 或换行合帧（c_dyhkjm：Paseo 按 `(kind,messageId)` 累积 chunk，合帧对画面透明；一 token 一帧曾占出站字节 78%）；工具调用边界、模式变更与回合结束前先冲刷，帧序不变。
- ✅ **工具调用渲染**：`read` / `grep` / `list_dir` / `git` / `edit` / `bash` 等映射成 ACP 的 `tool_call` 卡片，含 in_progress → completed/failed 状态，且走**全协议字段**（2026-11-18）：`name` + `kind`（客户端图标/呈现分类）、`locations`（绝对文件路径 + 行号，客户端 follow-along）、`rawInput`（参数原文，16KB 截断）、`rawOutput`（16KB 截断，**按 kind 包成对象**，卡 c_7caqcj：`bash`/`git`/`monitor` → `{output, exitCode}`，`read`/`list_dir`/`grep` → `{content}`，`webfetch` → `{result}`，失败 → `{error}`；纯字符串会被 Paseo 的详情面板丢掉、卡片只剩命令行）、`content`——只有 `edit` 成功发协议 diff 块，走客户端终端的 bash 发 terminal 块（见下条），文本块不发**平的**那种（平 `{type:"content",text}` 会让 Paseo 的整条 `tool_call_update` 校验失败，见 pitfalls；嵌套的 `{type:"content",content:{…}}` 合法）；视觉模型 `read` 看过的图（read-vision）在收尾之后另发一条 `tool_call_update`，`content` 带 `{"type":"content","content":{"type":"image","data","mimeType"}}`（c_a4k65o），**那份 base64 是显示预算 ≤256KB/帧**（超了复用 imgfit 缩放路径重编，缩不下来降级成嵌套文本块 + `_meta.seek.images`，模型侧的资产库原图不动；c_ibzxbo——这条 wire 按行解析，单行超限客户端整条流报错）。session/load 回放用同一形状。
- ✅ **子代理过程实时可见**（2026-11-26）：同步 subagent 的文字进展与工具步骤（`→ read` / `→ grep` 等）经 `agent_thought_chunk` 流到客户端的可折叠思考区，每行带 `[<sub-sid>]` 前缀以便并发子代理可分辨；最终汇总仍落在 `agent` 工具卡片的 `rawOutput`。**只覆盖同步子代理**——后台子代理的生命周期在父回合之后，结果仍走下一轮的 `<context>` 通知。这是标准 ACP v1 帧，不是 paseo 私有 subagent 卡片（那条通道属于 OMP provider，acp 型 provider 够不到）。
- ✅ **真实编辑工作区**：seek 直接改你打开的项目文件（实测在 `.gitignore` 加了一行成功）。
- ✅ **取消**：Zed 中断一轮 → seek 收到 `session/cancel`，干净停。
- ✅ **终止可观测**（2026-11-21，c_vfgeam）：每轮 `session/prompt` 结束时，seek 在响应帧**之前**发一条结构化终止通知，`stopReason` 十值枚举（九值终态 + `injected` 轮内输入，见 §5.8）+ 可读 detail + 原始 `finishReason`——断流/静默死亡不再无声，见 §4.1。
- ✅ **上下文余量上报（2026-11-21，卡 c_uzlczr）**：每个完成的模型回合通过 `session/update` 发一帧 ACP 的 `usage_update`，客户端据此显示余量条/百分比。字段是**协议自己的**（[RFC/RFD "Session Context Size and Cost"](https://agentclientprotocol.com/rfds/session-usage)）：`used`（当前上下文占用量）+ `size`（该模型窗口大小），余量与百分比由客户端自己算（`size - used` / `used/size`）。seek 额外把 `percent` / `severity` 放在协议预留的 `_meta.seek.ctx` 里，近阈值那一帧再多 `alert` + 一句 `notice`（详见 §5.6）。数字口径与 TUI 状态栏 `formatBudget`、Web 顶栏 ctxmeter **同源**：占用 = **末个回合**的 prompt+completion（累计值会随历史逐轮重发二次膨胀），窗口 = `internal/budget.Limit(model)`，阈值 = `budget.Classify` 的 0.60/0.75。零新数据源、零新表。
- ✅ **bash 走客户端终端（2026-12-04，卡 c_jvz5cu）**：客户端申报 `clientCapabilities.terminal:true` 时，前台的 bash 命令**交给客户端自己的终端**执行（`terminal/create` → `terminal/wait_for_exit` → `terminal/output` → `terminal/release`），卡片里带协议的 `{type:"terminal",terminalId}` 内容块——Paseo/Zed 因此渲染真终端流而不是一段纯文本；退出码/输出仍进模型侧工具结果，且与本地执行**逐字节同形**。命令看到的环境也与本地相同（`env -i` 重建擦除后的清单；平台做不到就回本地——2026-12-06 返工）。不申报 / create 失败（如 -32601）→ 该会话熔断回本地，回合不失败（§5.9）。

---

## 4.1 终止可观测 / Turn termination observability

一轮对话怎么结束的，现在是**协议面上一等公民**，不再是"没消息就是好消息"的猜谜。两层结构：

**① `session/prompt` 响应的 `stopReason`（ACP 规范枚举）**：`end_turn` / `max_tokens` / `max_turn_requests` / `refusal` / `cancelled`。以前 seek 对一切正常路径都答 `end_turn`、把 `finish_reason=length` 断流藏在一个泛型 JSON-RPC 错误里；现在长度断流答 **`max_tokens`**（规范自己的值，Zed 认识），拒答答 `refusal`，轮次上限耗尽答 **`max_turn_requests`**（规范自己的值）。内部错误仍走 JSON-RPC 错误帧（-32000 + detail 文本）——那是规范的错误通道。

**② 终止通知帧 `_seek_turn_stop`（seek 扩展）**：每轮结束、响应帧**之前**，发一条：

```json
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"…","update":{
  "sessionUpdate":"_seek_turn_stop",
  "stopReason":"max_tokens",
  "detail":"agent: response truncated (finish_reason=length, max_tokens=8192) — the answer above is incomplete; say \"continue\" to carry on from here, or start a new conversation if the context is full",
  "finishReason":"length"
}}}
```

`stopReason` 枚举（十值：下面九值是终态，`injected` 是轮内输入，见 §5.8）：

| 值 | 含义 | 典型来源 |
|---|---|---|
| `end_turn` | 正常完成 | `finish_reason=stop`（含空补全自愈占位轮） |
| `max_tokens` | 长度断流 | `finish_reason=length`（DeepSeek/OpenAI 兼容/opencode 车道；Gemini 归一成 length）/ `max_tokens`（Anthropic 原样透传）——**c_qpcdtc 定性的 opencode 断流家族在 ACP 面就此可辨** |
| `refusal` | 模型拒答 | DeepSeek `refusal` / `content_filter` / Anthropic `refusal` |
| `silent_timeout` | 静默超时 | 上游停更、HTTP 5 分钟 deadline 兜底炸出（`context deadline exceeded` / net timeout）；或 driver 侧给回合设的期限先到 |
| `cancelled` | 客户端取消 | `session/cancel` / ctx cancel |
| `internal_error` | 内部错误 | API 报错、流解码失败、**已恢复的 panic**（栈在 detail 里） |
| `token_budget` | 回合累计 token 上限 | `pkg/agent` 的 `MaxTotalTokens`（`--max-total-tokens`，默认 100M）在 turn 边界主动停止；不是错误。响应 `stopReason` 答 `max_tokens`（规范枚举没有预算值） |
| `wall_clock` | 回合墙钟上限 | `pkg/agent` 的 `MaxWallClock`（`--max-wall-clock`，默认 2h）到点切断进行中的调用或在 turn 边界停止；不是错误。响应 `stopReason` 答 `cancelled`（规范枚举没有超时值） |
| `max_turns` | 回合轮次上限 | `pkg/agent` 的 `MaxTurns`（`--max-turns`，默认 200；ACP 车道用 env `SEEK_ACP_MAX_TURNS` 改）跑满仍未落定最终答案——不是错误，响应 `stopReason` 答规范自己的 `max_turn_requests`。**另发一条可见 `agent_message_chunk` 提示**（独立 `messageId`，紧挨终止帧之前）：paseo 把 `max_turn_requests` 也折进 `turn_completed` 且不认 `_seek_turn_stop`，没有这条提示用户只看到「正常结束」 |
| `injected` | 轮内输入被采纳 | 同 session 第二条 `session/prompt` 在回合中到达，文本并入正在跑的那轮；响应是规范自己的 `end_turn`，本帧是唯一判别（§5.8） |

`injected` 与「每轮恰一条帧」不冲突：它所属的那条 `session/prompt` **没有**产生自己的轮次，帧挂在它自己的响应之前，和该轮真正的终止帧是两条请求各一条。

`detail` 永远人类可读；`finishReason` 是原始上游 finish_reason，机读不用解析 prose——paseo/butler 据此秒判死亡形态（c_w3zimi 检测卡的 agent 侧一半）。

**进程死亡判别规则（给无头 driver）**：终止帧**每轮恰一条、永远先于响应帧**。若 `session/prompt` 既无响应也无终止帧（stdin 还开着），唯一解释是 **seek 进程本身死了**（kill -9 / 未捕获的内核级崩溃）——进程死无法自报，帧的缺席就是信号，客户端应在自身超时上直接归因"agent 进程死亡"而非"上游慢"。已知边界：工具/主循环 panic 已在进程内恢复成 `internal_error`；网络层断供由 5 分钟 HTTP 超时兜成 `silent_timeout`。

**兼容性**：`_seek_turn_stop` 用 ACP v2 schema 为实现方扩展保留的下划线前缀命名。v2 客户端把它收进 `Other` 变体；**v1 schema 客户端（当前 Zed）会丢弃未知 tag 的通知并记一行日志**——ndJson 每行独立，丢一条不影响流，Zed 从响应 `stopReason` 拿同一信息（`max_tokens` 它本来就认）。paseo 的 JS 客户端 switch 不命中即忽略，随后按需消费。用 `SEEK_ACP_LOG`（§6）可以直接看到这些帧的原始 JSON。

设计出处：`internal/acp/stopreason.go`（枚举 + 分类器，含 wire-shape 测试）、`cmd/seek` `acpBackend.Prompt`（逐出口发帧 + 分类）、`pkg/agent`（`AgentEnd.Finish` 携带最终 finish_reason；panic 恢复成 ErrorEvent）。

---

## 5. 已知限制 + 后续优化 / Known limits & optimization backlog

这是 MVP，**简陋**，以下是真实的边界与后续可优化项（欢迎按需推进）：

| 项 | 现状 | 后续优化方向 |
|---|---|---|
| **审批门 / approval** | **已修（P0-2）**：非 yolo 的 ACP 车道权限姿态为 `Ask`，危险动作经 `session/request_permission` 弹到客户端原生权限 UI（"允许 seek 运行 X?"），四选项 allow_once / allow_always / reject_once / reject_always；`allow_always` 即 TUI 的「[a] always: \<kind\>」语义（同 Kind 本会话不再问）；`reject_always` 是其镜像（`Policy.SetAlwaysDeny`）：同 Kind 本会话**不再问、直接拒**，工具结果写明「本会话按用户要求拒绝」让模型换路——只替代「会弹窗」的那一问（cwd 内读写、只读 bash 白名单照旧放行），plan 模式与 plan 执行的逐步预批仍先裁决，切 mode / 改姿态即清空。**无应答默认拒**：客户端断线、超时（默认 10 分钟，`SEEK_ACP_PERMISSION_TIMEOUT` 秒数可调）、或无头 driver 回 `-32601`，一律拒绝并照常完成回合——不会卡死。无头无人值守场景仍用 `SEEK_ACP_YOLO=1` 直接放行（§5.1，优先级高于审批门）。 | Zed 客户端面板较旧、暂不渲染权限弹窗的实机验证；`reject_always` 在 TUI 对应 `[d] never`，在网页审批卡对应「总是拒绝」（`--approval-stdin` 的 `"d"`）。 |
| **session resume** | **已修**：`agentCapabilities.loadSession=true`（有持久化时），`session/load` 会读出那份 JSONL transcript、重新锚定 cwd、恢复会话模型车道、把整段历史按 `user_message_chunk` / `agent_message_chunk` / `tool_call(_update)` 回放给客户端，并在回放**之后**才回响应。`session/new` 返回的 `sessionId` 现在是**持久 transcript id**（客户端存下来才能继续；这也是 paseo 存 native session id 的依据）。paseo 据此开启 session.persistence。**cwd 已不存在**（归档 agent 的 worktree 被删）时 load 降级：照常回放历史并返回成功，但该会话不可运行——之后的 `session/prompt` 回 `-32000`「working directory no longer exists」，绝不换目录跑；目录恢复后自动可用。`--no-save` 在 ACP 车道够不到（flag 停在 `acp` 位置参数），所以实际部署里 `loadSession` 恒为 true；无持久化的兜底路径会退回项目名并申报 false。 | **已修**（c_chzxgg，2026-11-21）：initialize 现在同时申报 `sessionCapabilities.list`（schema 形状是对象 `{}`，在场即"支持"，不是布尔；与 loadSession 同一道持久化闸），`session/list` 扫 transcript 存储返回 `{sessions:[{sessionId,cwd,title,updatedAt}]}`——数据源与 `session/load` 同一个 store（列出的 id 必可 load），标题取首条 user message 首行（80 rune 截断，与 serve `/rpc session/list` 同一派生），mtime 是 header 的 UpdatedAt（RFC3339）。空仓答 `sessions:[]`（数组恒在，不是 null）；`cwd` 过滤可选；不分页（单页全量，不回 nextCursor）。**未申报 `sessionCapabilities.delete`**——删 transcript 走 TUI/文件系统，不在协议上开口。会话**关闭**走另一条口子（c_qi3l36，2026-12-25）：申报 `sessionCapabilities.close` 并服务 `session/close`，语义=先存盘再丢内存态（`b.sessions` 删表项；若是 installed 会话，连共享机器一并复位——agent 历史、`b.sess` 槽位原地换成**全新 id 的新会话**、plan、权限工作流、ctx 表、effort、选了但没跑过的模型），transcript 不删不截断、没有新东西就不重写（存盘失败则拒绝关闭），之后 `session/load` 仍可复原；关闭后再 `session/new` 或裸 prompt 都不会复用已关闭的 id、不会覆盖旧 transcript；关闭后再 prompt 该 id 回 `-32000`「was closed」（不静默回落到已装会话）；与在飞 prompt 并发时按既有口径拒 `-32000`。 |
| **会话数** | **已修（P1-2，backlog ③）**：一个 `seek` 进程可同时服务 **N 个会话**——`session/new` 第二次调用**新开一会话**（新的持久 transcript id，首个完成的回合后落盘），不再重锚定已有会话；第一个会话仍延续启动时的 transcript（单会话行为不变）。**per-session 各自独立的是四根轴**：cwd 锚（每次该会话的回合把进程+权限策略锚到它的目录）、权限策略的会话轴（plan 模式 + `[a]` 常许清单 + `reject_always` 常拒清单，各会话互不影响；`session/load` 从干净状态起步——本进程已持有的会话保留它自己的，绝不继承当时装载的另一会话，c_zovzdr）、历史栈（各写各的 transcript）、模型车道（一个会话换模型不动另一个）。实现是**回合级时间复用**：agent/工具注册表/进程 cwd 是一台共享机器，跨会话的回合在 turn 闸上排队串行（两会话并发 prompt 不串扰，但不同时跑）；`session/set_config_option` / `set_mode` / `session/load` 的「回合间才受理」窗口相应变为「任一会话无回合在跑时」。**前提：多会话只在同一项目目录内成立**——系统提示、memory、skills、hooks、checkpoint、`mcp.json` 与会话 `mcpServers` 都绑在 `seek acp` 进程的**启动目录**，与会话 cwd 无关；客户端须**每个项目起一个进程、以该项目目录为工作目录**。Paseo 0.20.x 满足（每 agent 一进程，spawn cwd = agent cwd；其 model 探针在 `/` 起但从不 prompt）。会话 cwd 与启动目录（`EvalSymlinks` 后）不同时，`session/new`/`session/load` 在 stderr 打一次 `acp: WARNING session cwd … differs from process start dir …`。ACP v1 无 session/delete：会话内存态由 `session/close` 释放，未关闭的随进程存亡。 | 并行回合（每会话独立 agent+注册表）需要把 1700 行启动接线按会话重建，收益是跨会话真并发——当前回合串行对 Zed/paseo 的人机节奏无感，若出现跨会话长回合互等的真实场景再立卡。 |
| **slash 命令** | **已修（P2，backlog ④）**：`/plan` 经 **session mode 通道**协议化——`session/new`/`session/load` 回 `modes` 能力（`currentModeId` + `availableModes: [default, plan]`），客户端用 `session/set_mode` 切换，成功后 `current_mode_update` 通知先于 `{}` 响应（§5.3）。**已装 skill 经 `available_commands_update` 申报为命令**（c_zbxkgu，`/<skill> [任务]` = TUI 的 `/skill use`，§5.3）。**`/compact` 作为 prompt 前缀由车道受理**（c_bhoej5，§5.3）。**其余 slash 维持 TUI-only**（选型理由逐条列在 §5.3）。模型 / effort 走 configOptions（§5.2）。 | plan 态 propose 的审批经 elicitation 表单（或 request_permission 兜底）完成，批准即进 plan-execute（c_ai7m6p，§5.3）。 |
| **capabilities** | **已修（P1-3）**：`initialize` 申报 `promptCapabilities.image=true` + `agentCapabilities.loadSession`（按持久化能力申报），并做**真正的版本协商**——响应带「客户端请求 ∩ seek 支持」里的最高版（现状只有 1），请求更高版则降级申报（响应即申报，stderr 另记一行 `acp: initialize negotiated requested=N answered=1 (downgrade)`）。**c_u2urne**：另申报 `embeddedContext=true`，`resource_link`（规范基线，本就不该丢）与 `resource` 块均已处理（§5.4）。**读侧**：`initialize` 现在也解 `clientCapabilities`，只读 `elicitation.form`——它决定 ask_user 走表单还是走 `session/request_permission` fallback（§5.7）。 | audio 未申报（收到即行内注明）。 |
| **per-session cwd** | **已修**：`session/new` 的 `cwd` 生效——进程与权限策略一起切到该目录（Zed 传的就是启动目录，行为不变）。多会话下（P1-2）cwd 是**会话轴**：每个会话的回合把两半锚（进程 chdir + policy reanchor）切到自己的目录，回合间不漂移（见 §5 会话数行）。 | — |
| **轮内输入 / mid-turn input** | **已修（c_c26s26 / c_n3hdal）**：同 session 的回合中再发一条 `session/prompt`，seek 不再吞掉也不再必须打断——文本并入正在跑的那一轮，落在**下一个推理边界**（工具批结果提交之后、下一次 LLM 调用之前），与 TUI 的 `/steer` 是同一条边界。wire 形状：响应是规范自己的 `end_turn` + 一条 `_seek_turn_stop{stopReason:"injected"}` 扩展帧；跨会话 / 图片 / 文档引用 / 空文本 / `/compact` / cap 超限显式拒绝（`-32000`，绝不排队静默）。详见 §5.8。**与 TUI `/steer` 的差别**：`/steer` 在两段式（先注入、被拒才打断本轮并重发）；ACP 只有注入这一段，被拒时给客户端 `-32000` 让**客户端自己**决定等还是 cancel——「打断并重发」在 ACP 不成立，`session/cancel` 是客户端的动词，不是 agent 的。 | — |
| **MCP 透传** | **已修**：`session/new`（以及 `session/load`）的 `mcpServers` 现在生效——stdio 条目按声明起子进程、http 条目走 Streamable HTTP（c_fiy3hm；paseo 自带的 `paseo` 控制面 server 就是 http），都接进 seek 的 MCP 客户端栈（与 `~/.seek/mcp.json` 同一套 `pkg/mcp` 传输 + 握手 + `tools/list`），工具以 **`mcp__<server>__<tool>`** 进会话工具面（三段式，与 mcp.json 的 `<server>__<tool>` 可区分）；会话结束（stdin EOF / 进程退出）即断连回收子进程。sse/acp 变体跳过并在 stderr 说原因，**不**让 `session/new` 失败。不带 `mcpServers` 时零变化（见 §5.5）。 | 多 session 各自一套 roster（现多会话已落地但 roster 仍进程级共享，声明变化只告警不热换）。 |

### 5.1 无头权限开关 `SEEK_ACP_YOLO` / Headless permission switch

`seek acp` 以 `os.Args[1]=="acp"` 短路启动，而 `flag.Parse` 在第一个位置参数处就停止——**一个命令行 flag 都不消费**，`--yolo` 根本表达不到这条路。默认姿态（P0-2 起）是 `Ask`：危险动作经 `session/request_permission` 交给客户端（§5 审批行），**没有应答就拒**——交互场景（Zed）弹原生权限 UI；**无头场景**（paseo / ACP driver 派单，没有人回答）每个 bash 都等满超时才拒，效率极差。无头无人值守车道应该用下面的开关直接放行。

开关：给 ACP 进程注入环境变量（真值：`1`/`true`/`yes`/`on`，大小写不敏感；其它值一律视为关）：

```json
"env": { "SEEK_ACP_YOLO": "1" }
```

seek 在 ACP 车道**初始化时**就以 `PrefYolo` 起栈（不是事后翻转——系统提示词里的 Mode 标签和权限门必须一致），bash / cwd 外写全部放行，与 `--yolo` 同姿态。先例：`seek goal run`、autopilot 的"无人值守 → yolo"。

yolo 放开的只是本机操作：bash / cwd 外写全放行。**远程变更的拦截面已按车道配置化（c_wi7hzl，未发布版本）**——ACP 车道**默认不再挂 no-remote 守卫**（人就在编辑器里，push 往往是用户当场的下一步；此前它和 goal/autopilot 共用一张写死的表，导致用户明说要 push 也被拒）。goal / autopilot 车道照旧默认拦（无人值守只产本地 commit）。想让 ACP 车道恢复旧行为：

```json
// ~/.seek/config.json
"remote_guard": { "lanes": { "acp": true } }
```

一次性覆盖用 `SEEK_REMOTE_GUARD=acp=on`（env > config > 默认）。守卫仍是 best-effort 字符串匹配、不是安全边界；完整字段（`lanes` / `append` 追加自定义正则）见 [guide-config.md](guide-config.md) 「No-remote 守卫」。

> ⚠️ **仅受信本机 headless 场景使用**（paseo provider 的 `env` 块就是典型用法）。`PrefYolo` 放开的是本机 bash 与写文件；env 会被原样继承给子进程，不要在不受信、共享或远程可达的环境里设置。默认关（unset = `Ask` 审批门，见 §5 审批行）；只在 `seek acp` 车道生效——shell 里残留的 `SEEK_ACP_YOLO` 对 TUI / print 模式**无**影响。

审批门超时（可选）：`SEEK_ACP_PERMISSION_TIMEOUT=<秒>`（默认 600）。一个权限请求等不到应答时，到点默认拒并继续回合——既防「客户端活着但永不回答」的挂死，也方便无头车道把等待压到几秒。`SEEK_ACP_YOLO=1` 时整个审批门不安装，此变量无效。

设计出处：[`docs/prd/archive/feature-paseo-provider.md`](./prd/archive/feature-paseo-provider.md) §3.3（缺口 D-2）。

### 5.2 模型选择 / Model selection（configOptions + env 钉定）

`session/new` 现在会返回 `configOptions`（一个 `id:"model"` 的 select 型下拉）：凡 key 可解析的 provider（deepseek / anthropic / openai / gemini / glm / opencode / opendesign）各带自己的型号入列。**ACP 客户端（paseo）据此渲染模型下拉**；选择后客户端发 `session/set_config_option`，seek 在**回合之间**把整条车道（provider 客户端 + model）一次换掉——下一个 `session/prompt` 就用新模型。Zed 侧暂不渲染 configOptions 下拉（其 ACP 面较旧），但换挡机制对任何实现了该协议的客户端一致。

限制（都刻意的）：

- **回合中切换会被拒**（`-32000`，"switch models between turns"）——换挡是回合间操作，中途换会与正在跑的回合竞争。
- **启动型号不在 curated 清单时不出下拉**（如 freeform `SEEK_ACP_MODEL=deepseek-v4-pro`）：下拉的 current 必须在自己列出的选项里，否则 UI 在撒谎。
- **subagent 车道与 memory 不跟车**：它们按启动时的路由各走各的 key（deepseek 缺 key 时才落 glm），主会话切 glm 不影响它们。
- **TUI `-resume` 一张 ACP 会话**：会话记录的是裸型号名（如 `glm-5.3`），TUI 按现有 key 自动探测 provider——本机有 DeepSeek key 时会拿 deepseek 客户端配 glm 型号名，首轮报错。显式 `seek -resume <id> --provider glm` 即可。

**env 钉定**（启动车道，flags 够不到这条路——同 §5.1 的理由）：

```json
"env": { "SEEK_ACP_PROVIDER": "glm", "SEEK_ACP_MODEL": "glm-5.3" }
```

两个都可选、可单用；`SEEK_ACP_PROVIDER` 同时压掉首启向导（无头进程不该进交互式贴 key 提示）。只影响 `seek acp` 车道，shell 里残留的值对 TUI / print 模式无影响。paseo 侧典型用法：复制一个 provider 条目（如 `seek-glm`）写上 env，同一台机器 DeepSeek / GLM 两条入口并存——与 zcode 桥的 `ZCODE_PROVIDER`/`ZCODE_MODEL` 钉法同款。

**模型 × 车道一致性闸**（2026-11-25，c_dxrjjl）：只钉 `SEEK_ACP_MODEL` 而不钉 provider 时，车道由 auto-detect 决定，而宿主传下来的可能是一条网关 wire id（如 `deepseek-v4.1-flash-eco`）。启动前会过 `internal/modelcap.LaneOf`：若该 id 只属于某条订阅网关车道（opencode / opendesign）而生效车道不是它，进程**启动即报错**并点名该钉哪条：

```
acp startup: model "deepseek-v4.1-flash-eco" belongs to lane "opendesign" (OpenDesign 网关)
but this session would start on lane "deepseek" — set SEEK_ACP_PROVIDER=opendesign (plus OPENDESIGN_API_KEY) …
```

这是刻意的：错配 id 打到官方 DeepSeek 会回 `invalid_request_error: The supported API model names are deepseek-flash, deepseek-v4-pro`，那个错误出现在对话中段，模型与用户都无从修正。闸门**放行**的情形——同一 id 另一条订阅车道也收录（两条网关共享 deepseek-v4.1-flash / deepseek-v4-pro / kimi-k2.7-code 等，判据是 `modelcap.Serves`，共享 id 走哪条车道都对）、`LaneOf` 判不出的自定义 id（`--provider=compatible` 自建端点）、以及与 provider 同厂前缀的第一梯队 id（`glm-5.3-flash` 之于 GLM）——它不猜别人的命名空间。

**思考强度 effort**（c_zbxkgu）：请求线接受 `reasoning_effort` 的车道会话在 `configOptions` 里多一个 `id:"effort"`、`category:"thought_level"` 的 select（Paseo 的 thinking 选择器认的就是这个 category），取值 `off` / `high` / `max`（与 TUI `/effort` 同一套；`low` 仍只在 CLI `--effort`）。当前有三条：一级 DeepSeek 车道、**OpenDesign 车道**（实测 2027-01-01：菜单内全部模型带工具与工具调用历史，low/medium/high/max 均 200，未知值 400）与 **OpenCode Go 车道**（其网关逐字接受 `reasoning_effort`，实测 2026-12-20：off/low/high/max 在池内模型上均 200 + reasoning_content；`pkg/llm/provider/openai` 客户端在该车道按构造点 opt-in 转发 `ChatRequest.ReasoningEffort`）。`session/set_config_option {configId:"effort"}` 同换模型的规矩：**回合间才受理**、按会话生效（A 改了不动 B，新开会话从默认值起步）、响应回完整 configOptions、未知值 `-32000`。默认值 = 进程默认 `max`，宿主可用 env `SEEK_ACP_EFFORT=off|high|max` 改（flag 够不到这条车道）。持久化进 transcript 头，`session/load` 恢复；头里为空（本卡前的 ACP 会话都是空的，实际跑的是 max）按进程默认读，不当 `off`。

- **前缀缓存**：effort 只改请求**参数**（`reasoning_effort` / `thinking` / 派生的 `max_tokens`），messages / system / tools 字节不动，历史不改写（单测 + e2e 逐字节钉）。`off` ↔ 思考档切换会翻 `thinking` 开关，服务端缓存是否因此失配未实测。
- **只在有 reasoning 参数的车道出现**（DeepSeek、OpenCode Go、OpenDesign）：其余二级车道（GLM / Anthropic …）的适配器丢掉 effort、请求没有 reasoning 参数，effort 只会挪一下完成上限——给一个不起作用的「思考强度」下拉是误导，所以隐藏、强行设置回 `-32000`；这些车道的模型行另带 `_meta.supportsReasoningEffort:false`，Paseo 据此不给它们显示思考选择器。换车道时选项随响应出现/消失，值保留。
- `DEEPSEEK_BASE_URL`（或 `providers.deepseek.base_url`）可把一级车道指向中继；e2e 靠它接 httptest。

**上下文长度 context**（`acp_context.go`）：`configOptions` 里另有一个 `id:"context"`、`category:"context"` 的 select（**所有车道**都有——这是客户端侧预算，不是模型能力），取值 `default`（模型自身窗口）/ `300k`（300 000 tokens）。Paseo 插件线路的 ACP 适配器把非 model/thought_level/mode 的 select 归入 composer 的 `controls`（`settings`），所以它在插件线路里可见；`extends:"acp"` 的通用线路只渲染 model/mode/thought_level/auto_accept，看不到它。语义：DeepSeek API 没有 context-length 参数，所以 **请求字节完全不变**（前缀缓存安全，单测钉死）；封顶的是本会话的 **有效窗口 = min(budget.Limit(model), 封顶)**——`usage_update` 的 `size`/percent/severity 按它算，auto-compact 触发点钳到 `min(配置值, 封顶)`（本机 `auto_compact.at_tokens = 350000` → 300k 会话在 300k 触发；auto-compact 关着就仍不压）。`session/set_config_option {configId:"context"}` 回合间受理、按会话、回完整 configOptions、未知值 `-32000`。默认值 = env `SEEK_ACP_CONTEXT=default|300k`（否则 `default`）。持久化进 transcript 头 `context_budget`（additive，schema 仍 3），`session/load` 恢复；头里为空（旧会话）按进程默认读；显式选 `default` 会写 `"default"`，不被进程默认 300k 覆盖。

wire 形状与参照实现出处：[`docs/prd/archive/feature-paseo-provider.md`](./prd/archive/feature-paseo-provider.md) §3.4（C 落地记录）。

### 5.3 会话模式 / Session modes（/plan 的协议通道，P2）

`/plan` 不再是 TUI 专属：plan 模式经 ACP 规范自己的 **session modes** 语义暴露（agentclientprotocol.com/protocol/session-modes）——不是自创扩展。

**能力申报**（capability 半边）：`session/new` 与 `session/load` 的结果带 `modes` 字段：

```json
"modes": {
  "currentModeId": "default",
  "availableModes": [
    {"id": "default", "name": "Default", "description": "…"},
    {"id": "plan",    "name": "Plan",    "description": "…"}
  ]
}
```

客户端（paseo / 未来 Zed）据此渲染模式切换器；老客户端把未知字段当普通 JSON 忽略，无副作用。

**切换通道**（mode 半边）：`session/set_mode {sessionId, modeId}`——`modeId` 必须是 `availableModes` 里申报过的。seek 受理后先发一条 `session/update`（`current_mode_update` + 新 `currentModeId`）**再**回 `{}` 响应（响应本身不带 mode 信息，通知就是确认）；未知 mode 回 `-32000` 并点名可用值；**prompt 进行中回 `-32000` 拒绝**（与 §5.2 换模型同规则：模式翻转共享权限工作流状态，回合间才安全——规范允许任意时刻发起，seek 诚实地拒绝并让客户端回合作间重试）。

**语义映射**：`plan` == plan 模式的 analyze 子态（`WorkflowPlanAnalyze`，只读门：write/edit/bash 全拒，拒绝文案指向 propose）；`default` == 退出 plan（`WorkflowNone`）。切换同时更新**下一轮** user message 的 mode 提醒词（prefix-cache 安全，不改系统提示——TUI `/plan` 同款机制）。`plan-execute` 子态（propose 被人工批准后）**不是**第三个 wire mode（协议无法把模式标成「不可选」）：批准时 seek 在 propose 调用内**同步**切到 `WorkflowPlanExecute` + plan-execute 提醒词，再主动发 `current_mode_update(default)`（规范允许 agent 自己切模式）；wire 上读作 `default`，逐步预批准（approve_batch + `plan(start)`）照常生效。adjust → 回 plan（analyze）；cancel → 退出 plan（发 `default`）。**超时 / 关表单 / 断连 / 畸形回答都按 cancel 处理**（与 TUI 的 Esc 同义，模型收到 `[plan: cancelled]`）。批准或取消会清掉本会话的「总是允许 / 总是拒绝」（权限包不变式：任何 workflow 切换都清）。`session/cancel` 中断执行中的步骤会收回预批准。设计：`docs/design/acp-plan-execute.md`。

**测试**：plan 态两态行为差异有真二进制 e2e 钉死（`cmd/seek/acp_mode_e2e_test.go`：plan 态 write 被拒不落盘 + 提醒词在轮内；default 态同一 write 落盘 + 提醒词消失）；propose 四种结局见 `cmd/seek/acp_planexec_e2e_test.go`（批准后 write 落盘 + 模式通知 + 下一轮 plan-execute 提醒词；cancel / adjust / 畸形回答 / request_permission 兜底）。

**`ask_user` / `propose` 在 ACP 车道**（2026-11-27 更新：双路承载）。要点：ACP 车道**永远有人**（编辑器里坐着的那位），所以这条车道总是把 `askPolicy` 点成 `ModeAsk`——问**怎么送到人面前**才分两条路：

- **申报了 `clientCapabilities.elicitation.form` 的客户端**（真 Zed、zcode bridge）→ 走协议的 `elicitation/create` form 模式：一批问句渲染成一张表单，枚举 + 自由文本双字段，多选也是数组字段（2026-12-18 起多选的每行带 per-item `title`，见 §5.7 形状约定）。
- **没申报的客户端**（Paseo 就是——0.21.5 仍不申报，见 §5.7 末「客户端现状」；0.17.4 时代连 `createElicitation` handler 都没有）→ 退到 `session/request_permission`：**每题一个 popup**，选项就是问句自己的 2–4 行（全 `allow_once`）+ 末尾一行 Skip（`reject_once`）。选中的 id 就是答案。

两条路的差别是刻意的，因为 `request_permission` 的语义被权限钉死成单选：多选承载不了（每项拆 yes/no 会被无人值守宿主的 auto-accept 全部静默答 yes——等于伪造用户答案），自由文本也没有承载位。遇到这两种问句，fallback 直接回 `cancelled:true` 并在 stderr 说明，模型据此把问题改写进正文——诚实胜过假答案。完整形状与收尾表见 §5.7。

`print` / `rpc` / `goal` / `benchmark` 这些**真没人**的车道不受影响：`askPolicy` 仍出生 `ModeDisabled`。自 c_agq2v4（工具减法 4/4）起，这些车道**注册表里根本没有** `ask_user` / `propose`——它们的 schema 每请求都要付字节、而调用只会换来一次 `ErrDisabled`，所以整个工具被摘掉（2026-12-09 OpenDesign 三臂消融：slim 臂 55/60 vs 全量 51/60、中位成本 85%）。模型若仍按老习惯调用，拿到的是注册表的 `unknown tool`（带已知工具列表），而不是 `ErrDisabled`；配套地，这些车道的工具描述块、plan 模式提醒、bash plan-analyze 拒绝提示、repeat-guard/guidance 的建议都改成散文口径，不再点名这两个工具——指令指向未挂载的工具等于白买一回合。挂载判定单点在 `cmd/seek/asktools_lane.go`（`mountsAskTools`），TUI 与 ACP 照旧挂载。钉死用例：`cmd/seek/asktools_mount_test.go`（-p 车道 wire 级 tools 数组不含二者 + 提示/提醒都不点名；TUI 经真 pty 仍在；ACP 表单车道仍在；各 lane 纯函数矩阵）+ `cmd/seek/askuser_lane_test.go`（print 车道调用拿 `unknown tool` + ACP fallback 超时 → cancelled）+ `cmd/seek/acp_askuser_e2e_test.go`（申报的走表单、不申报的走 request_permission、decline、超时）+ `cmd/seek/acp_askuser_test.go`（两种弹窗形状与逐题收答案的单元层）。历史背景：2026-11-23 之前 print 车道报 `ErrNoCallback`（"... (programming error)"），模型读到"程序错误"会重试同一个调用——那条文案换成了 `ErrDisabled` 的"rephrase as a plain-text question"，现在连工具一起退役。

**计划 / 命令 / 标题三种只走 wire 的通知**（c_zbxkgu，均不改任何 LLM 请求字节）：

- **`plan`**：propose 被批准、`plan(start|complete|skip)` 每次改动、提案被取消，都发一条整表 `plan` 更新（`entries[{content, priority:"medium", status}]`，客户端整表替换）。`skipped` 协议里没有，映射成 `completed` 并在文字后缀 ` (skipped)`；取消 = `entries:[]`。`session/load` 在历史回放**之后**补一条按 transcript 折叠出的当前计划（与 TUI resume 同一个 fold），同时把进程级 plan 工具按该 transcript 重新播种——多会话切换时也一样，否则后续 `plan()` 会改到别的会话的计划上。Paseo 把它渲染成 todo 列表。
- **`available_commands_update`**：`session/new` / `session/load` **响应之后**发，内容 = 已装 skill（`name` + 描述首行 + `input.hint`）。输入 `/<skill> [任务]` 会被改写成 TUI `/skill use` 提交的同一段文字（`skill.UsePrompt`），模型看不到斜杠；不是已申报 skill 的 `/xxx`（含 `/Users/...` 路径）原样透传。没有 skill 也发空数组——Paseo 收到空批次立刻结束命令等待，不再干等 1.5 s。**唯一的例外是内建动词 `/compact`**：它不进清单（清单只给 skill，免得 picker 里凭空多一行），而是作为 prompt 前缀被车道自己受理——见下文选型。
- **`session_info_update`**：首个落盘回合后发 `title`，派生规则与 `session/list` 相同（生成标题 > 首条 user 首行 80 rune 截断）；之后只在标题变化时重发，`session/load` 后也发一次。不跑 TUI 的 LLM 标题生成（付费旁路调用）。

**①选型：为什么只协议化 /plan、/compact 两个动词，其余维持 TUI-only**：

- `/model` —— 已有协议通道（§5.2 configOptions 下拉 + `session/set_config_option`），不重复造。
- `/yolo` —— 车道姿态，启动期 env `SEEK_ACP_YOLO` 表达（§5.1）。不做会话中翻转：pref 与烤进系统提示的 Mode 标签必须一致（P0-2 的脱钩教训），会话中翻转会把「prompt 说的姿态」和「门实际姿态」拆开。
- `/reset`、`/new`、`/resume`、`/clear` —— 会话/上下文生命周期在 ACP 下归**客户端**管（`session/new`、`session/load` 就是客户端的动词），band 内再造一套等于一个会话两个主人。（配置了 `auto_compact` 时的**自动**压缩是另一回事：它在服务端原地发生，`sessionId` 不变：回合结束时判一次，一个长工具回合中途越过阈值时也会就地压缩并在同一回合里自动续跑，见 [guide-budget.md](guide-budget.md) §2.5。）
- `/compact` —— **例外，已被协议化**（c_bhoej5）。它仍不进 `available_commands_update`（那是命令 picker，多一行内建动词会永远挂在每个会话上），但车道**受理它作为 prompt 前缀**：`session/prompt` 文本以 `/compact` 开头（end 或空白）时，车道不开模型回合（只有一次摘要请求），直接跑与回合尾触发**同一条**同步原地压缩（`compactNow`，同一 turn gate、同一 notice 通道），回 `end_turn`，`_seek_turn_stop` 的 detail 说明「in place, no model turn」；压缩途中 `session/cancel` 则与普通回合同一口径回 `cancelled`（截止期到点回 `silent_timeout`），会话原样不改。拒绝口径：`/compact` 之后带附件、`--no-save`（无归档可回退）、已有压缩在跑、历史 ≤2 条短到没得压——都发一条可见 `agent_message_chunk` 说明并回 `end_turn`；**轮内**到达（该会话已有回合在跑）则拒绝并让用户回合结束再发。
- `/lang`、`/skill`（管理动词）、`/agents`、`/distill` 等 —— TUI 本地 UI/会话状态或人审门（skill 安装铁律），没有客户端可消费的协议形态；真需要时逐个立卡。`/skill use` 例外：它以「每个 skill 一条命令」的形式经 `available_commands_update` 协议化（上一段）。
- 原则：**凡是「模式/配置」类语义走协议方法**（modes / configOptions）；凡是「会话生命周期」类语义留在客户端。prompt 里只解析两类前缀：申报过的 skill 命令（协议自己的命令通道，改写后模型看不到斜杠），以及**少数内建动词**（`/compact`）——它们有一个"必须存在"的理由：余量告警帧（`ctx N% — /compact soon`）会点名它，而每条车道都得能兑现自己打印的动词（c_bhoej5 的教训）。

### 5.4 图片输入 / Image input（P1-3）

`initialize` 申报 `promptCapabilities.image=true`，所以 Zed 肯把附图发给 seek。之后每张图是一个 ACP image content block（`type:"image"`，`data` 是 base64，`mimeType` 如 `image/png`），seek **按块序**处理：

- **视觉模型**（如默认的 `deepseek-flash` / `deepseek-v4.1-flash`、`gpt-4o`、`claude-sonnet-4`、`gemini-2.0-flash`）：图片字节落进项目资产库、以原生 image part 随消息发出，模型直接看图；行内留一行 `[image: pasted-image.png — attached natively · 2x2 · …]` 作为对话记录的自我描述。
- **非视觉模型**：**不发送图片字节**，改为行内注一行 `[image: … — 当前模型不支持图片输入，用 /model 选一个支持视觉的模型]`，回合照常完成（提示模型自己建议换模型，而不是让 API 报 400）。
- **块序保持**：文本 + 图 + 文本 的混合 prompt，那张图的上述标记落在两段文字**中间**，不挪到末尾——写明「这是第一张，这是第二张」的 prompt 才读得对。
- **降级不炸**：坏 base64、不是图片的 `mimeType`、超过单图 32 MiB、资产库不可用——该块静默跳过或降级成一行说明，进程不崩、其余块照常。

**纯图 prompt** 也成一回合（旧行为是 `text==""` 直接 `end_turn`、什么都不做）。

**文件 / 选区引用（c_u2urne）**：`resource_link` 是规范**基线**（无能力位，agent 必须收）——不申报 `embeddedContext` 只挡住 `resource`，挡不住 link；旧版两者都静默丢弃，@ 了文件模型却看不见。现在 `initialize` 申报 `embeddedContext=true`，两种块都按块序进 user 消息（`internal/acp/resource.go`）：

- `resource_link` → 一行引用 `@src/a.go (lines 10-20)`（会话 cwd 内显示相对路径，与 TUI 的 @ 补全同形；非 `file://` URI 原样 `[@name](uri)`）。**不读文件**，模型自己用 `read`；指向 PDF/Word 的 link 与手打 `@x.pdf` 一样走文档路由。
- `resource`（文本）→ `<context type="file" path="src/a.go" lines="3-4">…</context>` 独立段落。单块 32 KiB（= `read` 整读阈值）、单 prompt 合计 128 KiB；超出截在行尾并注明 `[truncated: … read the rest with the read tool: path=… offset=N]`，预算用完的块退化为引用行。内联内容**不**参与文档路由扫描。
- `resource`（二进制）→ 图片 mimeType 同 image 块处理；其余一行引用 `(binary …, not inlined)`。
- 其他块类型（audio 等）→ 行内一行 `[unsupported prompt content: "audio" block not forwarded]`，不再无声消失；块 JSON 畸形 → 整个请求 `-32602`。

真 Zed 附图的人工实机验证仍待补（沙盒里能证的是"块被收下、标记按序进了请求"：`cmd/seek/testdata/acp-image/*.json` + `cmd/seek/acp_image_e2e_test.go` 驱动真二进制对假端点断言）。

### 5.5 MCP 透传 / MCP passthrough（session/new 的 `mcpServers`）

ACP 客户端可以在 `session/new`（和 `session/load`）里带一份 MCP roster，seek 会**按声明**把这些 server 接进会话——这是 backlog ⑦，也是"把任意工具面喂进 seek 会话"的通道（butler 卡面 MCP 这类跨系统组合）。

**声明 → 起连 → 进工具面 → 随会话清理**，四步各自落点：

| 步 | 做什么 | 代码 |
|---|---|---|
| 声明 | 解 `mcpServers` 数组；认 `stdio` 与 `http`（`initialize` 宣告 `mcpCapabilities.http`），`sse`/`acp` 跳过并在 stderr 说明 | `internal/acp/mcp.go` |
| 起连 | **复用 `~/.seek/mcp.json` 那一套客户端栈**：`mcptool.LoadServers` → `pkg/mcp.StartServer` / `NewHTTPClient`（握手 + `tools/list`，无第二套实现） | `internal/tools/mcptool`、`cmd/seek/acp_mcp.go` |
| 进工具面 | 注册进同一个 registry，名字 **`mcp__<server>__<tool>`** | `cmd/seek/acp_mcp.go` |
| 随会话清理 | 会话结束（stdin EOF / 进程退出）→ 关客户端 → 子进程被 kill + 回收 | `cmd/seek` 的 `runACP` defer |

几点必须知道的边界：

- **名字是 `mcp__<server>__<tool>`，不是 `mcp.<server>.<tool>`。** 点号过不了模型 API 的函数名约束（`^[a-zA-Z0-9_-]{1,64}$`，DeepSeek / OpenAI / Anthropic 一致），首个请求就会 400。三段式把客户端注入的 server 与 `mcp.json` 的 `<server>__<tool>` 分开；server 名与工具名都会折进上面那个安全字母表（`card.read` → `mcp__butler__card_read`）。
- **声明里给的 `env` 是子进程拿到凭据的唯一途径。** seek 先按 `internal/childenv` 擦掉父环境里的凭据形状变量（`*_API_KEY`、`*_TOKEN`、`SEEK_*` …），再叠加声明里的 `env`——所以 server 需要 key 就明写在声明里。
- **http 条目**：`url` 原样使用（含 query），`headers` 每个请求都带（paseo 在这里放 bearer token，seek 不打印 header 值、不跟随重定向）。POST 回 JSON 或 SSE 都认；服务端发了 `Mcp-Session-Id` 就回显、会话结束 DELETE；握手每个请求 15s 上限、单次 `tools/call` 10min 上限，连不上只写 stderr。不实现可选的 GET 推送流与断线续传。
- **坏声明不失败。** 起不来的 server / 不支持的传输只写 stderr，`session/new` 照常回 `sessionId`；会话照常能用，只是少了那批工具。
- **一个进程 = 一个 session = 一份 roster。** 重复的 `session/new` 带同一份声明是幂等 no-op（paseo 重锚时会重发）；带**不同**声明只告警、不热换（registry 无法遗忘已注册的工具，换 roster 请重开 `seek acp`）。
- **不进 system prompt。** `MCPSection` 在启动时组装并冻结（前缀缓存纪律），注入的 server 只出现在 tools 数组里。模型靠工具名与 description 认它。
- **roster 必须在会话首轮之前到。** tools 数组在首轮就冻结（`Registry.Wire`），此后再来的 roster 会被拒并打一行说明——那些工具模型根本看不到，起了子进程也没人调；重开 `seek acp` 即可。实践中客户端在 `session/new` 就带上，所以不会撞到。
- **不带 `mcpServers` 时零变化**：不起子进程、不动 registry、stderr 一行 `acp: mcp:` 都不会多出来（`scripts/acp-smoke-test.sh` 的两态断言之一）。

调试就看 stderr 的 `acp: mcp:` 行——连接/注册/回收各一行，工具名会原样列出：

```
acp: mcp: registered 2 tool(s) from 1 server(s): mcp__butler__card_read mcp__butler__echo
acp: mcp closed 1 server(s)
```

### 5.6 上下文余量 `usage_update` / Context-window reporting（P0-4）

**每一轮的形状**（走 `session/update`，不是新 method）：

```json
{"jsonrpc":"2.0","method":"session/update","params":{
  "sessionId":"20261121-160406-…",
  "update":{
    "sessionUpdate":"usage_update",
    "used":800012,
    "size":1000000,
    "_meta":{"seek":{"ctx":{"percent":80,"severity":"critical"}}}
  }}}
```

- `used` / `size` 是 **ACP 协议字段**（RFD "Session Context Size and Cost"，ACP 1.2 起进 schema；paseo 的 `zUsageUpdate` 正是 `z.object({used, size})`）。协议里**没有** percent 字段——客户端自己除。所以 seek 不自造字段名，把补充信息放进协议预留的 `_meta`（"Implementations MUST NOT make assumptions about values at these keys"）。
- `_meta.seek.ctx.percent`：取整的占用百分比，与 TUI 状态栏那个 `ctx NN%` 是同一个数。
- `_meta.seek.ctx.severity`：`ok` / `warn` / `critical`，三档对应 `budget.Classify`。
- **告警帧**：只在**跨过阈值的那一帧**额外发一帧（同一 used/size），多带 `alert`（= 该档 severity）与 `notice`（`warn` → `"ctx 70%"`，`critical` → `"ctx 80% — /compact soon"`，措辞照抄 `formatBudget`）。为什么不把 alert 挂在每一帧上：每次 arrival 都会被客户端渲染成一次仪表更新，每轮重复告警是噪声；只报"刚跨过"才是一条真正的信号。落回阈值以下、`session/load` 换进来一个会话、或自动压缩之后，跨越记忆会重置（回合尾压缩后余量条要到下一回合的 `usage_update` 才会回落；回合中途压缩会立刻补发一帧按估算回落的 `usage_update`）。
- **开关**：`SEEK_ACP_CTX_ALERT=0`（或 `false`/`no`/`off`，大小写不敏感）关掉告警帧，普通 `usage_update` 照常每轮发——余量条不会因此消失。默认**开**。ACP 车道不吃任何 flag（同 §5.1 的理由），所以只能走 env。
- **阈值的边界**：这里用 `budget.Classify`（编译期 0.60 / 0.75），与 Web 顶栏 ctxmeter 的色阶一致。TUI 的 `formatBudget` 在**配了 `auto_compact`** 时会把红色点挪到触发点的 80%（`ClassifyAt`）——ACP 不跟这个会话级配置走：余量条是客户端自己的 UI，阈值该是协议面上稳定的常量，会话级自定义属于客户端侧。
- **不发的情形**：窗口大小不可用（`budget.Limit` ≤ 0）。RFD 明确没有 `size: null` 这种状态，协议自己也说"无法给出有意义的窗口就干脆不要发"。
- **`session/load` 之后**：回放的是历史消息帧（`user_message_chunk` / `agent_message_chunk` / `tool_call*`），**不含** `usage_update`——transcript 里只有累计用量，没有"上一回合的 prompt+completion"这个口径值，硬凑一个就是新造数据源。所以恢复会话后余量条从**下一回合**开始显示（客户端在收到第一帧前不渲染这个部件即可）。

---

### 5.7 `ask_user` / `propose` 的协议承载（双路：`elicitation/create` + `session/request_permission` fallback）

**一句话**：ACP 车道永远有人，所以 `askPolicy` 在这条车道上总是 `ModeAsk`；问句走哪条通道看客户端在 `initialize` 里申报了什么。申报 `clientCapabilities.elicitation.form` → 一张表单；不申报 → 每题一个 `session/request_permission` 弹窗（选择题形态）。门控在能力上，不在车道名上。

**握手（客户端 → seek）**：

```json
{"jsonrpc":"2.0","id":0,"method":"initialize","params":{
  "protocolVersion":1,
  "clientCapabilities":{
    "fs":{"readTextFile":false,"writeTextFile":false},
    "terminal":true,
    "elicitation":{"form":{}}
  },
  "clientInfo":{"name":"Zed","version":"…"}}}
```

`elicitation.form` 是**对象在场即支持**（`{}` 就是开），与 `sessionCapabilities.list` 同一套 schema 约定；`null` 与省略等价，都算不支持。seek 只读这一个字段（`internal/acp/elicitation.go` 的 `ClientCapabilities.SupportsElicitationForm`）。

**请求（seek → 客户端）**：

```json
{"jsonrpc":"2.0","id":"p1","method":"elicitation/create","params":{
  "sessionId":"20261125-…",
  "mode":"form",
  "message":"The assistant needs an answer before it can continue.",
  "requestedSchema":{
    "type":"object",
    "title":"seek asks",
    "properties":{
      "q1":{"type":"string","title":"Which scope?",
            "oneOf":[{"const":"user","title":"user","description":"private"},
                     {"const":"project","title":"project"}]},
      "q1_other":{"type":"string","title":"Which scope? (or type your own answer)"}
    }}}}
```

形状约定：

- **单选**用 `oneOf`（带 title → 客户端渲染标签而不是裸 id），不用 `enum`。
- **多选**（`multi_select:true`）用 `type:"array"` + **`items.anyOf`**（`items:{anyOf:[{const,title,description?}…]}`，schema 的 `TitledMultiSelectItems` 分支，2026-12-18 起），`minItems:1` / `maxItems:len`，**字段 `description` 留空**。人话标签走 **per-item `title`**。为什么留空：会画表单的客户端得挑一句话当卡片正文，Paseo 的 `buildHeaderAndQuestion` 在「短 title + description 同时在场」时选 **description** 当正文、title 降级成 header——旧版折进 description 的那张标签表因此抢了正文位，而逐行 title 上线后同一份清单会被画两遍；留空则走「只有 title」分支，header = `Question N`、正文 = 问句原文。titled 分支**没有** `type` 成员，多发一个 `"type":""` 就是 schema 没定义的成员：它与 untitled 分支（`items:{type:"string",enum:[…]}`）同为 `MultiSelectItems` 的**互斥变体**，只能选一个。`type` 是**判别位，在场即选中**：`MultiSelectItems` 的第三支是给未来变体留的 catch-all `{type:string; [k]:unknown}`，而 `""` 不等于 `"string"`，所以 1.9.0/1.4.0 会把它接走——`anyOf` 以**未校验的原始数据**留在那支里，titled 分支根本没被读（验证：它们连 `{anyOf:"garbage",type:""}` 都放行）；0.22.1 没有 catch-all，会剥掉这个键、照常落进 titled。同一串字节在不同客户端含义不同，所以别指望客户端报错提醒你——Go 侧靠 `omitempty` 保证它不上线，测试断言落在**线上 JSON**（`items` 里没有 `type`/`enum` 键）。`label` 为空时 `title` 回落成 id（不是装饰：`EnumOption.title` 是必填非空串，空值会被客户端静默降级成裸 id）。另两条 0.21.5 的旁证：它的 `readMultiSelectOptions` 按 `anyOf`→`oneOf`→`enum` 顺序认三种形状——titled 分支它读得懂，只是 seek 现在这条内置 provider 线永远走不到；而 `minItems:1` 会被它的 `pairOtherFields` 判成 `mustSelectPrimary`，于是 `q<i>_other` 不折成「+ 自定义输入」那一行，而是多出第二张自由文本卡——语义正确，UI 上多一格。
- **batch**（1–4 题）是**一张表单的多个字段**：第 i 题占 `q<i>`（枚举）与 `q<i>_other`（自由文本）。
- **`required` 恒为空**：`_other` 是枚举的替代品，强制任何一边都会让另一边无法作答。
- **`toolCallId` 省略**：askuser 触发点上没有 ACP 可见的 tool-call id，schema 里它是可选的。

**响应（客户端 → seek）**：

```json
{"jsonrpc":"2.0","id":"p1","result":{"action":"accept","content":{"q1":"project"}}}
```

`action` 三值：`accept`（带 content）/ `decline`（有意的拒绝）/ `cancel`（用户退出）。seek 把后两者都映射成 `Answer{Cancelled:true}` —— askuser 的 Answer 只有一位"没答"，但线上保留区别，客户端自己的 UX 可以不同。

映射细节（`cmd/seek/acp_askuser.go` 的 `answersFromElicitation`）：

- `q<i>` 的 id **必须**在提供的选项里；不在就是客户端 bug，丢弃该题（同 `ParsePermissionOutcome` 的"闭合菜单"姿态），不新造选项。
- 某题两个字段都空 → 该题 `Answer{Cancelled:true}`，**其余题不受影响**（per-index 契约）。
- **自由文本压过枚举选择**：`q<i>_other` 非空时 `q<i>` 被丢弃 —— 与 TUI picker 的互斥规则一致（选「Other」会清空已勾选行），因为 Answer 的回复 schema 是"二选一"。
- 多选里非字符串元素被丢弃而不是整题失败——部分可读仍比全丢有用。

**非应答收尾**（全部落到 `Cancelled`，绝不挂死回合）：

| 情形 | 结果 | stderr |
|---|---|---|
| 客户端回 `decline` / `cancel` | 整批 Cancelled | — |
| 超时（`SEEK_ACP_ASK_TIMEOUT` 秒，默认 600） | 整批 Cancelled | `acp: ask_user unanswered: acp: no reply from client (timeout)` |
| 客户端回 `-32601`（申报了但没实现） | 整批 Cancelled | 同上，带 JSON-RPC 错误文本 |
| 断线 / turn 被 `session/cancel` | 整批 Cancelled | `acp: ask_user unanswered: …` |
| 回合外被调用（不该发生） | 整批 Cancelled | `acp: ask_user not delivered: no active turn to ask in` |
| **fallback**：该题选了 Skip | 该题 Cancelled，后续照问 | — |
| **fallback**：协议级 cancelled / 超时 / 断线 / `-32601` | 整批停，余题 Cancelled | `acp: ask_user unanswered (request_permission): …` |
| **fallback**：`multi_select` 问句 | 该题 Cancelled，**不发帧** | `acp: ask_user: multi-select question N not carried over session/request_permission …` |

**退路：`session/request_permission`（客户端没申报 elicitation.form）**

真 Zed / zcode bridge 走上面的表单；**没申报的客户端（Paseo 0.21.5 就是）走这条**。它是唯一一个最小 ACP 客户端保证实现的"问人"方法——Paseo 实现了 `requestPermission`，还专门判「同种 allow 重复出现」的 **chooser** 形态（`isACPChooserRequest(options)`）并把 `toolCall.content` 当题干渲染，正好接得住选择题。

**请求形状（seek → 客户端），每题一个**：

```json
{"jsonrpc":"2.0","id":"p1","method":"session/request_permission","params":{
  "sessionId":"20261127-…",
  "toolCall":{
    "toolCallId":"ask-1",
    "kind":"other",                       // 不是 execute/edit —— 这不是被门控的动作
    "title":"Which scope?",               // 有的 overlay 只画这个
    "content":[{"type":"content","content":{"type":"text","text":"user — private\nproject"}}]
  },
  "options":[
    {"optionId":"user",      "name":"user — private", "kind":"allow_once"},
    {"optionId":"project",   "name":"project",        "kind":"allow_once"},
    {"optionId":"seek:skip", "name":"Skip this question", "kind":"reject_once"}
  ]}}
```

每条形状都有一处落点，不只是风格：

- **选项全 `allow_once`、Skip 是 `reject_once`**：≥2 个同种 allow 正是 Paseo 的 chooser 判据，它同时做两件事——关掉 auto-accept（无人值守宿主不会替你答题）并把 `content` 当题干渲染。只有一个选项的问句（模型给的选项最少 2 个，所以正常路径不会出现）会退化成普通审批观感。
- **题干同时写进 `title` 和 `content`**：martty 一类 overlay 只画 title，Paseo/Zed 的详情面板画 content。
- **选项描述折进 `name`**：`request_permission` 的选项只有一个 `name` 字符串，没有次级文本。
- **`toolCallId` = `ask-<n>`**：一批多题时逐题唯一（schema 要求）。

**响应**：`{"outcome":{"outcome":"selected","optionId":"project"}}`。解码用 `acp.ParsePermissionSelection`（拿**原始 id**，不做权限词汇分类）——不能用 `ParsePermissionOutcome`，那会把 `"project"` 当成未知回显判 deny。

逐题语义：

- 选了某个选项 → 该题 `ChosenIDs=[id]`。
- 选了 Skip（`seek:skip`）→ **该题** `Cancelled:true`，**后面几题照问**（Skip 是"这题我不答"，不是"别问了"）。
- 协议级收尾（`{"outcome":{"outcome":"cancelled"}}` / 超时 / 断线 / `-32601`）→ **整批停**，剩下的题保持 `Cancelled`（通道已经没了，再问也是空等）。
- 回一个**没提供过的 id** → 该题 `Cancelled`（闭合菜单，同 `ParsePermissionOutcome` 的姿态）。
- **`multi_select:true` 的问句不承载** → 直接 `Cancelled` + stderr 一行说明，**不发帧**。理由：`request_permission` 是单选，zcode 那种「每项拆一对 Include/Skip」在无人值守宿主眼里只是普通 `[allow_once, reject_once]` 对，auto-accept 会静默全选——那是伪造用户答案，比 cancelled 差得多。
- **自由文本没有承载位**：Skip 就是诚实收尾，模型据此把问题改写进正文。

**超时**：与表单路径共用 `SEEK_ACP_ASK_TIMEOUT`（秒，默认 600）。⚠️ 无头车道要显式收紧（`SEEK_ACP_ASK_TIMEOUT=5`）：以前这类车道的 `ask_user` 立刻拿 `ErrDisabled`、模型马上改写正文；现在会真的弹窗，等到超时才取消。这是**用一次最多 5 秒的等待换"有人在场时能真答"**；env 是既有旋钮，不新增机制。

**为什么表单仍是首选**：`request_permission` 的语义被权限钉死（无自由文本、无多选、单题）。`elicitation/create` 是协议为此设计的请求型方法，形状（属性名 / enum / 多选数组）由 seek 的 schema 决定。fallback 是给"连 handler 都没有"的客户端兜底，不是替代。

**客户端现状（2026-12-18 复核实测，写下来免得下次重查）**：

- **Paseo 仍不申报 `elicitation`——它现在跑的是"内置通用 acp provider"这条线**。0.21.5 实测：`/tmp/seek-acp.log` 当日**全部**真实握手（15/15，`clientInfo.version="0.21.5"`）的 `clientCapabilities` 都是 `{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":true}`，seek→client 的 `elicitation/create` **0 帧**。依据是读 `app.asar`：(a) 能力基线 `BASE_ACP_CLIENT_CAPABILITIES` 在 `@getpaseo/server/dist/server/server/agent/providers/acp-agent.js`，该文件 `createElicitation` 0 命中（客户端对象只有 `requestPermission` / `sessionUpdate` / 读写文件 / 终端那几个方法）；(b) `provider-registry.js` 的 `addDerivedProviders` 对 `override.extends === "acp"` 走 `createBaseClient` → `new GenericACPAgentClient(...)`，确认解析终点就是 (a) 那个类。
- **Paseo 0.21 另有一条把 elicitation 真做完的线，seek 走不到**：`@getpaseo/plugin/dist/server/acp-internal/connection.js` 硬编码 `clientCapabilities:{elicitation:{form:{}}}`，并自带 `AcpFormElicitation`（建卡、`minItems`/`required`/`default`/`_other` 配对都在 `…/acp-internal/elicitation.js`）。它挂在插件 SDK 的 `runAcpProvider(options)`（`…/plugin/dist/server/acp.js`）；而 `~/.paseo/config.json` 里 seek 是 `"extends":"acp"` → `GenericACPAgentClient` → 上面那条内置 provider → 无 elicitation。哪天下沉到内置 provider（或 seek 改挂插件）多选才会真的到人面前——seek 现在发的 `array`+`items.anyOf` 正是它 `readMultiSelectOptions` 认的第一个分支（顺序 `anyOf`→`oneOf`→`enum`），人话标签能直接落进它画的卡。
- **「在 `~/.paseo/config.json` 的 seek provider 里补 `clientCapabilities.elicitation.form`」不要做——而且现在连塞都塞不进去**。`ACPProviderOptionsSchema`（`…/providers/acp-options.js`）的 `clientCapabilities` 内层是普通 `z.object`（不是 `looseObject`），未知键被 strip；只有**外层** `.passthrough()` 放过未知的顶层键。zod 4.6.7 实测：`{clientCapabilities:{terminal:true,elicitation:{form:{}}}}` → `{clientCapabilities:{terminal:true}}`（旧版本节写的「声明确实能到线上」是错的，已按实测改）。退一步说，就算某天塞进去了也没用：内置 provider 没有 handler，请求只会拿 `-32601`，`acp_askuser.go` 把它读成「用户跳过了这个问题」——**而申报不了时它会走上面那条 request_permission fallback，拿到真答案**。声明一个没有 handler 的能力，等于把一条能用的路换成一条死路。
- **zcode bridge 已实现同一条判断**（`zcode-acp-server/dist/server.js:1313` 的 `supportsElicitationForm()`，注释自述"When true, AskUserQuestion / ExitPlanMode can use the richer elicitation/create form UI; otherwise they fall back to session/request_permission"）——它和我们走的是同一条双路：有表单用表单，没有就退 request_permission。真 Zed 依旧走表单，行为不变。
- **Paseo 里活着的那条通道就是 `session/request_permission`**（它的客户端实现了 `requestPermission`；`isACPChooserRequest(options)` 专门判「同种 allow 重复出现」并把 `toolCall.content` 当题干渲染，正是给 chooser 形态准备的）。这就是上面那条 fallback 的实证依据——不是推测，是它自己的代码在等这种形状。
- **2026-12-20 起本机 seek 已改挂插件线路**：`~/.paseo/local-plugins/seek-provider`（`paseo-plugin.json` + `index.server.ts` 调 `runAcpProvider({id:"seek", command:["~/.local/bin/seek","acp"], acpOptions:{perModelThinkingOptions:true}})`），`~/.paseo/config.json` 开 `pluginsEnabled:true`，`agents.providers.seek` 不再 `extends:"acp"`、只剩 `{label, env}`（`SEEK_ACP_EFFORT=high`、`SEEK_ACP_CONTEXT=300k` 等）。于是 elicitation 表单与 `context` select 都可见（`listProviderControls` → `controls:[{key:"context",choices:[default,300k]}]`）。插件源码/条目改动不被 `daemon reload` 热载，改完要重启 daemon（`paseo daemon restart`）。`cache/provider-catalogs.json` 里插件 provider 的条目在改命令/env 后键会变、旧条目无人引用可不管。

### 5.8 轮内输入 / Mid-turn input（`session/prompt` 在回合中到达）

**一句话**：同一个 session 已经有一轮在跑时，客户端再发一条 `session/prompt`，seek 不吞、不打断，而是把那句话**并进正在跑的那一轮**，落在它的下一个推理边界上（工具批结果提交之后、下一次 LLM 调用之前）—— 与 TUI 的 `/steer` 是同一条边界、同一个引擎能力（`pkg/agent.QueueUserMessage`）。

**两段分手**（改这条路径的人必须知道哪半在哪）：

| 层 | 职责 | 文件 |
|---|---|---|
| 传输（`internal/acp`） | 探测「本 session 是否有一轮在飞」；有则优先问 `TurnInjector`（可选兄弟接口），它拒绝就回 `-32000` **回合间拒绝**。绝不排队静默。 | `internal/acp/server.go` dispatch `session/prompt` |
| 后端（`cmd/seek`） | 判断这**具体一句**能否注入：是不是本 session、是否纯文本、cap 是否够；通过则入队并立刻回包。 | `cmd/seek/main.go` `PromptDuringTurn` |

**wire 形状（卡片 c_c26s26 选定的 A 案）**：`session/prompt` 的**响应**是规范自己的 `end_turn` —— 这条 prompt 没有产生自己的轮次，这是实话；而 `_seek_turn_stop` 帧带 `stopReason: "injected"`，给 fleet 工具（paseo/butler）一个可机读的「这是被并入的，不是正常结束的」判别。**没有新增规范枚举**，v1 客户端照旧丢弃未知 tag（§4.1 已记这个行为）。

```json
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"…","update":{"sessionUpdate":"_seek_turn_stop","stopReason":"injected","detail":"queued into the running turn at its next inference boundary"}}}
{"jsonrpc":"2.0","id":7,"result":{"stopReason":"end_turn"}}
```

**会被拒绝的五类输入**（客户端收到 `-32000` + 一句可读原因，应回合作间重试）：

- **另一个 session 的轮在跑**：agent 是进程级单例、共享机器一次只跑一轮，注入会把这条话投进**错的会话**。静默错投比拒绝糟得多。
- **带图片**：图片要过视觉车道（`visionRouter`），注入通道只有字符串，没有 `ImageParts` 的位置。
- **引用文档**（`filerefs.Detect` 命中，含指向 PDF 的 `resource_link`）：文档要上传往返（`FileParts`），同一个理由。图片型二进制 `resource` 按图片拒。其余 `resource_link` / 文本 `resource` 渲染后就是文本，照常注入（受 8 KiB cap 约束）。
- **空文本 / cap 超限**（8 KiB 单条、每轮 4 条，`pkg/agent` 的既有 cap）。
- **`/compact`**：压缩要改写整份历史，正在跑的轮占着它。除了 `-32000`，还会先发一条可见的 `agent_message_chunk` 说明原因。

**为什么不做 mid-generation**：`pkg/agent` 的注入边界是「工具批之后」。往流中间插一条 user 消息会破坏 `assistant(tool_calls)` ↔ `tool` 的配对，DeepSeek 会对之后每个请求回 400（`docs/pitfalls/agent-loop/esc-mid-stream-poisoned-…`）。Claude Code 的 steer 也是这条边界。

**与打断的区别**：客户端若先发 `session/cancel` 再发新 prompt（Zed 的常见做法），那是**它自己的选择**——seek 老实停在 `cancelled`。轮内输入只在客户端**不** cancel、直接发第二条 prompt 时生效。

**客户端侧先要申报**（2026-12-25 实测，getpaseo/paseo#14774）：Paseo 只有在 provider 注册里声明 `acpOptions.deferTurnOnRunningTools` 时才协商出 `prompt.steer`（`packages/plugin/src/server/acp.ts` 与 `acp-internal/connection.ts` 的 supported 列表都由这个字段派生），随后才把用户那第二条消息以 `delivery:"steer"` 发出来（`steerPendingPrompt` 再放宽到「两条 prompt 同时在飞」）；不声明时它的 daemon 走「interrupt 一次 + 收到新 prompt」——线上就是「follow-up 把正在跑的轮次打断」。本机插件线路（`~/.paseo/local-plugins/seek-provider/index.server.ts`）现在只传 `perModelThinkingOptions`，所以这条通道在 Paseo 侧是关的，seek 侧再完备也用不上。config-only 的 `extends:"acp"` provider 是另一套通用客户端，它没有 steer 方法，仅给配置 schema 加键不会生效。seek 这一半由真二进制 e2e 钉住（`cmd/seek/acp_steer_e2e_test.go`）：跟随 prompt 的应答先于原轮响应、`injected` 帧先于自己的响应、原轮仍 `end_turn` 且下一次请求在工具结果之后带上注入文本、`session/cancel` 仍打中原来那一轮而队列里的文本随轮次作废。

---

### 5.9 bash 走客户端终端 / Terminal channel（卡 c_jvz5cu）

**一句话**：客户端申报 `clientCapabilities.terminal:true` → 前台 bash 的执行交给客户端的终端（`terminal/*` 五方法），卡片嵌真终端流；不申报、平台做不到环境等价、或任何一步失败 → 回本地执行，模型侧结果逐字节不变。

**能力闸（两道，缺一不外委）**：① `internal/acp/terminal.go` 的 `ClientCapabilities.SupportsTerminal()`——`terminal:true` 且 `_meta.terminal_output` 未显式关。Paseo 的基线 `BASE_ACP_CLIENT_CAPABILITIES` 恒含 `terminal:true`（2026-12-18 核对 0.21.5 `app.asar`，与 §5.7 同一次读数），所以它天然过这一道。② 平台闸（`cmd/seek/acp_terminal.go` 的 `terminalEnvPath`）——能找到 `env` 才启用；Windows / 无 `env` 的环境打印 `acp: terminal channel not used on this platform: …` 并全程本地跑，理由见下面「环境等价」。都过时 `initialize` 打印 `acp: terminal channel enabled (client advertises terminal)`。

**请求序列（seek → 客户端，全部复用 `Server.Call` 的 id/超时通道）**：

```json
{"jsonrpc":"2.0","id":"p1","method":"terminal/create","params":{
  "sessionId":"20261204-…","command":"/usr/bin/env",
  "args":["-i","--","PATH=…","HOME=…","/bin/sh","-c","go test ./…"],
  "cwd":"/abs/project","outputByteLimit":16384}}
// → {"terminalId":"<client-minted>"}

{"jsonrpc":"2.0","id":"p2","method":"terminal/wait_for_exit","params":{"sessionId":"…","terminalId":"…"}}
// → {"exitCode":0}   (或 {"exitCode":null,"signal":"SIGKILL"})

{"jsonrpc":"2.0","id":"p3","method":"terminal/output","params":{"sessionId":"…","terminalId":"…"}}
// → {"output":"…","truncated":false,"exitStatus":{"exitCode":0}}
```

超时档位（`internal/acp/terminal.go`）：create 30s、output 5s、kill 5s、release 5s；`wait_for_exit` 用**该命令自己的 timeout**（bash 已夹到 100ms–10m，且不低于 1s）。命令超时 → `terminal/kill`，结果照本地路径的形态报 `TIMED OUT` + `exit=-1`；回合被取消（Esc / `session/cancel`）→ 同样 `terminal/kill`（客户端的进程不许活过回合），但**不**报 `TIMED OUT`——报 `, CANCELLED — the user cancelled the turn; this command did not finish`，且收尾的 `tool_call_update` status 是 `failed` 而不是 `completed`（c_ypfwjz：ACP v1 的 status 枚举没有 cancelled 成员，两半合起来才既诚实又可区分）。两条路径的方法序都是 `create → wait_for_exit → kill → output → release`，被杀的命令不重读。正常退出的路径是 `create → wait_for_exit → output → output… → release`：`terminal/output` 是快照，客户端在进程 `exit` 上应答 wait、输出靠管道事件追加（Paseo 0.22.4），尾部可能晚一步，所以 agent 重读 output 直到间隔 20ms 的两次一致（预算 500ms，取消即停；`acpTerminals.settleOutput`）。`release` 只在**最后一次 `tool_call_update` 写出之后**发（Paseo 的 `extractTerminalContent(content, terminals)` 按 terminalId 查它自己的活表，release 早了卡片就空）。

**卡片**：bash 的收尾 `tool_call_update` 追加 `content:[{"type":"terminal","terminalId":"…"}]` **与** `_meta:{"seek":{"terminal":{"terminalId":"…","command":"…","cwd":"…"}}}`（终端的真实 argv 是下面的 `env -i …` 包装，所以用户可见的命令/cwd 在这里给一份结构化的；命名空间 `seek` 与 `usage_update` 的 `_meta.seek.ctx` 同例——update 级 `_meta` 是共享命名空间，Zed 就从里面直读自己的 `terminal_output` / `terminal_exit`）。`rawOutput` 仍在（模型侧文本兜底，也是没有终端通道的客户端的唯一来源）。`buildShellToolDetail` 优先读 terminal 的 output/exitCode，其次回落 rawOutput，两级共存。

**模型侧无感**：只有「前台 + runner 提供 + 未挂 OS sandbox」才外委；deny 守卫 / 权限 / 参数校验 / 后台任务分支**一律本地跑**。结果字符串由**同一个 formatter**（`bash.go` 的 `formatResult`）产出（`$ cmd` + `(exit=N, elapsed=…)` + output + hint + sandbox 段），所以本地和终端两条路逐字节同形——唯 `elapsed` 是真实时钟。

**熔断（永久，按会话）**：`terminal/create` 任何失败（-32601 / 超时 / 断线 / 别的客户端错误）→ stderr 一行 `acp: terminal channel disabled for this session: …`，此后该会话每个 bash 都本地跑，回合绝不失败。**create 成功之后不再允许回退本地**——命令已经在客户端跑起来了，再本地跑一次就是重复执行副作用；后续步骤（wait/output/kill）尽力而为，runner 仍报 handled。（平台闸不触发熔断：没有 `env` 是平台限制不是客户端故障。）

**Paseo 插件线路这一道闸过不去（2026-12-25 复核，c_zo7iao）**：本机 seek 挂的是插件线路（§5.7 末），它的 `initialize` 手写 `clientCapabilities:{elicitation:{form:{}}}`——`terminal` 与 `session.compaction` 都不在线上，于是终端车道与压缩标记车道在这条线路上**结构性不可达**（17/17 真实握手 `terminal/*` 0 帧、`compaction_update` 0 帧，压缩提示退化成可见的 `agent_message_chunk`）。已并入上游 getpaseo/paseo#14774；装上新版后跑一轮含 bash 与一次压缩的会话，用 `bash scripts/acp-paseo-capability-check.sh <SEEK_ACP_LOG>` 判（三项：握手带 `terminal`+`session.compaction`、`terminal/*` ≥1 帧、`compaction_update` ≥1 帧）。注意只补申报不补 handler 更糟：内嵌 SDK 对无 handler 的请求回 `{result:null}` 而非 -32601，seek 读成 `no terminalId` 当场熔断回本地。

**车道闸**：runner 只在 `runACP`（`main.go` 的 `acpLane == true`）里装。TUI / print / rpc / benchmark / goal 车道 `terminals` 为 nil、`goalBash` 无 runner——零行为变化。`--no-save` 下照常（terminal 通道不依赖 store）。

**环境等价（2026-12-06 返工，用户拍板「修复」）**：客户端终端是 agent 进程的**兄弟进程**，由客户端**自己的进程环境**起（Paseo `createTerminal` 把 `launchEnv` + 请求的 `env` 叠在 daemon 环境上；2026-12-18 在 0.21.5 上复核，行为同 0.19.1），而 `terminal/create` 的 `env` 只能追加、不能删除——首轮直接交 `/bin/sh -c`，等于把客户端环境里的 `DEEPSEEK_API_KEY` / `GH_TOKEN` 原样交给模型选的命令。现在外委的 argv 是 `<env 绝对路径> -i -- KEY=VAL … /bin/sh -c <原命令>`：`-i` 从空环境起步，后面那串正是本地路径会用的 `childenv.Sanitized(bash_env_passthrough…)`（bash 工具经 `RunnerRequest.Env` 把清单交给 runner，契约是「让命令看到的环境恰好是它，否则不接」）。所以**被擦除的不可见、passthrough 白名单照常可见、连只存在于客户端那边的变量也不可见**——测试断言的是两个路径 `env | sort` 的输出逐字节相同。做不到等价就不外委、回本地：Windows（cmd.exe 无 `env -i`，按名 `set VAR=` 删除需要 seek 看不到的客户端变量表）、找不到 `env`、`Env` 未声明或含非法 UTF-8（JSON 传输会改写）。残余面：擦除后的环境值要过一趟 wire（`terminal/create` 的 args），客户端若 trace 级记录请求帧就会落盘——里面只可能有 passthrough 白名单里的凭证，而那些本来就是特意放给命令看的。客户端可随时用 `_meta.{"terminal_output":false}` 关掉整条通道。

---

## 6. 调试 / Debugging

连不上、或选了 seek 没反应：

1. **Zed 日志**：命令面板 → `dev: open logs`，找 ACP / agent 握手报错。
2. **seek 协议 trace**（最直接）：在配置的 `env` 里加 `SEEK_ACP_LOG`，seek 会把收发的原始 JSON-RPC 记到文件——`<<` 是 Zed 发来的，`>>` 是 seek 回的：

   ```json
   "env": { "SEEK_ACP_LOG": "/tmp/seek-acp.log" }
   ```

   重连一次，然后看 `/tmp/seek-acp.log`：
   - 有 `>> …"result":…"end_turn"` → 连上了、跑通了。
   - 卡在 `initialize`（Zed 发的版本/字段和 seek 回的对不上）→ 见 §5 capabilities 优化项。

   > `SEEK_ACP_LOG` is opt-in and off by default — zero overhead when unset. The real stdio stream is untouched; only a tagged copy is logged.

   每行带前缀 `<UTC 时间戳> pid=<pid> <<|>>`——多个 `seek acp` 指向同一文件时按 pid 区分。**一行就是一帧**（c_jisow4）：stdin 的读不保证按帧对齐，写端按 `\n` 装帧、`<<` 与 `>>` 各自独立缓冲；前缀不是 JSON，按行取帧先剥掉它：`tail -1 /tmp/seek-acp.log | sed -E 's/^[^ ]+ pid=[0-9]+ (<<|>>) //' | jq`。进程被 SIGKILL 时正在写的那一帧会丢；使 `Serve` 返回的退出（stdin EOF 等）会 flush，仅 SIGTERM 而 stdin 未关时不保证（阻塞读 stdin 时 `Serve` 不会返回）。进程启动时文件超过 **64 MiB** 就改名为 `<path>.1`（覆盖旧的 `.1`）再新开；其他仍开着旧文件的进程继续写进 `.1`，不截断、不报错。

3. **dropdown 里没有 seek** → `settings.json` 没被加载：检查 JSON 结构（`agent_servers` 拼写、大括号配对），或 Zed 日志里的 settings parse 错误。
