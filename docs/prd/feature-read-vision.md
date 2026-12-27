# Feature: read 看图 —— agent 自己看盘上的图片

**所属版本**：独立 feature（[`archive/feature-vision.md`](archive/feature-vision.md) §五 M-V.4「工具产图路径」储备项的落地）· card c_ki7gdn
**前置阅读**：[`archive/feature-vision.md`](archive/feature-vision.md)（D1 双形态序列化 / D2 持久层 vs 发送层 / D5 资产库 / D7 缓存）、[`archive/feature-deepseek-app-api.md`](archive/feature-deepseek-app-api.md)（附件第二家族的同站先例）、`docs/guide-vision.md`、`pkg/agent/inject.go`（回合边界追加 user 消息的先例）、`docs/pitfalls/tool-decorators/a-tool-decorator-silently-drops-the-optional-interfaces-the-agent-upcasts-to.md`
**状态**：✅ **已实施**（2026-12-11，card c_ki7gdn，§10 步骤 1–5）。§11 五问已拍板；真 API 探针结果回填在 §9/§13，偏差记在 §13。依赖 c_vwxtsx（已合入 main efbfb9a4）；TUI `/new` 重建的 `ImageLoader` 依赖 c_6bz57e。

**一句话**：今天图片只能由**人**附进来（TUI 粘贴 / `@img`、ACP `image` block、web attach）；agent 自己 `read` 一张截图，只能拿到文字。本特性让**视觉模型**上的 `read` 真正"看到"图片：工具结果仍是一行文字，图片以**紧随该批工具结果之后追加的一条 user 消息**进历史，复用现有资产库、`ResolveImages`、`WithoutImages` 与三家 adapter 的图片编码。**不改 `read` 的参数 schema，不改 `pkg/deepseek` / `pkg/llm` 的类型，不改 session schema（仍是 3）。**

---

## 1. 问题与现状（逐条核过代码，main 9a1437e3）

**真实需求**：butler 派活的无人值守车道（`seek -p --json`，如 OpenDesign `deepseek-v4.1-flash-eco`）要做截图验收，现在只能退回 OCR 或像素采样。这些模型本身能看图。2026-12-11 在 OpenDesign 网关（chat-completions 线形）用 1×1 红色 PNG 实测：

| 模型 | 结果 | `modelcap.Vision` 今天的回答 |
|---|---|---|
| `deepseek-v4.1-flash-eco` | "Red" | true（静态表，2026-11-24 实测入表） |
| `deepseek-v4.1-flash` | "Red" | true |
| `deepseek-v4-pro` | "NO_IMAGE"（200，但模型没看见） | false（不在表里，正确） |
| `hy4-preview` | 404（文本也 404） | false |

结论：能力门（`internal/modelcap`，deny-by-default）已经把这四个分对了，本特性不碰能力表。

**已有的、直接复用的管道**：

| 环节 | 位置 | 本特性 |
|---|---|---|
| 持久形 `ImagePart{Asset}` / 发送形 `{URL}` | `pkg/deepseek/vision.go` | 复用，不改 |
| 发送期物化 `ResolveImages`、能力门 `WithoutImages` | `pkg/agent/agent.go` `runTurnDeepSeek`（:1469–1477）/ `runTurnLLM`（:1717–1724） | 复用，不改：新消息过同一站 |
| 资产库（sha256[:12] 内容寻址、原子写、名字防遍历） | `internal/assets` | 复用 `Store` / `Load` |
| 二线编码 | openai `image_url` 数组 / anthropic base64 `image` block / gemini `inlineData` | 复用：三家都只在 **user 消息**上编码图片 |
| 回合边界追加 user 消息 | `pkg/agent/inject.go` `commitInjected`、`guidance.go` | 同一插入点、同一缓存论证 |
| 工具调用 id 经 ctx 下发 | `tools.WithCallID`（`dispatchTool` :1893，注释原话："without a Sink/interface change"） | 同一模式承载图片 sink |

**缺的只有一段**：`tools.Tool.Execute` 返回 `(string, error)`，工具结果是纯文本；`buildToolResultMsg` 只造 `RoleTool` 文本消息。没有任何路径能让一次工具调用往历史里放图。

---

## 2. 用户可见行为与入口选型

### 2.1 四个候选

| 选项 | 形态 | 工具字节 | 评估 |
|---|---|---|---|
| **A. 扩展 `read`（推荐）** | 视觉模型上 `read` 一个图片文件 → 模型看到图；非视觉模型 → c_vwxtsx 的描述行 | 参数 schema **不变**；description 可选加一句（§11 Q2） | 模型对 `.png` 调 `read` 本来就是"想看这张图"的明确意图；零新工具，符合减法纪律（AGENTS.md「Subtraction discipline」） |
| B. 新工具 `view_image` | 独立工具，只收图片路径 | 工具列表多一项，`tools` 前缀字节变一次 | 意图更显式，但多一个工具要调 description、要过 eval；模型仍会先对图片调 `read`（拿到描述后再调第二次，多一轮往返） |
| C. `read` 加参数 `view: true` | 由模型选择要不要看 | 改 `read` 的参数 schema（全仓最热的工具） | 多一个模型可错用的旋钮，和 A 相比没有换来任何东西 |
| D. CLI flag / config 才开 | 例如 `--read-images` | 不变 | 只能当 A 的**开关**，不能当入口：butler 之外的车道也该受益 |

**推荐 A，D 作为 A 的总开关**（config `read.view_images`，默认开；§11 Q4）。

### 2.2 行为（推荐方案）

`read(path)` 命中图片（按**内容嗅探**，见 §7）时，工具结果的第一行永远是 c_vwxtsx 的描述行，之后追加**一行**本特性的状态行：

| 情形 | 工具结果（`RoleTool` content） | 之后 |
|---|---|---|
| 视觉模型，附图成功 | `<abs>: PNG image, 1280x800, 214.0 KiB — read returns text only; the pixels are not shown.`（c_vwxtsx 的实际描述行）<br>`[image attached in the next message · 1280x800]`（降采样时加 `· downscaled from 3024x1964`） | 本批工具结果之后追加一条 user 消息，带图 |
| 非视觉模型 | 描述行 + `[image not attached: the current model cannot view images]` | 无追加 |
| 超限 / 解码失败 / 资产库不可用 | 描述行 + `[image not attached: <reason>]`（reason 见 §7） | 无追加 |

描述行的**确切文字归 c_vwxtsx 所有**；本卡只约定：(1) 它是确定性的（同一文件同一字节），(2) 本卡的状态行追加在它**之后**，以 `[image ` 开头——按 AGENTS.md「Wire-format strings」纪律加在闭合 token 之后，配 `HasPrefix` 测试。所有 LLM 可见字符串用英文（AGENTS.md i18n 节）。

追加的 user 消息（一批工具调用最多一条，图片按**调用顺序**排列）：

```
Content: "[image: /abs/shot.png — from read call_ab12, attached natively · 1280x800 · 214 KiB]" (+ ModeReminder，同 inject 先例)
Images:  [{Asset: "3f9a0c1d2e4b.png"}]
```

`[image: ` 前缀与现有用户附图标记同族（`cmd/seek/visioninput.go` `attachMarker`），`— from read ` 是本变体的区分子串（replay 与 transcript 消费者靠它识别"机器追加，不是人说的"，§6）。

---

## 3. 线形（每车道）

### 3.1 为什么不把图塞进 tool 消息

| 车道 | tool 消息能否带图 | 依据 |
|---|---|---|
| DeepSeek 直连 chat/completions | **实测不能**（2026-12-11，P4）：tool 消息放 `image_url` 数组 → 200，但模型答"看不到图"——静默丢弃；OpenDesign 同 | 注意 `toWire`（`vision.go`）**不检查 role**：任何带 `Images` 的消息都会被编码成数组 content，所以"不往 tool 消息放图"必须由调用方保证（`pkg/agent` 测试钉住） |
| OpenAI 兼容（OpenDesign / OpenCode / GLM 走 `pkg/llm/compatible` → `openai`） | 适配器层面**不能**：`convertMessages` 的 `case "tool"` 只取 `m.Content`，`Images` 被忽略 | `pkg/llm/provider/openai/client.go:288`；`llm.Message.Images` 注释："Legal on user messages only" |
| Anthropic | API 允许 `tool_result` 内嵌 image block（厂商文档；**本仓未验证**）；但适配器的 `contentBlock.Content` 是 `string` | `pkg/llm/provider/anthropic/client.go:139–155` |
| Gemini | 适配器把 tool 消息编成 `functionResponse{response:{content:<string>}}` | `pkg/llm/provider/gemini/client.go:162` |
| Responses API | **仓内不存在**（`pkg/llm` 无 `/responses` 客户端） | — |

一致的、各车道都已编码过的形态只有一个：**图片放 user 消息**。

### 3.2 统一线形：tool 文本 + 追加 user 消息

agent 层历史形状（provider 无关）：

```
assistant {tool_calls:[read#1, grep#2, read#3]}
tool      {call #1: 描述行 + "[image attached in the next message …]"}
tool      {call #2: …}
tool      {call #3: 描述行 + "[image attached …]"}
user      {content: 两行 "[image: … from read call_#1 …]" / "… call_#3 …", Images:[A1, A3]}
→ 下一次推理
```

这正是 `commitInjected` 用的插入点（工具结果全部落盘之后、下一个 `TurnStart` 之前），`assistant(tool_calls)` 紧跟其 tool 消息的硬约束不受影响（`inject.go` 头注释所引 pitfall）。

各车道落到线上：

- **DeepSeek 直连**：user 消息经 `toWire` 编成 `[{"type":"text",…},{"type":"image_url","image_url":{"url":"data:image/png;base64,…"}}]`——与人附图逐字同形。
- **OpenAI 兼容**：`contentFor` 出同样的数组形；tool 消息仍是纯字符串。
- **Anthropic**：适配器把连续 tool 消息并成一条 `user{tool_result…}`，随后这条图片 user 消息成为**第二条连续 user 消息**。Anthropic 文档称连续同角色消息会被合并（**未验证**：无 Anthropic key，P9 未跑；适配器形状由 `TestBuildRequest_ToolResultThenUserImage` 钉住）。
- **Gemini**：每条 tool 消息本就各自成一条 `user{functionResponse}`，多工具批次今天就产生连续 user content；图片消息再接一条 `user{text, inlineData}`。

**不做**适配器专属优化（如 Anthropic 把图并进 `tool_result`）：那会让同一历史在不同车道有两种语义形状，且首版没有收益证据。P4 探针记录"tool 消息带图"在各车道的真实反应，留作后续选项。

---

## 4. 机制

### 4.1 ctx 携带的图片 sink，而不是新的可选接口

AGENTS.md 惯例是"可选兄弟接口 + 调用点 upcast"。这里**不用**，理由是 pitfall「A Tool decorator silently drops the optional interfaces」：`read` 在 `cmd/seek/main.go:1274` 被 `guarded(...)`（`tools.WithRepeatGuard`）包着，后者按被包工具的可选接口返回 **4 种**具体类型；再加一个接口就变 8 种，漏一种就静默失效（read 照常返回文字，图永远到不了）。ctx 值穿过任何装饰器不丢——`tools.WithCallID` 已是同一模式的先例。

```go
// internal/tools（新增，与 WithCallID 并列）
type ImageCandidate struct {
    Path          string // 已 Resolve 的绝对路径
    Data          []byte // 已适配（§7）的字节，≤ MaxViewBytes
    Ext           string // ".png" / ".jpg" / ".gif" / ".webp"
    Width, Height int    // 适配后；webp 为 0
    OrigW, OrigH  int    // 原始尺寸（降采样时 ≠）
}
func WithImageSink(ctx context.Context, sink func(ImageCandidate)) context.Context
func ImageSinkFrom(ctx context.Context) func(ImageCandidate) // nil = 不附图
```

- **谁决定要不要看**：`pkg/agent` 每次调用时判定（`sinkCtx`）。**实施形态**（§13）：sink 是 `*tools.ImageSink{Decline string; Put func(ImageCandidate)}`。`ToolImages` 关 → 装 **nil**（清掉外层 sink，子代理不会把图漏进父批次），`read` 输出与 c_vwxtsx 逐字节一致；开但 `!modelcap.Vision` 或 `ImageLoader`/`ToolImageStore` 为 nil → 装**拒收** sink（`Decline` 非空，`read` 不解码只报命中），agent 补 `[image not attached: <原因>]`；全真 → 正常 sink。与发送期能力门同一权威、同一时机口径（`/model` 随时可换）。
- **`read` 做什么**：sink 为 nil → 只返回描述行 + not-attached 状态行；sink 非 nil → 适配图片（§7）→ `sink(candidate)` → 返回描述行（状态行由 agent 补，见下）。`read` 不 import `modelcap`、不碰资产库。
- **状态行由 agent 统一补**：只读工具在一批里**并发**执行（`agent.go` :1262 起），若让 `read` 自己判上限，谁先抢到名额不确定。agent 在 `wg.Wait()` 后按**调用顺序**逐个裁决（批上限、会话预算，§7），再 `assets.Store`（经 `Config.ToolImageStore`，main 注入），再给对应 tool 消息补状态行。结果对同一批输入确定。
- **原子追加**：tool 消息与图片 user 消息用**一次** `appendMessage(toolMsgs..., imgMsg)` 落历史。中途取消时要么都在、要么都不在，不会出现"工具结果说附了图、历史里没有图"的半态。

### 4.2 新事件

`ToolImageAttached{CallID, Path, Asset, Width, Height, Bytes, Attached bool, Reason string}`，裁决后、tool 消息 `MessageStart` 之前发。`ToolExecEnd` 不变（它在 `dispatchTool` 里已经发出，携带描述行；`PostToolUse` hook 同样只看到描述行——记为已知差异，不改 hook 契约）。

---

## 5. 前缀缓存（不可让步）

- **只追加**：新的 tool 消息与 user 消息都在尾部；此前每个字节不变。不新增任何发送期变换——`ResolveImages` / `WithoutImages` 是已有站点，且只对**新增消息**多做一次相同的事。
- **纯文本会话字节不变**：没有图片 `read` 的会话，请求体与今天逐字节相同（没有 sink 时 `read` 的输出就是 c_vwxtsx 的输出；有 sink 但读的是文本文件时不触发任何分支）。golden 测试钉死。
- **工具 schema 字节不变**：参数 schema 不动。唯一可能的变化是 description 加一句"images are shown to vision-capable models"（§11 Q2），推荐与 c_vwxtsx 的 description 改动**同一发版**落地，让 `tools` 前缀只变一次。会话内工具列表本就冻结（`Registry.Wire` 的 `sync.Once`），所以影响仅限"升级后第一个请求的跨会话缓存"。
- **代价**：
  - 首次：图片 user 消息本身是 miss。DeepSeek 直连每图封顶 384 token（archive/feature-vision §四，官方 2026-08-21），按 `deepseek-flash` $0.30/M miss ≈ **$0.00012/图**；之后每轮按 hit $0.006/M ≈ **$0.0000023/图/轮**。
  - **实测**（2026-12-11，P7）：32/48/64 px 小图在 DeepSeek 直连与 OpenDesign 上都计 **184** prompt token（613 vs 纯文本 429）。缓存（P5 + 真 E2E）：OpenDesign 续轮命中覆盖图片（512/640；E2E resume 10240/10325）；DeepSeek 直连在探针窗口内命中停在图片消息之前（384/640；E2E resume 9856/10080，整体仍 97.8%）——直连图片段是否入缓存**未定论**，影响 ≤ 每图 184 token 的 miss 价。
  - 真正的成本是**上行字节**：base64 data URL 每个请求都重发历史里的所有图。这是 §7 会话预算存在的原因，而非 token 价。

---

## 6. 持久化与回放

- **JSONL**：图片 user 消息就是一条普通 `deepseek.Message{Role:user, Content:标记, Images:[{Asset}]}`，走现有 `images` 字段（会话形只存资产名，行不膨胀）。**无新字段，`schema_version` 仍是 3**；"这是机器追加的"从 `Content` 的 `[image: … — from read ` 前缀折叠得出（AGENTS.md「Reconstruct state from the transcript」）。
- **资产是快照**：存的是**适配后的字节**（内容寻址）。盘上原文件之后改了、删了都不影响 resume 时重发的字节——缓存键稳定。
- **resume**：`ResolveImages` 从项目资产库按名重新物化；资产被手删 → 现有 in-band 降级（`assetMissingNote`），不 fatal。
- **`/model` 切到非视觉模型**：发送期 `WithoutImages` 整批剥图（已有逻辑），标记文字留在 `Content`，模型仍知道"这里曾有一张图"。切回视觉模型，图重新随请求发出。
- **`/compact`**：侧信道本就 `WithoutImages`；压缩后历史被替换，会话预算（§7）随之按新历史重新折叠。
- **回放渲染**：`replay.go` 的 `RoleUser` 分支今天把所有 user 消息画成 `▌ you` 块。新增一条规则：**每一行**都以 `[image: ` 开头且含 ` — from read ` 的 user 消息，画成一行暗色 `↳ image attached: shot.png · 1280x800`（与 live 的 `ToolImageAttached` 渲染同一函数）。
- **transcript 消费者审计**：`titlesug` / `session/title` / `suggester`（calibration）/ `skilldistill` / `memory` / `sessionexport` / `goal`、`verifier` judge 等会读 `RoleUser`。今天 "continue"、guidance、截断提示也是机器写的 user 消息，这些消费者是否已跳过它们**未逐一核实**；实施卡需逐个确认，并按同一前缀跳过图片消息（只需要一个 `agent.IsToolImageMessage(content)` 判定函数）。

---

## 7. 限额与安全（全部写入期执行，不做发送期过滤）

所有限额都在 `read` 内（适配）或 agent 的批裁决内（数量/预算）执行，**在消息进入历史之前**。AGENTS.md：不在发送路径过滤旧消息。

| 项 | 值（推荐，§11 Q3） | 依据 |
|---|---|---|
| 格式 | PNG / JPEG / GIF（首帧）/ WebP；**按魔数嗅探**，扩展名不作数 | 与 `assets.allowedExt` 同集；stdlib 有 png/jpeg/gif 解码器，**WebP 没有**（`x/image` 不是 stdlib） |
| SVG / BMP / TIFF / HEIC | 不看图。SVG 是文本，照常按文本读；其余走描述行 + `[image not attached: unsupported image format]` | — |
| 文件上限（解码前） | 20 MiB，`Stat` 判；非普通文件（FIFO、设备）不解码 | 防止 `/dev/zero` 类输入 |
| 像素上限（解码前） | `image.DecodeConfig` 读头，W×H ≤ 40 MP，否则不解码 | 解压炸弹防护：只读头部 |
| 降采样 | 长边 > 1568 px → 等比缩到 1568，**手写 box/area-average 缩放**（stdlib `image/draw` 没有缩放器），约 50 行，确定性 | DeepSeek 计费前归一到 ~800×800 等效（archive §四），多传只浪费上行；1568 是 Anthropic 文档的建议长边（未在本仓验证） |
| 重编码 | 源 PNG/GIF → PNG；源 JPEG → JPEG q=90；PNG 结果 > 2 MiB → 退 JPEG q=85 | 截图保文字锐度；照片控体积 |
| 单图上限（编码后） | **2 MiB**；WebP 不能缩，> 2 MiB 直接 not-attached | base64 后 ≈2.7 MiB，低于 Anthropic 单图 5 MB（厂商文档，未验证） |
| 每批上限 | 4 张，按调用顺序取前 4；其余 `[image not attached: per-turn limit (4) reached — read the rest next turn]` | — |
| 会话预算 | 历史中图片（**含人附图**）合计 ≤ 20 张且资产字节合计 ≤ 32 MiB；超出 `[image not attached: session image budget exhausted — /compact or start a new session]` | DeepSeek 单请求 48 MiB（archive §四）；32 MiB raw ≈ 42.7 MiB base64，给文本留余量。从 transcript **折叠**（数 `Images`、`stat` 资产），不加并行状态 |
| 取消 | 解码前后各查一次 `ctx.Err()`；单次解码受上面两个上限约束（百毫秒级） | — |

**权限/路径边界与 `read` 完全一致**：图片分支在 `read` 现有的 `policy.Resolve` + `policy.Check(KindRead)` **之后**，用同一个已解析路径打开同一个文件——不是第二条读路径，不存在边界漂移。plan-analyze 下 `read` 照常可用（只读），看图同样可用。注意：读到的图会以快照形式拷进 `~/.seek/projects/<id>/assets/`，即使原文件在项目外——这与人附图的现状相同（`visioninput.go` copy-at-submit），在 guide 里写明。

**估算**（1568×1000 截图，PNG 约 300 KB–1.5 MB）：DeepSeek 直连 ≤384 token/图；20 张图满预算时每请求多上行 ~10–40 MB。Anthropic（≈ w×h/750 token，约 1.6K/图）与 OpenAI 系（按 tile 计）的数字来自厂商文档，**本仓未验证**；OpenDesign 网关小图实测 184 token/图（P7）；大图计数未测。

---

## 8. 各车道

| 车道 | 行为 | 需要的改动 |
|---|---|---|
| **TUI** | `↳ read(shot.png)` 工具行之下一行暗色 `image attached · 1280x800 · 214 KiB`（或 not-attached 原因） | `update_agent.go` 处理 `ToolImageAttached`；replay 规则（§6） |
| **`-p` / `--json`（butler）** | 主要受益者。新增一行 `{"type":"tool_image","id":<call>,"name":"read","path":…,"asset":…,"width":…,"height":…,"bytes":…,"attached":true}`（未附时只带 `"reason"`）。`tool_end` 字段集与内容不变；print 模式 stderr 一行 | `jsonLine` 加字段，**只增不改**。本仓 fold（`webfrontend_stream.go` `default: return nil`）已核实丢弃未知 type；**butler 自己的解析器未核实**（不在本仓） |
| **ACP（Paseo / Zed）** | 工具卡的 `rawOutput` 照旧是文本。**c_a4k65o 起**另发图：该调用收尾 `tool_call_update` 之后，再发一条只带 `content` 的 `tool_call_update`，项为 `{"type":"content","content":{"type":"image","data":<base64，≤256 KiB>,"mimeType":…}}`；`session/load` 从标记行 `from <tool> <callID>` 配对重建 | `cmd/seek/acp_toolimage.go`。原"不发"的依据（2026-11-19 Paseo 校验失败）查实是当年发了扁平 `{type:"content",text}`；嵌套形对 Paseo 0.21.1 内置的三代 zod 都合法 |
| **serve / web** | 子进程是 `seek -p --json`（`internal/controlplane/executor.go`），工具卡显示 `tool_end` 文本；`tool_image` 行被忽略（是否安全忽略需核 `webfrontend_stream.go`）。Web 在 v8 §10 冻结期，**不加缩略图** | 无（冻结期后可用资产面显示缩略图） |
| **子代理** | 子 agent 用自己的模型判能力（路由可能换车道） | 已补 `ImageLoader` + `ToolImages` + `ToolImageStore`（`subagentRunnerOpts`）。资产库与父会话同项目共享 |
| **autopilot / goal** | 走同一 agent loop，无特殊处理 | 无 |

---

## 9. 测试计划

按 AGENTS.md § Testing，逐类覆盖失败模式。全部 `httptest` 假后端，`SEEK_HOME` 指向 `t.TempDir()`（pitfall：建资产库的测试否则会写真 `~/.seek`）。

| 类别 | 用例 |
|---|---|
| 字节不变 | 纯文本会话请求体 golden 与改动前一致；`read` 参数 schema golden；读文本文件时 sink 存在与否输出一致 |
| 只追加 | 捕获连续两次请求体，断言第 N 次的 `messages` 字节是第 N+1 次的严格前缀（中间夹一次图片 read） |
| 线形 | DeepSeek：图片只出现在 user 消息；**守卫**（`internal/guards` 或 `toWire` 单测）：`RoleTool` 消息永不带 `Images`。openai/anthropic/gemini 各一个 `[assistant tool_calls, tool, user+image]` golden |
| 畸形输入 | 截断 PNG、零字节、扩展名撒谎（`.jpg` 实为 PNG：嗅探胜出）、头部声明 60000×60000（只读头即拒，不分配）、损坏 WebP、FIFO / 设备文件、指向图片的符号链接（走同一 `Resolve`） |
| 适配 | 降采样尺寸正确、等比；**确定性**（同输入两次字节相同）；GIF 取首帧；PNG→JPEG 回退；WebP 超限不附 |
| 并发 `-race` | 一批 3 个并发 `read`（2 图 1 文本）→ 一条 user 消息、图片按调用顺序；同一图片两次并发 `Store`（内容寻址去重） |
| 上限确定性 | 一批 5 张图 → 永远是前 4 张附上（重复 100 次）；会话预算从 resume 来的历史折叠，含人附图 |
| 取消 / 中断 | 解码中 `ctx` 取消；批执行中 Esc → 历史里要么 tool+image 都在、要么都不在；之后的请求仍合法 |
| 能力门 | 非视觉模型不装 sink、不追加；`ImageLoader` 为 nil（子代理旧配置）不装 sink；`/model` 切非视觉 → 发送期剥图、标记仍在 |
| 持久化 | JSONL save/load round-trip；resume 后 `ResolveImages` 找回资产；资产被删 → in-band 降级；`session.Repair` 修半行 |
| 车道 | `--json` 出 `tool_image` 且 `tool_end` 不变；ACP 卡片的 image 项（c_a4k65o，`acp_toolimage_e2e_test.go`）、`rawOutput.content` 为文本；replay 规则 `HasPrefix` 钉死 |

**真 API 探针**（key 放 `.env`，`SEEK_HOME=$(mktemp -d)`，绝不碰真 `~/.seek`；先 curl 验线形，再端到端）：

| # | 内容 | 判据 |
|---|---|---|
| P1 | OpenDesign `deepseek-v4.1-flash-eco` 与 `deepseek-v4.1-flash`：`[user, assistant(tool_calls read), tool(描述行), user(标记+红 PNG)]` | 答 "Red" |
| P2 | 同形态打 `deepseek-v4-pro` | "NO_IMAGE" 或 400，确认 deny-by-default 必要 |
| P3 | DeepSeek 直连 `deepseek-flash` 同形态 | 答 "Red" |
| P4 | 信息性：把 `image_url` 放进 **tool** 消息的数组 content（直连 + 网关） | 记录 200/400 与是否看见，不进首版 |
| P5 | P1 请求连发两次 + 再续一轮 | 第二次 `cached_tokens`（网关）/ `prompt_cache_hit_tokens`（直连）覆盖到图片消息之前（理想：含图片） |
| P6 | 图片 user 消息后紧跟一条 inject user 消息 | 200（连续 user 消息可接受） |
| P7 | 有图 / 无图 `prompt_tokens` 差值，1×1 与 1568×1000 各一 | 得出网关每图计数，回填 §7 估算 |
| P8 | 一批 4 张 2 MiB 图打网关 | 200 或 413，校准每批上限 |
| P9 | 有 key 时：Anthropic 原生（tool_result 后连续 user 图片）、Gemini（functionResponse 后 user inlineData） | 200 且答对 |
| E2E | `seek -p --json --provider=opendesign --model deepseek-v4.1-flash-eco "read ./red.png and name its colour in one word"`，再 `--resume` 问 "what colour was it" | 出 `tool_image` 行、答 Red；resume 后答对且命中率不塌 |

结论（不论正反）记 `docs/pitfalls/`。

---

## 10. 落地拆分（建议，~2.5–3 天）

1. **`internal/imgfit`**（新包，stdlib only，≤200 LOC）：魔数嗅探、`DecodeConfig` 门、box 降采样、重编码、上限。纯函数，独立测。
2. **`read` 接 sink**：图片分支（依赖 c_vwxtsx 的描述行先落地）；sink 为 nil 时输出与 c_vwxtsx 逐字节一致。
3. **`pkg/agent`**：`Config.ToolImages` / `ToolImageStore`、`dispatchTool` 装 sink、批后按序裁决 + 原子追加、`ToolImageAttached` 事件、会话预算折叠。
4. **车道**：`--json` `tool_image` 行、TUI live + replay、子代理与 `/new` 重建处补 `ImageLoader`（见下注）、transcript 消费者审计、config `read.view_images`、`docs/guide-vision.md` 一节。
5. **探针 P1–P9 + E2E**，回填 §3/§7 的"未验证"。

> 注：TUI `/reset`、`/new` 重建缺 `ImageLoader` / `FileResolver` / `Hooks`，由 c_6bz57e 修。本卡只在重建处加了 `ToolImages` + `ToolImageStore`：c_6bz57e 合入前，`/new` 之后 `read` 看图会拒收并写 `[image not attached: this session has no image store]`；合入后自动可用（两卡改同一个 struct 字面量，合并时注意）。

---

## 11. 拍板记录

**已拍板（2026-12-11，用户，全部按推荐）**：Q1 扩展 `read`，不加新工具；Q2 加那一句 description，与 c_vwxtsx 同一发版；Q3 按表首发（1568 px / 2 MiB / 每批 4 / 会话 20 张且 32 MiB）；Q4 默认开，config `read.view_images=false` 关；Q5 首版不做 Anthropic `tool_result` 内嵌图，统一追加 user 消息。

| # | 问题 | 推荐（= 决定） |
|---|---|---|
| Q1 | 入口：扩展 `read`（A）还是新工具 `view_image`（B）？ | **A**。零新工具，模型对图片调 `read` 本就是看图意图；B 多一轮往返和一份 description 维护 |
| Q2 | `read` 的 description 要不要加一句 "Images (png/jpg/gif/webp) are shown to vision-capable models"？会让 `tools` 前缀字节在升级后变一次 | **加**，与 c_vwxtsx 的 description 改动**同一发版**，只破一次跨会话缓存；不加的话 butler 车道的模型多半不知道 `read` 能看图，会继续走 OCR |
| Q3 | 上限：长边 1568 / 单图 2 MiB / 每批 4 张 / 会话 20 张且 32 MiB | **按此首发**，P7/P8 出数后再调；会话预算是对 48 MiB 请求上限的硬约束，不建议放宽 |
| Q4 | 默认开（视觉模型上自动看图）+ config `read.view_images=false` 关，还是默认关、butler 显式开？ | **默认开**。能力门已 deny-by-default；成本（§5）可忽略；需求方正是不会去改配置的无人值守车道 |
| Q5 | Anthropic 原生车道要不要把图并进 `tool_result`（适配器专属形态）？ | **首版不做**，统一走追加 user 消息；P4/P9 有数据后再议 |

---

## 12. 明确不做

- 不改 `modelcap` 能力表（实测已分对）；不做 lane-aware 能力键（那是 `modelcap.go` 已记录的独立问题）。
- 不往 tool 消息里放图；不做发送期的历史图片下线（"只保最近 K 张"会改旧消息字节，违反前缀缓存约束）——预算在写入期拦。
- 不给 web 发缩略图（web 冻结期）。ACP 卡片的图已由 c_a4k65o 补上（§8）。
- 不引入 `golang.org/x/image`（WebP 解码、高质量缩放）：stdlib first。
- 不让其它工具（webfetch 图档、截图工具）产图——sink 机制是通用的，接哪个工具另开卡。

---

## 13. 实施记录与偏差（2026-12-11，c_ki7gdn）

**落地**：`internal/imgfit`（stdlib，入 kernel 清单，零模块内依赖；WebP 头解析从 `read/binary.go` 挪来）→ `internal/tools` `ImageSink` / `ImageCandidate` → `read/image.go` `offerImage` → `pkg/agent/toolimage.go`（`sinkCtx`、`adjudicateToolImages`、`historyImageBudget`、`IsToolImageMessage`）+ `ToolImageAttached` 事件 → `cmd/seek`（config、资产库 store、`tool_image` 行、子代理、重建）→ TUI live/replay → transcript 消费者。

**与设计稿的偏差**（以代码为准）：

1. **`read` 自身输出在任何情况下都不变**，状态行一律由 agent 补。非视觉 / 无 store 走"拒收 sink"而非"不装 sink"，同时满足"无 sink 逐字节一致"与"非视觉要有状态行"（§4.1）。sink 是结构体，不是裸 func。
2. **描述行**按 c_vwxtsx 实际文字（"…— read returns text only; the pixels are not shown."），后接状态行；两句略有张力，但 P1/P3/E2E 模型都答对。
3. **标记**泛化为 `[image: <path> — from <tool> <call id>, attached natively · WxH · size]`；判定 = 首行以 `[image: ` 开头且含 ` — from ` 与 `, attached natively`（人附图标记没有 ` — from `）。
4. **已合规的 PNG/JPEG 原样透传**（先完整解码验证：坏图进历史会让之后每个请求失败），不重编码；GIF 取首帧转 PNG；回退阶梯 PNG→JPEG q85→q75，JPEG→q90→q75。WebP 额外校验 RIFF 长度防截断（内容损坏仍检不出：stdlib 无解码器）。
5. **一次 append**：tool 消息与图片消息一次 `appendMessage`，之后再逐条发 `MessageStart/End`（原先每条在 Start/End 之间 append）。
6. **消费者审计**：TUI replay（暗行）、ACP load（跳过）、Markdown 导出（`## Tool image`）、suggester 窗口 / titlesug / memory distill+dream / skilldistill（跳过）。suggester 侧信道另加 `WithoutImages`（Asset-only 图会让它 marshal 失败，人附图早有此问题）。既有机器 user 消息（"continue"、guidance）同样被这些消费者当人话，**未处理**（超出本卡）。
7. 没加 `internal/guards` 守卫；"tool 消息永不带 Images" 由 `pkg/agent` 测试钉住。

**探针**（tiny 图，2026-12-11）：P1 OpenDesign eco 200 "Red"；P3 直连 `deepseek-flash` 200 "Red"（带 / 不带 reasoning_content）；P4 两车道 tool 消息带图 200 但模型看不见；P5 见 §5；P6 图片消息后紧跟 user 消息两车道 200；P7 184 token/图；真 E2E（本仓二进制、临时 SEEK_HOME、key 走 env）两车道出 `tool_image` attached、答 Red，删原文件后 `--resume` 仍答 Red。**未跑**：P2（v4-pro）、P8（需 2 MiB 图，超出小图约定）、P9（无 Anthropic / Gemini key）。
