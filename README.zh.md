<p align="center">
  <img src="examples/hero.svg" alt="seek：无头编程 agent 引擎。单个二进制，用 JSONL 或 ACP 驱动。" width="820">
</p>

<p align="center">
  <strong>无头编程 agent 引擎。由脚本、CI、编辑器或调度器拉起，在你的仓库里干活，用程序能解析的事件流交回结果。</strong>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/license-MIT-f5a623?style=flat-square" alt="MIT">
  <img src="https://img.shields.io/badge/CI-race--tested-2ea043?style=flat-square&logo=github&logoColor=white" alt="CI">
  <img src="https://img.shields.io/badge/release-v0.18.0-f5a623?style=flat-square" alt="release">
  <img src="https://img.shields.io/badge/platforms-macOS%20%C2%B7%20Linux%20%C2%B7%20Windows-2b2b32?style=flat-square" alt="Platforms">
  &nbsp;·&nbsp; <a href="README.md">English</a>
</p>

seek 是单个静态 Go 二进制，下载约 6 MB。有人调用它就启动，干完就退出。没有常驻进程，不需要 Python 或 Node 运行时，没有 telemetry，也没有 seek 自营的后端。模型 key 用你自己的；默认走 DeepSeek，这也是调得最细的一家。

驱动它有两种方式：

| 你手上是 | 运行 | 得到 |
|---|---|---|
| 脚本、CI 任务、批处理 | `seek --json -p "<任务>"` | stdout 上每行一个 JSON 事件，外加退出码 |
| 编辑器或 agent 调度器 | `seek acp` | 走 stdio 的 [Agent Client Protocol](https://agentclientprotocol.com) |

---

## 快速开始

```bash
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
ARCH=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
VER=$(curl -fsSL https://api.github.com/repos/whyiyhw/seek/releases/latest | sed -nE 's/.*"tag_name":[[:space:]]*"v([^"]+)".*/\1/p')
sudo mkdir -p /usr/local/bin
curl -fsSL "https://github.com/whyiyhw/seek/releases/download/v${VER}/seek_${VER}_${OS}_${ARCH}.tar.gz" \
  | sudo tar -xz -C /usr/local/bin seek

export DEEPSEEK_API_KEY=sk-...
cd your-project
seek --json -p "找出 ./auth 里不稳定的测试，说明它为什么失败"
```

这条命令能读项目、能改项目里的文件。在你放行之前，它不能跑测试，也不能执行大多数其他 shell 命令（见[权限](#不问你就能做什么)）。

在 CI 里请把 `VER` 写成固定版本，不要每次查询最新版。不想每次 export key，可以运行一次 `seek auth deepseek` 把它存下来。Windows 见 [`docs/guide-windows.md`](docs/guide-windows.md)。升级用 `seek --upgrade`，会校验 checksum。

---

## 用脚本驱动

`seek --json -p` 把事件写到 stdout，诊断信息写到 stderr。节选输出：

```jsonl
{"type":"agent_start","model":"deepseek-flash"}
{"type":"tool_start","id":"call_1","name":"read","args":"{\"path\": \"auth/login_test.go\"}"}
{"type":"tool_end","id":"call_1","name":"read","result":"…","bytes":2114}
{"type":"text_delta","delta":"这个测试依赖…"}
{"type":"agent_end","prompt_tokens":…,"cache_hit_tokens":…,"finish_reason":"stop","turns":2,"session_id":"…"}
```

**退出后要看两样东西。** 退出码：`0` 表示这次运行结束了，`1` 是出错，`2` 是用了不认识的参数。运行中的错误同时会发一条 `error` 事件；启动前的错误（比如没有 key）只写 stderr。撞到上限也会退出 `0`，所以还要看 `agent_end` 那一行的 `finish_reason`：`stop` 是正常结束，`max_turns`、`wall_clock`、`token_budget` 表示被上限截断。

跑测试需要 shell 权限，所以下面的例子用了 `--yolo`。它会放行**任何**命令、项目外的文件访问和 `git push`。请在用完即弃的容器或 CI 任务里运行，不要带上你不愿意交给陌生脚本的凭证。

```bash
seek --json --yolo --max-wall-clock 20m -p "修好 ./auth 下失败的测试" > run.jsonl || exit 1
test "$(jq -r 'select(.type=="agent_end") | .finish_reason' run.jsonl)" = stop
```

| 想做什么 | 用什么 |
|---|---|
| 给一次运行设上限 | `--max-turns`（默认 200）、`--max-wall-clock`（2h）、`--max-total-tokens`（1 亿） |
| 接着上次继续 | `--resume <session_id>`。用 `--yolo` 跑过的会话，续跑时仍是 `--yolo` |
| 不让本机的 skill、MCP server、`AGENTS.md`、记忆进提示词 | `--isolated` |
| 限制可用工具 | `--tools read,grep` |
| 由你的程序来审批 | `--approval-stdin`：请求以事件发出，你在 stdin 上回答 |
| 传很长的提示词 | `seek --json < prompt.txt`。带了 `-p` 时，管道输入会被忽略 |

事件类型是稳定契约，完整列表见 [`docs/guide-commands.md`](docs/guide-commands.md)。

---

## 用编辑器或调度器驱动

任何 ACP 客户端都能拉起 `seek acp`。在 [Zed](https://zed.dev) 的 `settings.json` 里加上下面这段，`command` 写 `which seek` 给出的完整路径：

```json
{
  "agent_servers": {
    "seek": { "command": "/usr/local/bin/seek", "args": ["acp"], "env": { "DEEPSEEK_API_KEY": "sk-..." } }
  }
}
```

从桌面启动的应用读不到你在终端里 export 的 key。如果已经用 `seek auth deepseek` 存过 key，`env` 留空即可。

[Paseo](https://github.com/getpaseo/paseo) 这类 agent 调度器用同样的命令、参数和环境变量。每个项目起一个进程，并在该项目目录下启动。

| 方面 | 支持情况 |
|---|---|
| 会话 | 新建、列表、取消，以及带完整历史回放的载入。一个进程可以持有多个会话，同一时刻只跑一个回合 |
| 输入 | 文本、图片、内嵌文件。回合进行中发来的消息会直接影响当前回合 |
| 审批 | 有风险的动作交给客户端决定：允许或拒绝，仅此一次或本会话内一直有效。10 分钟没有回应按拒绝处理 |
| 控制项 | plan 模式（方案批准前只读）、模型、思考强度、上下文长度 |
| 工具 | 接入客户端传来的 MCP server（stdio 和 HTTP）。客户端提供终端时，shell 命令在它的终端里执行 |
| 回合结束 | 每个回合都会报告停止原因，调度器能分清是正常完成、撞到上限还是出错 |

`seek acp` 不接受命令行参数，用环境变量配置：

| 变量 | 作用 |
|---|---|
| `SEEK_ACP_PROVIDER`、`SEEK_ACP_MODEL`、`SEEK_ACP_EFFORT` | 选 provider、模型、思考强度 |
| `SEEK_ACP_MAX_TURNS` | 限制一个回合内的步数 |
| `SEEK_ACP_PERMISSION_TIMEOUT` | 等审批多少秒后按拒绝处理（默认 600） |
| `SEEK_ACP_YOLO=1` | 不再请求审批。只用于受信机器上的无人值守场景 |
| `SEEK_ACP_ASK_TIMEOUT` | 模型向你提问时等多少秒（默认 600）。无人值守时请调小：`SEEK_ACP_YOLO` 不会跳过提问 |
| `SEEK_ACP_LOG` | 把原始协议流量写进文件，供排查用 |

完整指南：[`docs/guide-zed.md`](docs/guide-zed.md)。

---

## 不问你就能做什么

seek 能读写项目内的文件（plan 模式下只能读）。修改 `.git` 或 `.hg` 文件夹里的内容按项目外处理。其余取决于你怎么启动它。

> **v0.18.0 及更早版本比下表宽松。** 在这些版本里，`grep` 和 `list_dir` 在任何模式下都能读项目外的文件，而且不会询问；`git` 工具和那几条安全命令的过滤更松；允许修改 `.git` 和 `.hg` 里的内容；在 `goal run` 下，拦 push 管不到子代理。这些都已在 `main` 上修好，会随下一个版本发布。

| 启动方式 | shell 命令 | 项目外的文件 | `git push` |
|---|---|---|---|
| `seek -p` | 拒绝，`go vet`、`which` 等少数安全命令除外 | 拒绝 | 拒绝 |
| `seek acp` | 问客户端，上述安全命令除外 | 问客户端 | 问客户端 |
| `seek -p --yolo`，或带 `SEEK_ACP_YOLO=1` 的 `seek acp` | 允许 | 可读可写 | **允许** |
| `seek goal run`、`seek autopilot run` | 允许 | 可读可写 | 拒绝（靠文本匹配） |

动作被拒不会中断运行：模型会收到原因，然后继续。

无人值守之前，先知道这几件事：

- **这些规则是护栏，不是安全边界。** 文件工具（`read`、`grep`、`list_dir`、`edit`、`write`）遵守上表。内置的 `git` 工具和那几条安全命令不经询问就会执行，只做了过滤，而且能触及项目之外、能联网。不要指望 `seek -p` 或 plan 模式能关住一个被恶意内容误导的模型。处理不可信的代码或提示词时，请用不含机密的容器。
- **沙箱默认关闭，而且只管 shell 的写入。** 在 `~/.seek/config.json` 里写 `"sandbox": {"enabled": true}` 后，在不询问的那几种模式下，内核会把 shell 命令的写入限制在项目目录和系统临时目录（macOS 用 Seatbelt，Linux 用 Landlock）。seek 仍然能读你能读的任何文件、能联网，也能用自己的文件工具写到项目外。[指南](docs/guide-sandbox.md)
- **autopilot 会给子任务自动开沙箱**，限 macOS 和 Linux 5.13 及以上。在 macOS 上，子任务的 shell 命令同时会断网，`npm install` 这类步骤会失败。Windows 没有沙箱，子任务之间只靠 git worktree 分开。
- **拦 push 是为了方便，不是安全边界。** 它只匹配 shell 命令的文本，别的都不管，所以可以被绕过。如果误推会造成损失，就不要给这个进程能推送的凭证。[配置](docs/guide-config.md)

---

## 更长的任务

| 命令 | 做什么 |
|---|---|
| `seek goal run "<条件>"` | 一直干到模型判定条件达成，或撞到上限。只支持 DeepSeek：配置里的 `default_provider` 不能指向别家。[指南](docs/guide-goal.md) |
| `seek autopilot run "<目标>"` | 把目标拆成任务，在多个 git worktree 里并行执行，提交到本地。由你审阅并推送。[指南](docs/guide-autopilot.md) |
| `seek cron create …` | 借 launchd、systemd 或任务计划程序定时跑任务，需要先做一次设置。[指南](docs/guide-cron.md) |
| `seek judge --rubric <文件>` | 按你的评分标准批量判读 JSONL，`--max-cost` 到顶即停。[指南](docs/guide-commands.md) |

`goal run` 和 `autopilot run` 跑完就退出 `0`，**目标没达成也一样**。要看它们的输出：`goal run` 会打印 `goal met (…)` 或 `goal stopped (…)`，`autopilot run` 会逐个任务报告。`judge` 则用退出码表示：`0` 每行都判完，`1` 有些行失败，`2` 命令写错，`3` 到达费用上限。

---

## 要花多少钱

agent 每走一步都要把全部历史重发一遍，所以账单大头是重复的输入。DeepSeek 对已缓存的输入便宜 30 到 50 倍，前提是字节完全一致。seek 就是围绕这一点设计的：工具定义在会话内不变，工具输出在写入时就裁好，历史在两步之间不改写（除非你打开自动压缩）。实测缓存命中率 95–97%。

| DeepSeek，每 100 万 token | V4.1-Flash | V4-Pro |
|---|---|---|
| 输入，未缓存 | $0.30 | $1.32 |
| 输入，已缓存 | $0.006 | $0.044 |
| 输出 | $1.20 | $3.96 |

<sub>以上为高峰价，错峰减半。高峰是工作日北京时间 09:00–12:00 和 14:00–18:00，其余时间、周末和法定节假日都算错峰。价目在 <a href="internal/pricing/pricing.go"><code>pricing.go</code></a>，每次核价的日期与来源在 <a href="internal/pricing/ledger.go"><code>ledger.go</code></a>。</sub>

一次真实运行：我们让 seek 审计并修正本仓库的文档。它跑了 120 轮、212 次工具调用，改了 33 个文件，花费 **$0.17**，缓存命中率 97.7%。录制于 v0.8，用的是 `goal` 的交互版：

<p align="center"><img src="examples/demo-goalmet.gif" alt="终端录屏：120 轮、212 次工具调用后判定目标达成，花费 $0.17" width="820"></p>

**其他 provider：** OpenAI、Gemini、GLM、OpenCode Go、OpenDesign Cloud；在命令行加 `--base-url` 还可以用任意 OpenAI 兼容端点。设好 key 并指明 provider：

```bash
GLM_API_KEY=... seek --provider glm --json -p "..."
```

ACP 下改用 `SEEK_ACP_PROVIDER`。provider 名称、key 和模型见[配置指南](docs/guide-config.md)。子代理可以用比父代理更便宜的模型。GLM Coding Plan 订阅用户需要[换一个 base URL](docs/guide-config.md)，否则扣的是充值余额。

---

## 二进制里还有什么

同一个引擎也带两个给人用的界面：终端界面（`seek`）和浏览器界面（`seek serve --frontend=web`，[指南](docs/guide-serve.md)）。

此外还有[子代理](docs/guide-subagent.md)、Agent Skills 格式的 [skill](docs/guide-skills.md)、[MCP](docs/guide-mcp.md)、[hooks](docs/guide-hooks.md)、[记忆](docs/guide-memory.md)、[checkpoint 与撤销](docs/guide-checkpoint.md)、[后台任务](docs/guide-background.md)、[图片](docs/guide-vision.md)与[文档](docs/guide-files.md)输入、[代码审查](docs/guide-code-review.md)和 [webhook](docs/guide-webhooks.md)。主要命令和参数见 [`docs/guide-commands.md`](docs/guide-commands.md)。

---

## 目前的限制

- **Anthropic 模型还不能用工具。** provider 已经有了，但运行到第一次工具调用就会报错停止。
- **没有 SDK。** 集成对象是进程本身，走 JSONL 或 ACP。
- **ACP 还不支持 `session/close`。** 关闭进程的 stdin 来结束它的会话。
- **每个 ACP 进程同一时刻只跑一个回合。** 要并行就多起几个进程。
- **Windows 没有沙箱。** 在 Windows 上打开它，seek 会拒绝启动，而不是不带沙箱照跑。

---

## 关于项目

CI 在 macOS、Linux、Windows 上带竞态检测跑测试。行为由 [eval 套件](eval/)检查，踩过的坑记在[踩坑日志](docs/pitfalls.md)。方向见 [`docs/prd/vision.md`](docs/prd/vision.md)，贡献见 [`CONTRIBUTING.md`](CONTRIBUTING.md) 和 [`AGENTS.md`](AGENTS.md)。

[MIT](LICENSE) 许可。灵感来自 [`earendil-works/pi`](https://github.com/earendil-works/pi)（MIT），归属见 [`NOTICE`](NOTICE)。

**作者：** 想了解作者的工作或谈合作，可以问 [AI 名片](https://ask.whyiyhw.com)（[A2A agent card](https://ask.whyiyhw.com/.well-known/agent-card.json)），或看[博客](https://blog.whyiyhw.com)。
