# seek 配置 — API 密钥与 Provider 设置 / Configuration

seek 通过 `~/.seek/config.json`（或 `$SEEK_HOME/config.json`）管理 API 密钥、默认 provider 和其他全局设置。大多数用户不需要手动编辑这个文件——首次运行向导会自动配置。

> seek stores API keys, default provider selection, and global settings in `~/.seek/config.json`. Most users never hand-edit it — the first-run wizard handles setup.

---

## 1. 查找顺序（API 密钥） / Resolution order

API 密钥的查找优先级从高到低：

1. **环境变量**（最高优先级）——如 `DEEPSEEK_API_KEY`、`ANTHROPIC_API_KEY`、`OPENAI_API_KEY`、`GEMINI_API_KEY`、`GLM_API_KEY`。适合 CI、secret manager 或单次调用。
2. **`~/.seek/config.json`**——由首次运行向导写入或用户手动编辑。
3. **空**——无密钥配置时，seek 会自动启动配置向导。

> 环境变量始终优先于配置文件，这样 CI 等场景下不会意外读到过期的本地密钥。

---

## 2. 配置文件格式 / Config file format

```json
{
  "default_provider": "deepseek",
  "providers": {
    "deepseek": {
      "api_key": "sk-..."
    },
    "anthropic": {
      "api_key": "sk-ant-..."
    }
  }
}
```

### 字段说明

| 字段 | 类型 | 说明 | 写口 |
|------|------|------|------|
| `default_provider` | string | 默认使用的 provider（`deepseek` / `anthropic` / `openai` / `gemini` / `glm` / `opencode` / `opendesign`）。**显式声明压过 key 存在性自动检测**（c_tnujb6）：设了就走这条车道，`--provider` 旗标仍最高；空字符串 = 不指定，走自动检测（有哪个 key 就用哪个，deepseek 最先）。声明的 provider 缺 key 会在启动时报错，而不是悄悄换车道 | 可写 · live |
| `model` | string | 默认模型 id，`--model` 缺席时生效（c_c2hckz）。优先级从高到低：**显式 `--model`（serve 里是 binding 级覆盖，TUI 里是 `/model` 切换）> `-resume` 载入的会话模型 > config `model` > 车道默认**（会话粘性：只有显式 flag 能压过已载入会话的模型）。`seek serve` **不把它作为旗标传给子进程**——每个 `seek -p` 子进程启动时自己重读 config.json（c_rek5gq 返工），所以写口改完下一条消息就生效。**准确含义是「新对话的默认模型」**：已有会话（`-resume`）的模型由 composer 的模型 chip（binding 级 `--model`）覆盖，不是这个键。缺省 = 不指定，走车道默认 | 可写 · live |
| `temperature` | number | 默认采样温度 0..2，`--temperature` 缺席时生效（c_c2hckz）。**缺省与显式 `0` 不同**：缺省 = 请求体里根本不发 `temperature` 键（与没有这个旋钮之前的字节完全一致，前缀缓存照常命中）；显式 `0` 是一次真实不同的请求（判题车道的确定性钉）。显式 `--temperature`（含 `0`）永远压过它 | 可写 · live |
| `providers` | object | 各 provider 的凭证配置，key 为 provider 名 | 只读 |
| `providers.<name>.api_key` | string | API 密钥 | 只读 |
| `providers.<name>.base_url` | string | 可选端点覆盖（**完整 POST URL**，不会自动补 `/chat/completions`）。用于 `glm`（Coding Plan 订阅必须指向 `/api/coding/paas/v4`）、`opencode` / `opendesign`（订阅网关镜像）、以及 `memory`（后台记忆车道，见 §3 末节）；优先级一律 env > config > `--base-url`（memory 车道无 env 端点以外的 config model 字段） | 只读 |
| `path_prompt_done` | bool | Windows 上"添加到 PATH"提示是否已显示过 | 只读 |
| `suggest_reply` | bool | 启用/禁用建议回复（suggested reply）功能。指针类型，缺省 = 启用 | 只读 |
| `auto_title` | bool | 启用/禁用自动会话命名（首轮自然结束后用一次 Flash 调用命名，结果落 transcript header）。指针类型，**缺省 = 启用**；`false` 与 `seek --no-title` 等价。解析序：人工改名 > 生成的 header > 派生首行 | 只读 |
| `web_search` | bool | 挂载 DeepSeek 原生 `web_search` 工具（独立 Search API，按次计费进 status bar；只在 deepseek 车道可挂）。**缺省 = 关**（2026-12 工具减法：真实调用为 0，schema 却每次请求都付）；`true` 才挂载，环境变量 `SEEK_NO_WEBSEARCH=1` 仍强制关闭。**会话启动读一次** | 只读 |
| `push_webhooks` | array | 推送通知 webhook 配置（见 [guide-webhooks.md](guide-webhooks.md)）| 只读 |
| `session_notify_seconds` | int | 交互回合持续超过此秒数时触发推送通知。缺省 = 60s，设为 0 禁用 | 只读 |
| `safety_check` | string | DeepSeek 模型安全校验（只认 `"high"` 一档；缺省/空 = 关）。命中拒答时回合内记 `[safety: 拒答（safety_check 命中）]`。**会话启动读一次**，不支持对话中切换（见下文「模型安全校验」）| 只读 |
| `auto_compact` | object | 自动压缩触发点（`at_tokens` 绝对 token 数 / `at_fraction` 占模型窗口的比例；缺省 = 关）。见 [guide-budget.md](guide-budget.md) §2.5 | 只读（`at_tokens` / `at_fraction` 两子键可写 · live；已在跑的 `seek acp` 需重启才生效） |
| `agents` | object | 子代理类型的默认路由覆写（见下节；键 = 类型名，值 = 仅路由旋钮）| 只读 |
| `serve` | object | `seek serve` 的常驻姿态（下列四个子键）。段缺省 = 全默认。**进程启动读一次** | 只读 |
| `serve.max_concurrency` | int | 全局并发子进程上限，1..16；0/缺省 = 执行器默认（4）。**写后需重启 `seek serve`** | 可写 · restart |
| `serve.yolo` | bool | 平面派生的子进程带 `--yolo`（缺省 false）。**写后需重启 `seek serve`** | 可写 · restart |
| `serve.web_addr` | string | web 前端的监听地址；只接受 loopback（127.0.0.1 / ::1 / localhost）与 tailnet CGNAT 100.64.0.0/10，0.0.0.0 等一律拒绝（写口用同一个校验闸）。`--listen` 旗标压过它。**写后需重启 `seek serve`** | 可写 · restart |
| `serve.projects` | array | 会话可绑定的候选项目目录（须为存在的绝对路径）。**写后需重启 `seek serve`** | 可写 · restart |
| `serve.project_roots` | array | `fs/list` 目录浏览的可达根集合（见 §3 末节 /bind 浏览器）；写口**不覆盖**此键 | 只读 |
| `remote_guard` | object | No-remote 守卫的按车道开关 + 追加正则（`lanes` / `append`；缺省 = 车道默认：acp 不拦，goal/autopilot 拦）。见下节「No-remote 守卫」| 只读 |
| `sandbox` | object | OS 沙箱段（`enabled`；缺省 = 关）。`true` → **yolo 车道的 bash** 被内核 jail 到 project root（只挡写，读/网络不动）；本机无后端时**启动即失败**（failIfUnavailable）。判定按 LIVE preference，`/yolo` 一开下一条命令就受约束。见 [guide-sandbox.md](guide-sandbox.md) §4 | 只读 |

---

## 3. Provider 设置 / Provider setup

### 支持的 Provider

| Provider | 环境变量 | 配置名 |
|----------|---------|--------|
| **DeepSeek**（默认） | `DEEPSEEK_API_KEY` | `deepseek` |
| Anthropic | `ANTHROPIC_API_KEY` | `anthropic` |
| OpenAI | `OPENAI_API_KEY` | `openai` |
| Gemini | `GEMINI_API_KEY` | `gemini` |
| GLM（智谱 bigmodel.cn） | `GLM_API_KEY` | `glm` |
| OpenCode（Go 订阅） | `OPENCODE_API_KEY` | `opencode` |
| OpenDesign（Cloud 订阅） | `OPENDESIGN_API_KEY` | `opendesign` |

GLM、OpenCode 与 OpenDesign 无需手编 config.json——首启向导（§4）可直接选中并粘贴 key。

DeepSeek 端点可用 `DEEPSEEK_BASE_URL` 或 `providers.deepseek.base_url` 指向中继（env > config > 官方默认 `https://api.deepseek.com`；不读 `--base-url`）。

### GLM Coding Plan 订阅端点（`--provider=glm`）

智谱按 **URL 分账**，不按 key 形状分账：同一个 GLM key 打在 `/api/paas/v4` 扣的是**充值余额**（按 token 计费），打在 `/api/coding/paas/v4` 才走 **Coding Plan 订阅额度**。seek 的默认端点是 `https://open.bigmodel.cn/api/paas/v4/chat/completions`（多数用户是充值制，默认不动）；Coding Plan 订阅用户**必须显式覆盖**，否则会继续扣余额——余额为空时接口直接报 `1113`（「余额不足或无可用资源包」）。

端点覆盖优先级（高 → 低）：

1. `GLM_BASE_URL` 环境变量
2. `~/.seek/config.json` 的 `providers.glm.base_url`
3. `--base-url` 旗标
4. 默认 `https://open.bigmodel.cn/api/paas/v4/chat/completions`

```json
{
  "providers": {
    "glm": {
      "api_key": "<你的 GLM coding-plan key>",
      "base_url": "https://open.bigmodel.cn/api/coding/paas/v4/chat/completions"
    }
  }
}
```

```bash
# 或单次运行覆盖（写在 .env / secret manager 里，别进命令行历史）
export GLM_BASE_URL=https://open.bigmodel.cn/api/coding/paas/v4/chat/completions
seek --provider glm
```

> 智谱官方 coding-plan quick-start 列出三个 Base URL：`/api/anthropic`（Anthropic 协议，seek 不走）、`/api/coding/paas/v4`、`/api/v1`。seek 的 OpenAI 兼容车道用 `/api/coding/paas/v4/chat/completions`——`base_url` 是完整 POST 目标，seek 不会替你补路径。
>
> 首启向导选 GLM 保存完 key 后会打印这段提示；不确定自己是哪种 key 时，先用默认端点跑一次，报 `1113` 就是 Coding Plan key，切到 `/api/coding/paas/v4` 即可。

**症状对照 / symptom → fix**

| 症状 | 根因 | 修法 |
|---|---|---|
| 充值余额一直在掉、Coding Plan 用量不动 | 仍在打默认 `/api/paas/v4` 端点（本节描述的坑） | 按上面任一方式覆盖 `base_url`（优先级：`GLM_BASE_URL` > config `base_url` > `--base-url`） |
| 报 `1113`「余额不足或无可用资源包」 | key 是订阅制，端点却仍是 `/api/paas/v4`，且充值余额已空 | 同上，切到 `/api/coding/paas/v4/chat/completions` |
| 报 `404`（响应体里 `path` 只剩 `/v4`） | `base_url` 不是完整 POST 目标——最常见是只写了 `…/api/coding/paas/v4`，漏掉 `/chat/completions`。seek 把该值**原样 POST**，不替你补路径 | 补全为 `…/api/coding/paas/v4/chat/completions` |
| 报 `401` | key 本身失效/已被轮换——与端点无关（端点写错回的是 404，不是 401） | 去控制台重新生成 key |

改配置文件后要**新开进程**：`base_url` 只在启动时读取，已在跑的 TUI / `seek acp` 会话不会热加载。判断自己有没有 Coding Plan 订阅：登录 [bigmodel.cn 控制台](https://open.bigmodel.cn/usercenter/apikeys)，订阅套餐页有用量记录即订阅制账户。

### OpenCode Go 订阅车道（`--provider=opencode`）

[OpenCode Go](https://opencode.ai/console/go) 是 $10/月的订阅制推理池（32 个开放权重 + 前沿模型：Kimi K3、Qwen3.8 Max、GLM-5.x、DeepSeek V4.x、Grok 4.7、GPT-6 Luna、Claude Haiku 5.5 等），**按 5 小时/周/月的请求数窗口限额，不按 token 扣费**——适合把便宜的批量任务（如 explore 子代理）放到这条车道。

- **Key 获取**：两种方式，**优先浏览器登录**——`seek auth opencode` 会在终端打印一个 `console.opencode.ai` 的授权链接（并尝试自动开浏览器），你在已登录的 console 页面点一下批准，token 就存好了；这个流程用 OAuth 设备码，全程不用复制粘贴。或者老办法：在 [console.opencode.ai](https://console.opencode.ai) 生成 key 后 `export OPENCODE_API_KEY=...`（或写 `providers.opencode.api_key`，首启向导也可直接选 OpenCode 粘贴）。**显式 key 永远压过浏览器登录**（运维钉了 key 不会被更早的登录悄悄覆盖）。
- **端点**：`https://opencode.ai/inference/go/openai/v1/chat/completions`（OpenAI 兼容；`--base-url` / `OPENCODE_BASE_URL` / `providers.opencode.base_url` 均可覆盖，优先级 env·config > flag，子代理路由同样遵守）。该路径取自 `GET https://opencode.ai/inference/go/v1/models` 里每个模型的 `api.chat-completions.base_url`；`/inference/openai/v1/...` 与旧的 `/inference/go/v1/...` 也都能路由，但 `/go` 前缀才把用量记在 Go 计划上。
- **默认模型**：`deepseek-v4.1-flash`（模型 id 以 [官方列表](https://opencode.ai/docs/console/models) 为准；接口下线/改名时用 `--model` 指定）。
- **可选模型**：Go 池里 21 个走 Chat-Completions 原生的模型都进了菜单（TUI `/model` 选择器 + ACP `session/new` 下拉），名单的唯一来源是 `pricing.OpenCodeGoModels`：deepseek-v4.1-flash（及 `-fast`）/ v4-pro、glm-5.3 / 5.3-flash / 5.3-fast / 5.4、kimi-k3 / k3.1-pro / k3.1-pro-fast / k3.2-flash、minimax-m3.1-flash / m4、mimo-v2.6-flash / pro、longcat-2.5、hy4 / hy4-flash、step-5，外加 2 个限时免费模型 beam-contributor / iceman-contributor-free。（2026-12-28 复核：池里已无 hy4-preview / hy3 / beam-free（免费位换为 beam-contributor），新增 kimi-k3.2-flash / glm-5.4 / minimax-m4 及三个 `-fast` 变体；**被下线的 id 网关回 `410 ModelDeprecated`——seek 会按它给的 replacement 自动迁一次并把事件报到界面/JSONL，不会让会话死在一个退役 id 上**。）**没进来的**：grok-4.7 / gpt-5.6 / gpt-6 / muse-spark（只走 Responses API）、claude-haiku-5-5 / qwen 系列（只走 Anthropic messages）、gemini-4-argon（generate-content）——seek 的兼容适配器说不了这些协议。
- **动态目录**：上面的表是编译期基线，不是天花板。**这台机器上有 OpenCode 凭证（key 或浏览器登录）时，任何车道的进程启动都会装它**——不限于 `--provider=opencode` 启动：目录不只喂菜单/成本，还装 `modelcap` 的视觉/文档 grant，所以「deepseek 启动、会话里切到 `opencode:longcat-2.5`」也必须拿到目录（c_nfeloo）。装了凭证就带着它请求 `GET /v1/models`：先装 `~/.seek/opencode-catalog.json` 里的缓存（24h 内有效；最多容忍 7 天陈旧），再后台刷新一次。刷新成功后菜单、成本估算、`/compact` 阈值都跟着换新——厂商新上的模型不用等发版；被下线的模型也会自动从菜单消失。抓取失败、超时、403、坏 JSON、缓存损坏一律**静默退回编译期基线**，不阻塞启动、不影响推理。`SEEK_OPENCODE_CATALOG=off` 可整体关闭（完全离线）；TUI 里 `/model refresh` 可手动刷新一次。目录喂菜单/成本/上下文/**视觉与文档能力 grant**，**不进 system prompt**，因此不影响前缀缓存。
- **客户端识别**：OpenCode 通过请求头识别第三方客户端——seek 会自动发送 `User-Agent: seek/<version>` 和每会话稳定的 `x-opencode-session: <会话id>`（主会话与子代理各持各的 id）。缺 `x-opencode-session` 会被网关直接 `400 MissingSessionID` 拒掉；UA 是通用 SDK 名时按文档可能退化成按 token 扣账户余额。
- **浏览器登录怎么工作**：`seek auth opencode` 走 OpenCode Console 的 OAuth 设备码流程（注册一个 `client_name=seek/<version>` 的动态客户端 → `POST /auth/device/code` → 你批准 → `POST /auth/device/token`）。拿到的是 `st_…` access token（**30 天**）+ `rt_…` refresh token，存 `~/.seek/opencode-auth.json`（**0600**，和 `config.json` 分开：这是机器凭证不是用户配置，`--logout` 能单独删掉）。access token 打网关时**必须同时带 `x-org-id`**（工作区 id，登录时自动从 `GET /api/user/workspaces` 发现；没有这个头网关回 403 `Workspace selection is required`）。token 到期前 5 分钟自动 refresh 并回写文件；refresh 失败会明确提示重跑 `seek auth opencode`，不会静默用一个死 token。`--status` 看当前登录，`--logout` 先服务端撤销再删本地文件，`--org <id>` 用于账号下有多个工作区时指定计费对象。**批准页显示 "Unknown client" 是正常的**：console 的设备页只认四个写死的 client_id（`opencode-cli` / `opencode-console-cli` / `opencode-desktop` / `opencode-ios`），第三方客户端一律显示 Unknown，我们的 `client_name` 只对 `/oauth/authorize` 授权码路径生效。
- **免费模型**：官方定义是「`opencode` / `opencode-go` 池里 input price 为 0 的模型」——同一个网关、同一把 key，只是不计量（`go.monthly_usage: null`），seek 的报价卡也是 $0，选它跑出来的成本显示就是 `$0`。它们都有各自的限速与地区/训练条款；工作区若设了 `OPENCODE_DISABLE_FREE_MODELS=1`，选中会在请求时收到 `Model unavailable` 这类带内错误——不是静默回退。
- **隐私**：Go 计划默认屏蔽「用请求训练模型」的付费端点（详见官方文档）。

注意：状态栏里该车道显示的美元成本是按官方 per-token 牌价的**估算展示**（订阅本身不按 token 计费）。

### OpenDesign Cloud 订阅车道（`--provider=opendesign`）

[OpenDesign](https://open-design.ai/pricing/) Go 档是 $10/月（首月 $8）的订阅，额度按月**发放**、与桌面端共用：**每月最高 $120**，同时压着 **7 天 $30** 与 **5 小时 $10** 两个窗口——和 OpenCode Go 一样不按 token 扣费，扣的是「等值牌价 × 扣减倍率」。

- **Key 获取**：登录 [open-design.ai/cloud/api-keys](https://open-design.ai/cloud/api-keys) 建一把 key（形状固定为 `sk-amr-` + 32 位 + `-`）。注意**不是** `~/.amr/config.json` 里那份（那是桌面端 `vela login` 的机器凭证，`vela_ctrl_…`，走的是另一个域名 `amr-api`，管套餐/钱包/额度窗口，seek 不碰）。`export OPENDESIGN_API_KEY=...` 或写 `providers.opendesign.api_key`，首启向导也可直接选。
- **端点**：`https://amr-link.open-design.ai/v1/chat/completions`（OpenAI Chat Completions 协议；`OPENDESIGN_BASE_URL` / `providers.opendesign.base_url` > `--base-url` > 默认，优先级 env·config > flag）。同一个 base 还提供 `/responses`（OpenAI Responses）与 `/messages`（Anthropic Messages）三种协议，**每个模型三种都支持**（实测逐个 POST 过）；seek 只走 Chat Completions，因为兼容适配器只说这一种。请求头只需 `Authorization: Bearer sk-amr-…`——**没有** `x-opencode-session` 这类路由头要求。
- **默认模型**：`deepseek-v4.1-flash`（1M ctx · vision）。想省额度也可以用 eco / flash 系模型（如 `deepseek-v4.1-flash-eco`、`kimi-k3.2-flash`、`kimi-k3.2-flash-eco`），`/model <id>` 直接切。
- **可选模型**：`pricing.OpenDesignModels` 是唯一名单，TUI `/model` 与 ACP `session/new` 下拉都渲染它，共 43 个（2026-12-28 复核）：
  - DeepSeek / Kimi / GLM：`deepseek-v4.1-flash` / `-eco` / `deepseek-v4-pro`、`kimi-k3.2-flash` / `k3.2-flash-eco` / `k3` / `k3.1-pro`、`glm-5.3-flash` / `5.3-flashx`；
  - Claude：`claude-haiku-5.5`、`claude-opus-4.8` / `opus-5`、`claude-sonnet-5` / `5.5` / `5.6`；
  - GPT：`gpt-5.6-luna` / `5.6-sol` / `5.6-terra`、`gpt-6-luna` / `6-sol`、`gpt-6.1-sol` / `6.1-terra`、`gpt-6.2-sol`；
  - 其余：`grok-4.5` / `4.6` / `4.7`、`qwen3.7-max` / `qwen4-max`、`hy4` / `hy4-flash` / `hy4.1-flash`、`minimax-m3.1-flash` / `m4`、`mimo-v2.6-flash` / `pro`、`muse-ember-1.0` / `1.1`、`muse-spark-1.3`、`muse-wonder`、`seed-2.1-lite` / `2.1-pro` / `2.1-turbo` / `2.2-turbo`。
  名单来自**用 key 读到的** `GET https://amr-link.open-design.ai/v1/models`，并逐个真发过 Chat Completions 请求确认 200。**没进来**的几类：①当前 workspace 额度不覆盖、实测回 `402 model_funding_unavailable` 的模型（`claude-fable-*`、`claude-opus-5.5` / `5.6`、`gpt-6*-astra`）——充值后 `/model <id>` 仍可手切；②`deepseek-v4-flash` / `deepseek-v4-flash-vision-exp` 与带日期的快照别名（`-1214`）——价卡或别名不该占菜单位；③`glm-5.2`（老版本）、`glm-5.4`（网关标 text-only，实测收不到图片）、`kimi-k2.7-code`（已从主流菜单退役，仍可手切）。
- **额度扣减倍率**（只影响「吃掉多少 $120」，不影响 seek 显示的成本估算）：倍率由厂商按版本动态调整（`GET https://amr-api.open-design.ai/api/v1/public/model-prices` 的 `apiWalletRate.multiplier`，2026-12-28 读到 V4.1 Flash 0.2×、V4.1 Flash Eco 0.35×、Kimi K3.2 Flash 1.0×、多数 Claude/GPT/Grok 0.95×）。状态栏的美元数是**按牌价算的等值展示**，和 OpenCode 车道同口径。
- **图片**：菜单里绝大多数模型网关声明支持图片输入（`modelcap.Vision` 已按 2026-12-28 网关 `input_modalities` + 实测收录；`kimi-k3.2-flash` / `-eco` 实测识图通过）。**例外**：`deepseek-v4.1-flash-eco` 网关 metadata 写 text-only 但实测能吃图（已收录）；`glm-5.4` 网关标 text-only 且实测收不到图片（因此只进了 OpenCode 菜单、没进 OpenDesign 菜单）。
- **文档（PDF）**：claude-haiku-5.5 / glm-5.3-flashx / gpt-6-luna 实测能读 `file` part；`deepseek-v4.1-flash` **会静默丢弃** `file` part（回一个 200 但答"没有附件"）。seek 的能力表按 wire id 索引，该 id 在 OpenCode 车道是真支持文档的，因此这里共享了那条「是」——这是已知车道歧义，见 `docs/pitfalls/llm-provider-quirks-m6/`。
- **与 OpenCode 车道的 id 冲突**：两条订阅车道的菜单高度重叠（deepseek-v4.1-flash、deepseek-v4-pro、glm-5.3-flash、minimax-m3.1-flash、mimo-v2.6-* 等），wire id 相同。seek 的价目/上下文/能力表都按 wire id 索引，只能复用一张卡：2026-11-24 逐 id 核对后，共享 id 的牌价基本一致，唯一偏差是 `glm-5.3-flash`——编译卡是 OpenCode 车道的 2× 峰时价，OpenDesign 列表价是它的一半，即成本显示高估 2×（订阅本身不按 token 计费，与其它防御性牌价同姿势）。另一个已知瑕疵在显示层：`modelcap.LaneOf` 会把共享 id 判给 OpenCode（旧主张优先），所以 `--provider=opendesign` 跑共享 id 时 web 顶栏的车道 chip 显示 OpenCode。
- **子代理路由**：`opendesign` **已**进 `agent` 工具的 provider 枚举（`internal/subagent/routing.go` 的 `ProviderOpenDesign`）。两条订阅车道在路由表里的条目就是各自的**整张菜单**（`pricing.OpenDesignModels` / `pricing.OpenCodeGoModels` — 与 ACP 下拉、TUI `/model` 同一份切片），因为网关车道的可路由集合就是它的菜单：手挑子集会拒掉选择器明明在卖的 id，而每一条被拒的跨车道提示都会变成死胡同（c_tnzudu）。第一梯队条目仍是**精选**：GLM 车道能服务的 id 多于它的默认值，而官方 DeepSeek API 的接受名单是封闭的两个 id（它自己的 400 文案写着 "The supported API model names are deepseek-flash, deepseek-v4-pro"），所以 `deepseek` 条目收 `deepseek-flash` + `deepseek-v4-pro`。两条车道共用多个 wire id（deepseek-v4.1-flash、deepseek-v4-pro、minimax-m3.1-flash 等），因此路由校验的是 **(provider, model) 这一对**：同一 id 在两条车道条目下都合法，点名 provider 才决定走哪个网关。只给模型名时的推断先问 `modelcap.LaneOf`（唯一车道权威，共享 id 按旧主张判给先有的那条车道，显示面与路由同一答案；`deepseek-v4-pro` 因价目卡属于一线而判给 deepseek），再退回路由表（显式顺序 deepseek → glm → opencode → opendesign，不受 map 遍历顺序影响）。跨车道拒绝只在「照做真的能通」时才给 `pass provider=X` 提示——指向的条目若没收录该 id（例如只靠前缀被判定的自由格式 id），提示会改口陈述事实而不给假建议。缺 key 的车道不会出现在表里（"显式命名 + key 存在"才路由），命名了却没 key 时 spawn 报结构化错误，绝不静默回落到父车道。配置示例：`{"agents": {"explore": {"provider": "opendesign", "model": "deepseek-v4.1-flash-eco"}}}`。

**症状对照 / symptom → fix**

| 症状 | 根因 | 修法 |
|---|---|---|
| `401 {"code":"invalid_api_key"}` | key 打错了 / 用的是 `vela_ctrl_…` 控制面 key | 回 [api-keys](https://open-design.ai/cloud/api-keys) 重建 `sk-amr-…` |
| `401 {"code":"missing_api_key"}` | 没带 `Authorization` 头（key 没解析出来） | 检查 `OPENDESIGN_API_KEY` / `providers.opendesign.api_key` |
| 回 200 但模型答"没有附件"/忽略图片 | PDF `file` part 在 `deepseek-v4.1-flash` 上被网关静默丢弃 | 换 `claude-haiku-5.5` / `gpt-6-luna` / `glm-5.3-flashx` 处理文档 |
| 403/404 且响应里像 HTML | 打到 `open-design.ai` 官网或 `amr-api` 控制面了 | 端点必须是 `amr-link.open-design.ai/v1/chat/completions` |
| 额度消耗比预期快 | 0.5× 倍率是按**牌价等值**扣的，$120 额度 ≈ $240 牌价用量 | 换 `deepseek-v4.1-flash-eco`（0.27×）做批处理 |

### 后台记忆车道（`providers.memory`）

写侧记忆管线——自动 dream、`memory_observe` / `/distill` 的落盘、skill 蒸馏（自动路径与 `/distill`）、以及 CLI 的 `seek -dream`——**默认不走自有 DeepSeek 的按 token 计费 key**，而是走 OpenDesign 订阅网关（默认 `deepseek-v4.1-flash-eco`）。理由与无人值守 eval 同一条常设规则：后台无人看着的活儿不该偷偷烧计量 key。聊天车道用哪个 provider 都不影响它——管线不再依附 `dsClient`。

解析优先级（与 GLM/OpenCode/OpenDesign 的端点先例同形：env > config > 编译期默认）：

| 项 | 优先级（高 → 低） |
|---|---|
| base | `SEEK_MEMORY_BASE_URL` > `providers.memory.base_url` > OpenDesign 网关 |
| key | `providers.memory.api_key` > `providers.opendesign.api_key` |
| model | `SEEK_MEMORY_MODEL` > `deepseek-v4.1-flash-eco` |

```json
{
  "providers": {
    "memory": {
      "api_key": "<可选：与聊天车道分开计费时填>",
      "base_url": "<可选：指向任意 OpenAI 兼容网关>"
    }
  }
}
```

- 默认模型刻意**不是** `deepseek.ModelV41Flash`——它的 id 不在 V4.1 的 thinking 名单里，wire 上是一个干净的 OpenAI chat-completions POST，没有网关需要对账的 `thinking` 字段。
- **ACP 会话刻意排除**（写静默）：bot/嵌入式会话不得把偏好蒸馏进用户的 `soul.md`。
- 换回自有 key 也行：`providers.memory.base_url` 指到 DeepSeek、`SEEK_MEMORY_MODEL` 设成 Flash（model 只有 env 覆盖，没有 config 字段），但那就等于放弃这条常设规则。

### 切换默认 Provider

```bash
# 通过环境变量临时切换
DEEPSEEK_API_KEY=sk-xxx seek

# 通过 --provider 标志
seek --provider anthropic

# 在配置文件中设置默认
# 编辑 ~/.seek/config.json 设置 default_provider 字段
```

---

## 4. 首次运行向导 / First-run wizard

首次运行 seek 且未配置 API 密钥时，会自动启动交互式向导：

1. 检测已设置的环境变量
2. 提示选择 provider
3. 输入 API 密钥（或确认使用已检测到的环境变量）
4. 写入 `~/.seek/config.json`

### 4.1 已有其它车道的 key 时补 key / Only one lane is keyless

向导只在**所有** provider 都没有凭证时才会出现（`shouldTriggerWizard` 逐项扫 env + config），所以已经存了一把 DeepSeek key 的机器**永远**看不到它。补 key 有两条可达入口：

```bash
seek auth                                  # 每行道一条：谁有 key、来自 env 还是配置文件、opencode 是否已登录
seek auth opendesign                       # 就地粘贴/替换该车道的 key（deepseek … opendesign、glm 全支持）
seek --provider=opendesign                 # 交互式终端里等价：缺 key 就地提示粘贴，成功后继续本次启动
```

- `seek --provider=X` 的**就地提示只在交互式启动时出现**（真终端 + TUI 车道）；`-p` / `--json` / `--rpc` / `benchmark` / `acp` / `goal` / `autopilot` / 管道 stdin / **`< /dev/null`** 一律保持原来的单行报错 + 非零退出码，不会挂在一个等人贴 key 的提示上（无人值守车道没有人在看）。判据是 isatty，不是「stdin 是字符设备」——`/dev/null` 是字符设备却没有人在敲键盘。
- `seek auth <车道>` 与就地提示走同一条保存路径（`config.SetKey` + `config.Save`），**都不改 `default_provider`**：补一把 key 不是「把这台机器的默认车道换过去」的声明，那是向导的活。`opencode` 例外地仍走浏览器登录（`seek auth opencode`），key 永远优先于已存的登录。
- `seek auth <车道>` 也只吃交互式终端：管道/CI 里它会直接失败并点名该车道对应的环境变量（脚本该走 `export XXX_API_KEY=...`，env 本来就压过配置文件），绝不挂在读 stdin 上。`seek auth`（看状态）与 `seek auth opencode --status` 不需要 TTY。
- `seek auth` 无参数时只读不写，可以当诊断用：env 里的 key 压过配置文件里的 key（`config.KeyFor` 的既有优先级），所以 401 时要先确认到底是哪一个来源在生效；在 `seek auth <车道>` 里导出着该车道的 env 变量时，粘贴前会先提醒「env 压过刚存的文件」。
- `seek auth help` 是这条命令的独立帮助（用法 + 支持的 key 车道 + opencode 的 flag 面）。

---

## 5. 其他配置 / Other settings

### 建议回复（Suggest Reply）

控制是否在对话中显示 AI 预测的下一条回复：

```json
{
  "suggest_reply": false
}
```

缺省为 `true`。设为 `false` 完全禁用。

### 推送通知

将 cron 任务完成、autopilot 结果、长时间交互回合的结束通知推送到手机。配置方式见 [guide-webhooks.md](guide-webhooks.md)。

### 模型安全校验（`safety_check`）

```json
{
  "safety_check": "high"
}
```

- **默认关**。开启后 DeepSeek 对模型的输入输出过一遍安全审核，命中风险时拒答（`finish_reason: "refusal"`）。seek 把拒答记为 assistant 消息的 in-band 标记 `[safety: 拒答（safety_check 命中）]`，**回合正常结束**——不报错、不重试、不中断会话。
- 只认 `"high"` 一档（官方目前只提供这一档）；缺省 / 空 / 其它值一律视为关。
- **会话启动时读取一次**，不支持对话中切换：该值随每个请求体发送，中途改动会改变请求字节、击穿前缀缓存（与 `/lang` 同纪律）。
- 仅对 DeepSeek 车道生效；其它 provider 忽略此键。子代理继承本设置（落在 DeepSeek 车道的子代理请求同样带上）。
- 自用默认关的理由：拒答会削弱 agent 在安全研究、漏洞分析等合法任务上的能力，并增加延迟；seek 自身没有对外服务义务。
- **合规注记**：若你**对外提供服务**（把 seek 接进面向他人的产品或服务），开启本参数、并承担内容安全审核、大模型登记、AI 生成内容标识等义务，属于**你（服务运营者）的法定义务侧事项**——seek 只提供这个开关，不承担审核或合规责任。

### 子代理类型路由（`agents` 段）

给子代理类型设**默认路由**，免得每次 `agent` 工具调用都带 provider/model 参数（feature-orchestration.md D6/D14）：

```json
{
  "agents": {
    "explore": { "provider": "glm", "model": "glm-5.3" },
    "plan":    { "effort": "low", "max_turns": 40 }
  }
}
```

- 键 = 类型名（内置 `general-purpose` / `explore` / `plan`，或文件定义的自定义类型）；值只允许路由旋钮 `provider` / `model` / `effort` / `max_turns`，空 = 继承。
- **config 只换脑子不换权限**：工具集、prompt、workflow 不能在这里改——那些属于 `agents/*.md` 定义文件（见 [guide-subagent.md](guide-subagent.md)）。
- 优先级：内置默认 < config 段 < `agents/*.md`（同名时文件层直接压过 config）。未知键名启动时警告并忽略（前向兼容）。
- `seek agents list` 可查看合并后的注册表（project > user > config > builtin）。

### 设置写口（`/rpc settings/set`）

`seek serve --frontend=web` 的 `/rpc` 上有一对方法：`settings/get`（只读快照）与 `settings/set`（写口，c_rek5gq）。写口只接受**白名单键**，params 是**平铺对象**，嵌套用点号：

```json
{"model": "deepseek-flash", "temperature": 0.2,
 "auto_compact.at_tokens": 350000,
 "serve.max_concurrency": 6, "serve.web_addr": "127.0.0.1:8790",
 "serve.yolo": true, "serve.projects": ["/path/to/project"]}
```

- **响应带生效面**：`{applied, live, restart}`。`live` = 下一条消息即生效（`default_provider` / `model` / `temperature` / `auto_compact` —— 服务端每条消息派生的 `seek -p` 子进程启动时重读 config.json；长驻的 `seek acp` 只在启动时读，`auto_compact` 对它要重启才生效）；`restart` = 需重启 `seek serve`（`serve.max_concurrency` / `serve.yolo` / `serve.web_addr` / `serve.projects`）。
- **白名单外的键一律 `-32602` 拒绝并点名**，不静默忽略；同一个调用里混入未知键则整次拒写。
- **校验**：provider 必须是现有车道名；`temperature ∈ [0,2]` 或 `null`（null = 文件里去掉该键，请求体不发 `temperature`，前缀缓存口径）；`serve.max_concurrency` 为 `1..16` 或 `0`（= 执行器默认）；`serve.web_addr` 走与监听同一个 loopback/tailnet 校验闸；`auto_compact` 阈值 ≥ 1000 tokens 或 `(0,1]` 比例；`serve.projects` 必须是**存在的绝对路径**。被拒的调用**不落盘**（文件字节不变）。
- **未知键零损失**：写口按 `map[string]json.RawMessage` 读原文件、只改白名单键、再写回 —— 本版本不认识的顶层键与 `serve` 子键原样保留（不走 `Load→Save`，那条路会把它们抹掉）。原子写与 0600 复用 `config.Save` 的 tmp+rename 形制。
- **写面鉴权**：`/rpc` 走 §5.2 写面闸 —— 浏览器登录态（cookie + 页面钥匙）必须带同源 `Origin`（或 `X-Seek-Token`），否则 403 且不落盘；`?token=` / `Bearer` 的脚本面自带 token，无需 Origin。
- 一处已知口径：`model` / `temperature` 的 `live` 是**真的**——executor 不再把 serve 启动快照当旗标传给子进程（c_rek5gq 返工删掉了那两个字段与两处 argv 追加），每个子进程自己重读 config.json。**准确的语义差**：`model` 是**新对话的默认模型**；`-resume` 进入一个已有会话时，会话粘住的模型压过 config（cmd/seek 的既有规则：flag 缺席 → loaded.Session.Model → config.model → 车道默认），老对话的模型由 composer 的 chip（binding 级 `--model`）来换。

### No-remote 守卫（`remote_guard` 段）

`remote_guard` 控制「no-remote 守卫」——那条拒绝 `git push` / `gh pr create` 这类**远程变更**的 bash 命令闸（`internal/autopilot/guard.go`，best-effort 字符串匹配，不是安全边界）。守卫的**默认姿态属于车道**，因为「有没有人在场」是车道的属性，不是某张正则表的属性（c_wi7hzl）：

| 车道 | 默认 | 为什么 |
|---|---|---|
| `acp`（`seek acp` + `SEEK_ACP_YOLO=1`） | **不拦** | 人就在编辑器里，push 往往是用户当场的下一步；拦下来只会教模型绕过闸（2026-11-19 / c_wi7hzl 两轮同族摩擦） |
| `goal`（`seek goal run`） | 拦 | 无人值守，只产出本地 commit 等人 review |
| `autopilot`（`seek autopilot run`） | 拦 | 同上（PRD §4 D2） |
| 其它/未知车道 | 拦 | fail closed：没听说过的车道不能悄悄继承最松姿态 |

要改：在 `~/.seek/config.json` 里按车道开关，或追加自定义正则（企业 CA / 自建 git 网关）：

```json
{
  "remote_guard": {
    "lanes":  { "acp": true, "autopilot": true },
    "append": [
      { "pattern": "git\\s+lab-push", "refusal": "does not push to the corporate GitLab" }
    ]
  }
}
```

- `lanes` 的键是车道标签（`acp` / `goal` / `autopilot`）；**只写你要改的车道**，没写的车道保持上表默认。`false` = 该车道不挂守卫。守卫同时挂在主 agent 和它派出的子代理的 bash 上，一个开关管两边。想恢复 ACP 车道旧行为，写 `"acp": true` 即可。
- `append` 是**纯追加**：内置四条正则不能被配置文件删掉——「守卫不再拦 git push」永远意味着车道被关了，而不是表被截断。`pattern` 是 Go/RE2 正则，`refusal` 会拼进拒绝文案（空 = 一句通用话）。写坏的正则启动时报警并跳过，不会让 bash 瘫痪。
- `$SEEK_REMOTE_GUARD` 为一次性覆盖（CI / 临时启动用），格式 `<lane>=<on|off>` 逗号分隔，例如 `SEEK_REMOTE_GUARD=autopilot=off,acp=on`；优先级 **env > config > 编译期默认**。无法解析的 token 报警并忽略，不回退猜测。
- 守卫是**启动期姿态**，会话中不翻转（与 `SEEK_ACP_YOLO` / `safety_check` 同纪律）；改配置后要新开进程。
- 拒绝文案本身不随配置变（三要素：best-effort 非安全边界、点名的车道、授权由人自己执行——c_ajza7r 定稿）。被拒时模型该做的是把命令交回终端/脚本，而不是换个写法躲匹配。


### 跨机器可复现（`--isolated` / `--memory`）

同一命令在两台机器上请求字节不同，来源是四样机器本地状态渗进 system prompt：skills、MCP servers、项目 AGENTS.md、记忆（M/L）。两个开关把它们管起来（judge-engine PRD §2.2 缺口②③）：

```bash
seek --isolated                    # 一把关：skills + MCP + AGENTS.md + memory 全不加载（蕴含 --memory=off）
seek --memory=off                  # 只关记忆（M/L 不加载、无 memory 工具）
seek --memory=ro                   # 只读记忆：L+M 照常进提示词、memory_recall 可用，零写回
seek --memory=rw                   # 默认，历史行为不变
seek --no-save --memory=ro         # judge 车道典型配置：不留会话垃圾，但带上口味记忆
```

- **`--isolated` 与 `--memory=ro|rw` 互斥**（exit 2）：隔离的意义就是没有环境状态进提示词，不能与加载记忆的模式同用。
- `--no-save` 已收窄为**只管 transcript 落盘**，不再连带关记忆链。
- 所有默认值不变（不加开关 = 行为与历史逐字节等价）；标志细节见 [guide-commands.md](guide-commands.md)。

## 6. CLI 参考 / CLI reference

```bash
# 查看当前配置
seek --help              # 子命令清单 + 所有 CLI 标志
seek <command> help      # 单个子命令的详细帮助（如 seek serve help）
seek --provider <name>   # 临时指定 provider

# 常驻控制平面 + 内置浏览器工作台
seek serve --frontend=web      # 监听 127.0.0.1:8790，启动时把带 token 的 URL 打到 stderr
seek serve --frontend=web -h   # -h/--help 放在标志之后同样有效

# 环境变量（最高优先级）
export DEEPSEEK_API_KEY="sk-..."
export ANTHROPIC_API_KEY="sk-ant-..."
export OPENAI_API_KEY="sk-..."
export GEMINI_API_KEY="..."
```

### 持久化路径

| 平台 | 配置文件路径 |
|------|-------------|
| Linux / macOS | `~/.seek/config.json` |
| Windows | `%USERPROFILE%\.seek\config.json` |

> 可通过 `$SEEK_HOME` 环境变量覆盖 `~/.seek` 的位置。
