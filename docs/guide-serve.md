# seek serve — 远程控制平面指南 / Remote control plane guide

`seek serve` 起一个**常驻控制平面进程**，把「远程触达 + 常驻在场 + 跨项目调度」做成 frontend-无关的核心：任何聊天/消息渠道只要实现一个 `Frontend` 端口（`Run` 收 + `Send` 发）就能驱动你机器上的 seek。**web 是第一个已交付的 frontend**（内置浏览器工作台：SSE 流式 + token 认证，`--frontend=web` 即起，§5）；§6 用 Telegram 在纸面上验证了聊天渠道能原样落进同一端口（飞书 adapter 2026-11-13 撤销排期——端口不绑定任何具体渠道）。每条会话可 `/bind` 到一个项目目录，平面在目录里 `exec seek -p … --json` 跑真会话、抓 session id 续多轮，把最终回复送回原会话。

> `seek serve` starts one long-running control-plane process that makes seek reachable from any chat channel and routes each conversation to a bound project directory. Any channel implementing the `Frontend` port (receive via `Run`, reply via `Send`) can drive seek; the bundled web frontend (browser chat over SSE + token auth) is the first shipped implementation, and §6 paper-verifies a Telegram adapter against the same port (the Feishu adapter was descoped 2026-11-13 — the port binds to no specific channel). The plane exec's the real `seek -p … --json` inside the bound directory, captures the session id for multi-turn resume, and ships the final reply back to the conversation it came from.

- 架构与全部设计决策（D-C1…D-F3）：[`docs/prd/feature-remote-control-plane.md`](./prd/feature-remote-control-plane.md)
- Web frontend 设计（MVP + 资产面已交付；本文 §5 是使用侧收口）：[`docs/prd/feature-web-frontend.md`](./prd/feature-web-frontend.md)
- 本文随装配线落地逐步坐实：M1–M3、M6a、M7a 已交付进 main；M4/M5（飞书 adapter）2026-11-13 撤销排期；web W 线逐卡交付状态见该 PRD §9。

---

## 1. 架构 / Architecture

```
 聊天渠道（各自实现 Frontend 端口；SDK 随各自 build tag 进来）
   web (HTTP 收 / SSE 发, 已交付)     feishu / telegram (§6 纸面)     voice (未来)
        │ Run() 推 Inbound（扇入同一 channel）        ▲ Send(conv, reply)
        ▼                                            │
 ┌─────────────────── seek serve 平面核心（frontend-无关，仅 stdlib）──────────────────┐
 │  去重(EventID) → DirectAt 过滤 → 指令/路由(ConvID→binding) → per-Conv 串行队列        │
 │                                       │                                             │
 │        exec: seek -p '<msg>' --json --no-cron-tick [-resume <sid>] [--yolo]          │
 │              [--approval-stdin]   ← web 前端：审批卡片决定经 stdin 回注（W5）        │
 │              cmd.Dir = 绑定的项目目录                                                 │
 │                                       │  JSONL: 最终文本 + 末行 agent_end.session_id │
 │        回写 binding.session_id ──► Reply ──► 按 ConvID 前缀找回 frontend → Send() ───┘
 └─────────────────────────────────────────────────────────────────────────────────────┘
   持久化 ~/.seek/serve/bindings.json（ConvID ↔ 项目 ↔ session，原子写+损坏自愈）
          ~/.seek/serve/env（各 frontend 密钥，0600）
```

**一条消息的生命周期**：frontend `Run` 收到事件 → 归一化成 `Inbound` 扇入 → 平面按 `EventID` 去重 → `DirectAt=false`（群里闲聊）丢弃 → 指令走路由层、普通消息查 `ConvID` 绑定（未绑 → 提示 `/bind`）→ 进 per-Conv 串行队列 → 执行器在绑定目录里 `exec seek` → 解析 JSONL 拿最终文本 + session id → 回写 binding → `frontend.Send()` 回原会话。

平面核心**只跟 `Frontend` 端口对话**；核心 `seek`（agent loop / cron）一字不动，常驻只活在显式启动的 `seek serve` 里——对零-daemon 铁律的一次有意、隔离的偏离。

## 2. 命令 / Commands

### 2.1 启动

```bash
seek serve --frontend=web             # 拉起平面 + web 聊天页（默认只听 127.0.0.1，token 首启生成）
seek serve --frontend=web --frontend=<chat>        # 多 frontend 扇入同一平面
```

聊天渠道密钥写在 `~/.seek/serve/env`（0600），如 `TELEGRAM_BOT_TOKEN`；不进 config.json、不进日志。web frontend 的启动入口、token、tailnet 访问与安全清单集中在 §5。

### 2.2 会话内指令（所有 frontend 通用，平面解析）

| 指令 | 作用 |
|---|---|
| `/bind <项目路径>` | 把当前会话绑到该目录（校验存在；session 清空） |
| `/projects` | 列出候选项目与当前绑定 |
| `/switch <项目路径>` | 改绑 + 清 session |
| `/new` | 留项目 + 清 session（开新话题） |
| `/resume <会话 id>` | 续接既有 transcript（绑定指向该 id；会话自带的 cwd 优先，未绑定时直接用该 cwd 建绑定——web 页 `@` 引用与工作区树「去这个工作区」的去处） |
| `/cancel` | 中断当前 run（kill 子进程） |

未绑定的会话发普通消息 → 回提示先 `/bind`。

**触发规则（`DirectAt`）**：私聊永远触发；群里只有 @bot（或 `/命令@bot`）触发；群里闲聊不触发（平面丢弃，不回话）。

## 3. 绑定模型 / The binding model

- **`ConvID = "<frontend>:<native-id>"`**（如 `web:1f3a…`、`telegram:-1001234`）：绑定表、串行队列全以它为键，跨渠道天然不撞；native id 自身可含 `:`（首分隔符切分）。
- **存储 `~/.seek/serve/bindings.json`**，每条 `{conv_id, project_abs_path, session_id, yolo, updated_at}`。原子写（temp + rename）；损坏自愈：整文件坏 → 重建为空，单条坏 → 跳过，重复 conv_id → 后写赢。
- **多轮续接**：首条不带 `-resume`，从末行 `agent_end` 事件的顶层 `session_id` 字段抓 id 回写 binding（stdout 保持 parse-clean，诊断全在 stderr）；后续每条带 `-resume <sid>`，返回同一 id 且 prefix cache 命中（远程续聊不亏钱）。
- **自愈**（责任在平面，坏 id 不卡死会话）：`-resume` 失败 → seek 非零退出、stdout 空 → 降级为首条重跑、回写新 id；mid-run error（有输出行但无 `agent_end`）→ 拿不到 id，弃上下文按首条重开（已知边界）。
- **并发**：同一 Conv 串行（防 transcript 写冲突），跨 Conv 并行，全局并发上限默认 4；单次尝试超时默认 10 分钟，超时/`/cancel` kill 整个进程组不泄漏。

## 4. 安全模型 / Security model

- **v1 单人自用**：平面不鉴权发言人——只把机器人拉进**你自己的私聊/可信小群**。多用户（`Sender` allowlist、per-用户隔离）是未来增强；在此之前，能进那个会话的人就能驱动你的机器。
- **执行面 = `seek -p --json`（print 模式）**：初始权限即 `deny` 且不挂起——危险动作返回**拒绝工具结果**（agent 收到后自行调整、run 正常结束），不是死等输入。默认体验：能读、能写**项目目录内**文件（`.git`/`.hg` 内除外）；**不能跑任何 shell**（只读白名单除外）、挡 CWD 外读写、挡 memory/skill install。
- **per-binding `yolo:true`**：该会话的子进程加 `--yolo` 全放行。仅在你完全信任触发渠道（私聊、只有你）时开。
- **密钥**：`~/.seek/serve/env`（0600），沿用 cron env overlay 姿态；不进 config.json、不进日志。
- **重投/乱序**：渠道 at-least-once 由平面统一按 `EventID` 去重（frontend 不用各自扫门口，见 §6）。
- **核心零改动**：平面只 `exec seek`，`pkg/agent` / `pkg/deepseek` / permission 一字不动；frontend SDK 全部隔离在各自 build tag 后面，默认构建产物仍是纯 stdlib 单二进制。

## 5. Web frontend：启动、token、tailnet 与安全清单 / The bundled web frontend

内置浏览器工作台，单文件 vanilla JS 经 `go:embed` 进单二进制（零构建链，repo 无 package.json；体积由 CI 的 `scripts/web-gate.sh` 对 baseline 钉死）。**布局（W6 换骨架，2026-11-28 完工）**：仿 dsh 的双栏——侧栏 280px + 主栏，页面顶部没有第二条横栏。

**侧栏**（`#side`）自上而下：品牌行（含收起钮）→ 满宽「＋ 新会话」→「工作区」小节头（搜索 / 归档 / 新建工作区三枚图标钮）→ 两级工作区树 → 底部导航行（记忆 / 统计 / 后台 / 审计 / 设置）。工作区组头 = `project/list` ∪ `serve.projects` ∪ 本机 session 的 cwd；组内是会话行（updated 倒序、标题/组名子串搜索、30 行一页「加载更多」）。当前绑定工作区恒在最顶且左缘高亮，组头可折叠（折叠位记 localStorage）。点组头 = 去那个工作区（已在该组 → 空操作；该组有会话 → `/resume` 最新一条，绑定跟着会话自记的 cwd 走；空组 → `/bind`）；组头的 ＋ = 在该工作区开新会话。侧栏可收成 **56px 图标轨**（`<1024px` 默认收起；`≤480px` 轨常驻，点品牌标识开抽屉），收起状态记在 localStorage。

**主栏**（`#center`）只留一条会话头（`#conv-head`：会话标题 + 项目芯片 + 待审批角标），下面是三条互斥的视图：实时转录（`#list`）、历史转录（`#hist`，带独立翻页脚 `#hist-foot`）、空态 Hero（`#fresh-hero`）。**只读浏览器已退役**：点一条会话 = 直接进入该对话，历史以与实时完全相同的四形态渲染，第一条消息发出时才懒发 `/resume`——「随便翻一眼」不换掉正在进行的对话（`body.browsing` 类即「正在看历史」）。聊天面：SSE 流式气泡（delta 累积 → reply 收口）、工具行折叠、生成中发送键变 **⏹ 停止**键（点击发 `/cancel` 同款指令、草稿不动；中断后半截气泡保留 +「—— 已中断 ——」标注，收口即键态复位；SSE 不回放，收口帧若落在断连窗口，键态靠「本页发过 /cancel 却收到 run-less 应答」这一信号自愈，不会永久卡在 ⏹）。计量（tokens / $ / 上下文占比）在输入卡下方的元信息行 `#composer-meta`，不在顶栏。

四个资产视图（记忆 / 统计 / 后台 / 审计）仍是主栏内的面板，只是统一成同一副形状：`.pane-bar` 头（标题 + 条数 | 工具 + 关闭钮返回对话）+ 内容进 768 阅读列；记忆与后台选中后详情才出场，窄屏顶上出「‹ 返回列表」。**设置是居中模态框**（`body.settings-view` 是唯一真源）：宽 `min(800px, 100vw−32px)`，左 tab（通用 / 服务配置 / 关于）+ 右行式表单，Esc 或遮罩关闭。统计面板：近 N 会话的 tokens/$/cache 命中趋势折线——手绘 SVG、悬停或键盘（←/→、Home/End）读数、10/20/50 会话窗口切换；下方单会话 cache 命中率 + cost 快照，服务端计价，客户端不算钱。后台面板：子代理列表 + transcript 尾读。

视觉口径（字族、token 值、字号档）来自 [`docs/notes-web-w6-dsh-shell.md`](notes-web-w6-dsh-shell.md) §2；终验对照包可一条命令复现：`OUT_DIR=out/w6-final W6_FINAL=1 bash scripts/web-page-review.sh`。

API 面（一律过 §5.2 的 token 认证）：`POST /msg`（发消息）、`GET /state`（本会话绑定状态）、`GET /events`（SSE 流）、`POST /rpc`（JSON-RPC 2.0 方法集：`session/list|get|messages`、`memory/list|get|projects`、`project/list|get`、`stats/cache|friction|trend`、`hooks/list`、`hooks/audit/tail`、`approval/list|decide`）、`GET /subagents`（后台子代理只读投影）。

**审批卡片**（W5，`approval/*` 两个方法由 `WebFrontend` 自己注册，不在 `internal/rpc/methods`）：子进程经 `--approval-stdin` 把权限请求打成 `approval_request` JSONL 行，平面文件成卡并广播 `approval` SSE 帧（`state: pending`）；浏览器点 y/n/a → `approval/decide` → 平面把决定行写回子进程 stdin → 广播 `state: resolved` 回执。**回执帧先于投递**：决定写进 stdin 后子进程会立刻产出输出，两条写同一条 SSE 通道没有先后保证，所以广播必须在投递之前。断线重连用 `approval/list` 重同步（只列 pending）；run 结束仍没人答的卡由生产者 `CancelApproval` 撤成 `cancelled`，迟到的 decide 读到 `applied:false` 幂等返回。

### 5.1 启动 / Startup

```bash
seek serve --frontend=web                    # 默认只听 127.0.0.1:8790
seek serve --frontend=web --listen=<addr>    # 一次性覆盖（flag > config 的 serve.web_addr）
```

启动 banner 在 stderr 印一次性入口：`web: up: http://127.0.0.1:8790/?token=<t>`——本机可见，直接点开即过鉴权；访问日志永不记 token。

### 5.2 token / Token auth

- 首启自动生成 hex(24B)（48 字符）写 `~/.seek/serve/web.token`（目录 0700、文件 0600）；不进 config.json、不进日志、错误信息不回显。轮换 = 删文件重启即换。
- **浏览器面**：`/?token=<t>` 首跳 303 换成两样东西并擦净 URL：一个 `HttpOnly` cookie（`SameSite=Lax`），一把页面钥匙（经 URL 的 `#` 交给页面，存 `localStorage`，页面每个请求都带）。两样都由 token 单向派生，都不能当 token 用，**缺一即 401**。token 不落地址栏/历史/referer，页面 JS 也拿不到它。重启 serve 不用重新登录；轮换 token 后所有浏览器都要重新打开新链接。
- **脚本/curl 面**：`?token=` 查询参数或 `Authorization: Bearer <t>`，constant-time 比较；错/无 → 401（统一 JSON 体，不区分「token 错」与「没带」，不给探测面）。
- **持 token = 坐到你电脑前**：能驱动所有绑定项目上的 seek（等同本机操作）。分发口径同机器密钥，不贴共享场所。

### 5.3 tailnet 访问 / Remote access

web 默认只听 `127.0.0.1:8790`。要从 tailnet 访问：把 config `serve` 段的 `web_addr` 指到本机 tailnet IP（如 `"100.x.y.z:8790"`）直接绑私网——一次性覆盖用 `seek serve --frontend=web --listen=100.x.y.z:8790`，flag 优先于 config——或保持 loopback、由该机 `tailscale serve --tcp=8790` 把 tailnet IP 转发进来（tailnet 内 WireGuard 加密、配置持久化在 tailscaled）——两条路都只暴露给私网，不开公网口子。

`web_addr` / `--listen` 只放行 loopback（`127.0.0.1`/`::1`/`localhost`）与 tailnet CGNAT 段 `100.64.0.0/10`（安全面拍板 2026-11-15）：`0.0.0.0`、局域网/公网 IP、任意域名一律启动即拒并说明原因——web 页挂着能驱动 seek 跑绑定的项目，暴露面不由配置笔误决定。地址语法写错则由 listen 报错。两种失败都整面退出，不回落默认地址。

### 5.4 安全清单 / Security checklist

- **监听面**：默认 `127.0.0.1:8790`；远程只走 §5.3 两条 tailnet 姿势；LAN 明文姿势已作废（2026-11-15 拍板，§5.3 限段闸）。scope 拒启与地址语法错都整面退出（exit-2 类），不回落默认地址。
- **CSRF 写面闸**：浏览器登录态（cookie + 页面钥匙）单独不得过写面——`POST` 须带同源 `Origin` 头（浏览器自动附）或 `X-Seek-Token` 头；跨站页面没有页面钥匙，带上了 cookie 也是 401；登录态齐全而 Origin 不对才是 403。`?token=`/Bearer 形态自带 token 即自带 CSRF 免疫，不经此闸，curl 面零感知。
- **同机其它端口**：cookie 不分端口，浏览器会把它交给本机任何端口上的服务；`localStorage` 分端口，页面钥匙只有本页面读得到——所以光有 cookie 什么都打不开；页面也不许被别的页面嵌进框架（CSP `frame-ancestors 'none'`）。防不了的是以你的身份运行的程序（能直接读 `~/.seek/serve/web.token` 或浏览器数据）和浏览器扩展。
- **DNS rebinding**：Host 头校验——`localhost`（不分大小写）或 loopback/CGNAT 的 IP **字面量**放行（字面量无法被 DNS rebinding 到）；域名（`attacker.com`、`127.0.0.1.evil.com`）一律 403。token 才是真闸，Host 校验是纵深防御。
- **执行面**：继承 §4——默认 print-mode deny（能读写绑定目录内、不能跑 shell）；per-binding `yolo:true` = 远程任意命令面，仅在完全信任触发渠道时开。
- **XSS/注入**：模型输出与工具结果全部 `textContent` 渲染（无 `innerHTML`）；CSP `default-src 'self'` 且内联 script/style 块以 sha256 钉死——改页面零维护、非出厂脚本一律拒执行；无外链资产。
- **SSE 资源**：per-client 事件缓冲有界，满则丢事件、永不阻塞执行器；连接随断开注销。连接数上限与 rate limit 均不设（单人 + 192-bit token 模型的有意取舍，PRD §5.5）。
- **日志**：web 面不落访问日志，也不打 Authorization 头/cookie/token/页面钥匙——凭证无处可泄。

## 6. 接第二个 frontend：纸面验证 Telegram / Paper-verifying a second frontend

> PRD §6 末规定的抽象验收测试：**不写代码**，把 Telegram Bot API 逐个接缝点落位；若写不顺 = 端口抽错了。结论先行：**写得顺**，四个接缝点一一落位，没有一处需要改 `Frontend` 端口；过程中沉淀两条**归一化约定**（写进下文，是约定不是改动）。

| 端口接缝 | Telegram 落点 |
|---|---|
| `Name()` | `"telegram"` |
| `Run`（收） | `getUpdates` long-poll（offset 推进，自管重连/退避） |
| `Send`（发） | `sendMessage`（`chat_id` 寻址，4096 分片） |
| `ConvID` | `NewConvID("telegram", itoa(chat.id))` → `telegram:<chat_id>` |
| `EventID` | `update.update_id` |
| `DirectAt` | 私聊（`chat.type=="private"`）true；群 @bot / `/cmd@bot` true；群闲聊 false |
| 密钥 | `TELEGRAM_BOT_TOKEN` → `~/.seek/serve/env` |

### 6.1 Run：getUpdates long-poll

- 主循环 `GET /bot<token>/getUpdates?offset=<o>&timeout=50`（HTTP client Timeout ≥ 60s，ctx.Done 时中断长轮询、`return nil`）。每个响应批量取 `update` 列表，归一化后推 `in`，再推进 `offset = update_id + 1`（内存即可，不持久化）。
- **归一化**：只认 `message` / `edited_message` 且带 `text` 的更新（照片/贴纸 WARN 跳过不崩——malformed 契约）；`EventID = itoa(update_id)`；`Conv`、`DirectAt` 按上表；**`Text` = 剥掉渠道寻址语法后的用户文本**（见约定①）。
- **offset 不持久化的后果**：进程重启后 Telegram 会重投最近一段更新——平面层 `EventID` 去重正着盖住。这**坐实了去重放平面层**（而非各 frontend 自扫门口）的切分是对的（见约定②）。
- **重连是 Run 自己的职责**（端口契约："owns its own transport including reconnects"）：429 读 `retry_after` 睡；5xx/网络错误指数退避重试；启动时若 webhook 占用 `getUpdates`（409 Conflict）先 `deleteWebhook` 一次再进循环；401（token 失效）视为**终态** → `return error`，平面标记 frontend down——与飞书「larkws `Start` 返回终态 error 时平面重建 Client」同形。
- **群 privacy mode 保持默认 ON**：bot 在群里只收得到 @ 它的消息和 `/` 命令，噪音天然小；平面的 `DirectAt` 过滤仍是兜底。顺带红利：`/bind` `/cancel` 天然是 Telegram 原生命令形态，还可用 BotFather `setMyCommands` 注册客户端自动补全。

### 6.2 Send：sendMessage

- `POST /bot<token>/sendMessage`：`chat_id = conv.Native()`、`text = r.Text`、**不带 `parse_mode`**（v1 纯文本，不吃 Markdown 转义坑）。
- 4096 字符上限 → frontend 分片多条发（`Reply` 注释明说 chunking 是 frontend 职责，与飞书同款）。
- best-effort + 失败重试一次（429 尊重 `retry_after`）；再失败丢弃该条、`return error`——绝不能 panic 执行器（端口注释原文）。

### 6.3 纸面结论与两条归一化约定

Telegram 与飞书的收发机制完全不同（long-poll+bot API vs WS+IM API），但四个接缝点全部一一落位、无需改端口——**抽象成立**。写的过程中沉淀两条约定，对任何「群里 @ 才触发」的渠道（含未来任何聊天渠道实现）同样适用：

1. **提及剥离是 frontend 的归一化职责**：`Inbound.Text` 必须是剥完渠道寻址语法（`@botname ` 前缀、`/cmd@botname` 后缀）之后的用户文本——否则路由层的指令前缀匹配会被 `"@mybot /bind …"` 卡住。端口签名不变，这是 `Inbound.Text` 语义的一句文档化澄清。
2. **去重统一在平面层**：渠道重投（Telegram 重启重投、飞书 ACK 丢失重推）由平面按 `EventID` 去重兜住，frontend 不各自建去重——Telegram 的重启重投恰好是这条切分的免费反例验证。
