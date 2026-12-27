# 工具减法审计：internal/tools 非核心 11 包的引用面与 eval 绑定（2026-12）

> 卡片：butler `c_owui7w` · 分支 `drive/c_owui7w` · 审计日期 2026-12-06 · 基线 commit `364e7617`
> **本卡不删任何东西。** 只读审计 + 分档 + 裁剪表；不动 Go 业务代码，不动 `docs/prd` 与 `docs/pitfalls`。
> 起点：`docs/prd/v8.md` §9.2 裸核消融（2026-11-18，21 例双跑，binary `56ec735`）——只留内核五件（`read`/`edit`/`write`/`bash`/`grep`）时 pass 18→16、prompt token 76%、**花费 57%（省 43%）**（**更正，2026-12-07**：此 43% 已由 v8 §9.2 更正条（c_bf4q4x）修订——两行 token 坏账扣除后约省 27%，单遍噪声大，以 N 遍重跑为准。）本文件回答：这 43% 里有多少能从 11 个非核心包上安全地拿回来，每一刀要先解开什么。
> 每条数字都附复核命令（§1.4），任何人可在任意检出上重跑。

## 0. 结论

| 档 | 包 | 一句话理由 |
|---|---|---|
| **A 可直接退役** | `wakeup`、`websearch`、`skillinstall` | eval 零绑定、包外无承重硬耦合。`wakeup` 有 CLI 等价（`seek cron`）且真实调用 0；`websearch` 真实调用 0 但**无 bash 等价物**（下线型，非退回）；`skillinstall` 机制上可退回 `seek skill install`，但两段式安装是 PRD 指定的带闸先例——**本轮不建议动** |
| **B 先解绑 eval 再删** | `references` | 唯一 eval 绑定是一个 `record_only`、不在任何 lane 的 case 加 1 个指标提取器；真实调用 0；连带可释放 `internal/lspclient`（它是唯一消费者） |
| **C 必须保留** | `git`、`listdir`、`monitor`、`memorytool`、`skilltool`、`webfetch`、`mcptool` | 删除即能力回归：plan 模式唯一入口（`git`/`listdir`/`webfetch`）、成对能力的另一半（`monitor`）、与权限 Kind 和注入文本成对（`memorytool`/`skilltool`）、无 bash 等价物的安全闸（`webfetch`）、7 张 lane-release gate 承重（`mcptool`） |

**规模与可动份额**（实测，§2）：11 包非测试 **3,775 行**；15 个静态工具的 schema+description 合计 **19,307 字节/请求**；另有 `sysprompt` 工具清单 7 行 **3,114 字节**（占 `rootTpl` 9,559 字节的 32.6%）。A+B 里真正可动的三件（`wakeup`/`websearch`/`references`）合计 **−1,511 行**（含连带包 `lspclient` 751 与 `pkg/deepseek/search.go` 106）、**−3,938 字节/请求**——约为这 11 包前缀开销的两成。其余八成在 C 档，拿不回来。

**对 43% 的两点限定**（别把消融读成「非核心工具都该删」）：

1. 43% 是「全部非内核工具 vs 内核五件」的差，含 `plan`/`propose`/`agent`/`ask_user`/worktree 工具，不能按包分摊；且是单次双跑、单遍采样（v8 §9.2 自己的保留）。
2. 裸核车道没有 `git`/`list_dir`/`webfetch`，而这三者是内置只读子 agent（`explore`/`plan`，强制 `plan-analyze`）白名单里各自能力的**唯一**入口（§4.2）。21 例里没有一例走 plan-analyze 探索（`plan-e2e` 也不在这 21 例里，且它是 runner 例、裸核按构造无差异），所以消融对「plan 模式下少了这些工具会怎样」**零证据**。

**顺带查出、与本卡范围无关的三件事**（§7，交主会话定夺）：v8 §9.2 记作「1 张真退化」的 `tool-args-hallucination` 其实也是按构造绑定（绑的是已退役的 `think`）；`permission.KindGit` 没有任何生产者；`memory_amend` 真实调用为 0。

## 1. 口径与方法

### 1.1 范围与工具名

`internal/tools/` 下除内核五件与 plan/permission 自有件（`askuser`、`plan`、`propose`、`agent`、`enterworktree`、`exitworktree`）之外的 11 个包（「取名处」列的路径相对 `internal/tools/`）：

| 包 | 注册的工具名 | 取名处 |
|---|---|---|
| `git` | `git` | `git/git.go:45` |
| `listdir` | `list_dir` | `listdir/listdir.go:44` |
| `references` | `references` | `references/references.go:69` |
| `monitor` | `monitor` | `monitor/monitor.go:64` |
| `memorytool` | `memory_recall`、`memory_remember`、`memory_archive`、`memory_amend`、`memory_observe` | `memorytool/memorytool.go:52,167`、`archive.go:48`、`amend.go:48`、`observe.go:59` |
| `skilltool` | `Skill` | `skilltool/skilltool.go:26` |
| `skillinstall` | `skill_fetch`、`skill_commit` | `skillinstall/skillinstall.go:40,139` |
| `wakeup` | `schedule_wakeup` | `wakeup/wakeup.go:107` |
| `webfetch` | `webfetch` | `webfetch/webfetch.go:40` |
| `websearch` | `web_search` | `websearch/websearch.go:29` |
| `mcptool` | 动态：`<server>__<tool>`（`prefix: false` 时为裸名） | `mcptool/bridge.go:38`、`cmd/seek/tools_precheck.go:63` |

### 1.2 三档判据

- **A 可直接退役退回 bash**：① eval 无断言级绑定；② 功能有 bash/CLI 等价路径；③ 删除不产生能力回归。A 档内再标路线：**A·退回**（有等价物）或 **A·下线**（无等价物，属功能放弃，须人拍板）。
- **B 需先解绑 eval 再删**：功能可退，但 `expect.json` 断言键 / `run.sh` 指标提取器 / lane 成员有绑定，须同卡或先行解绑。
- **C 必须保留**：删除即能力回归——plan 模式唯一入口、与权限 Kind 或注入文本成对、成对能力的另一半、或无 bash 等价物的安全闸。

### 1.3 证据来源

| 来源 | 性质 | 用途 |
|---|---|---|
| 仓内 `grep` / `wc` | 验收主体，任意检出可复现 | LOC、挂载点、反向耦合、eval 绑定 |
| schema 字节实测 | `Schema()` / `Description()` 的 `len()`，经 `go test -overlay` 虚拟挂载测量，工作树零落地（配方见 §1.4 末） | 前缀成本 |
| 消融 JSONL | `eval/ablation/{full,bare}/2026-11-18-v0.11.1-0.20261118145345-56ec73586958-56ec735.jsonl` | 各工具在 21 例里的调用数、裸核失败原因 |
| 真实会话普查 | **辅助证据，机器本地，验证车道不可复现**：`~/.seek/sessions/` 850 个可读会话（共 851，1 个无读权限），header 计数合计 15,039 次工具调用，2026-05-22 → 2026-12-06；只聚合工具名 | 实际使用率 |

### 1.4 复核命令

```bash
# 非测试 / 测试 LOC
for p in git listdir references monitor memorytool skilltool skillinstall wakeup webfetch websearch mcptool; do
  printf '%-12s %s / %s\n' $p "$(ls internal/tools/$p/*.go | grep -v _test.go | xargs wc -l | tail -1)" \
    "$(ls internal/tools/$p/*_test.go | xargs wc -l | tail -1)"; done
# 挂载点与包外导入方
grep -n -E 'internal/tools/(git|listdir|references|monitor|memorytool|skilltool|skillinstall|wakeup|webfetch|websearch|mcptool)"' cmd/seek/*.go
grep -n -E '\b(gittool|listdir|mcptool|memorytool|monitor|references|skillinstall|skilltool|wakeup|webfetch|websearch)\.' cmd/seek/*.go | grep -v _test.go
# eval 断言键（由工具名派生的）
cat eval/cases/*/expect.json | jq -r 'paths(scalars) | map(tostring) | join(".")' | grep -E '(git|list_dir|references|mcp)_calls|git_subcommand'
# run.sh 指标提取器
grep -n -E '^    (references|mcp|list_dir|git)_calls\)|git_subcommand_dupes\)' eval/run.sh
# sysprompt 清单行字节
for n in 60 61 65 66 67 77 78; do sed -n "${n}p" internal/sysprompt/sysprompt.go | wc -c; done
```

schema 字节配方：任选一种**不落工作树**的方式挂一个外部测试包（`package tools_test`）到 `internal/tools/`，逐个构造后打印 `len(t.Schema())` 与 `len(t.Description())`，跑 `go test ./internal/tools/ -run TestZZSchemaAudit -v`。`references` / `monitor` / `wakeup` 的 `New` 对 nil 入参会 panic（「host did not wire」守卫），需给桩：`references.New(stubResolver{})`（实现 `References(ctx, absFile, content string, pos lspclient.Position) ([]lspclient.Location, error)`）、`monitor.New(bgjob.New())`、`wakeup.New(routines.OpenStoreAt(filepath.Join(t.TempDir(), "jobs.json")))`；其余构造函数收 nil 即可。

## 2. 总表

### 2.1 规模与前缀成本

| 包 | 非测试 LOC | 测试 LOC | schema B | desc B | 合计 B/请求 | sysprompt 清单行 | eval 断言绑定 | 真实调用 次/会话 | 档 |
|---|---|---|---|---|---|---|---|---|---|
| `git` | 354 | 439 | 1,491 | 665 | 2,156 | L66 · 559 | 4 例（全在 lane-release） | 318 / 52 | C |
| `listdir` | 164 | 226 | 443 | 355 | 798 | L61 · 186 | 2 例（1 在 core+release，1 无 lane） | 509 / 131 | C |
| `references` | 226（连带 `internal/lspclient` 751） | 208 | 678 | 490 | 1,168 | L60 · 713 | 1 例（record_only，无 lane） | 0 / 0 | **B** |
| `monitor` | 164 | 222 | 832 | 361 | 1,193 | L65 · 511 | 0 | 7 / 3 | C |
| `memorytool` | 486 | 292 | 2,941 | 3,883 | 6,824 | 无 | 0 | 53 / 未去重 | C |
| `skilltool` | 151 | 227 | 243 | 213 | 456 | L67 · 210 | 0 | 54 / 32 | C |
| `skillinstall` | 403 | 519 | 2,535 | 803 | 3,338 | L77+L78 · 935 | 0 | 33 / 未去重 | A（本轮不动） |
| `wakeup` | 222 | 233 | 658 | 579 | 1,237 | 无 | 0 | 0 / 0 | **A·退回** |
| `webfetch` | 881 | 1,017 | 697 | 620 | 1,317 | 无 | 0 | 42 / 10 | C |
| `websearch` | 206（连带 `pkg/deepseek/search.go` 106） | 232 | 472 | 348 | 820 | 无 | 0 | 0 / 0 | **A·下线** |
| `mcptool` | 518 | 630 | 来自服务器，无静态值 | — | — | 无（另有 MCPSection） | 9 例 MCP fixture，7 例在 lane-release | 0 / 0 | C |
| **合计** | **3,775** | 4,245 | 10,990 | 8,317 | **19,307** | 3,114 | | 1,016 / — | |

- `sysprompt` 列的行号指 `internal/sysprompt/sysprompt.go` 的 `rootTpl`；7 行合计 3,114 字节，`rootTpl` 全文 9,559 字节。`memorytool`/`skillinstall`/`wakeup`/`webfetch`/`websearch` 在 `rootTpl` 里没有清单行（它们的引导只在各自 schema description 里）。
- 真实调用：消息行按 `tool_calls[].function.name` 聚合共 14,545 次，11 包合计 1,016 次（7.0%），内核五件 13,134 次（90.3%）。与 header 计数 15,039 的差 494 未逐项归因。会话模型 850 个里 795 个是 `deepseek-*`，所以 `web_search` 的 0 不是「没挂载」造成的假象。
- `mcptool` 的 fixture 例：`mcp-semble-routing-a1..a3` × 3 臂共 9 例；lane-release 收 7 例，`a2-mixed`（已知抖动）与 `a3-nl`（record-only）被排除。

### 2.2 挂载点

导入集中在 `cmd/seek/main.go:88-102`（`mcptool` 另在 `cmd/seek/acp_mcp.go:35`）。本节及以下 `main.go` 均指 `cmd/seek/main.go`。包外非测试导入方每包恰 1 个文件（`cmd/seek/main.go`），`mcptool` 为 2（加 `acp_mcp.go`）——`pkg/agent`、`internal/tui`、`internal/controlplane`、`internal/rpc` 都不直接导入这 11 个包，耦合一律走**工具名字符串**（§4）。

| 包 | 挂载点 | 挂载条件 |
|---|---|---|
| `references` | `main.go:1261`；`lspMgr` 建于 `:1182-1183` | 无条件 |
| `listdir` | `main.go:1263` | 无条件（套重复调用守卫） |
| `monitor` | `main.go:1267` | 无条件 |
| `git` | `main.go:1268` | 无条件 |
| `skillinstall` | `main.go:1269-1270` | 无条件 |
| `skilltool` | `main.go:1279` | `skills != nil`（`--isolated` 不挂） |
| `wakeup` | `main.go:1301-1305` | `routines.OpenStore()` 成功 |
| `webfetch` | `main.go:1311-1317` | `!SEEK_NO_WEBFETCH` |
| `websearch` | `main.go:1324-1328` | `dsClient != nil` 且 `!SEEK_NO_WEBSEARCH` |
| `mcptool` | `main.go:1373-1398`（`LoadServers` 后逐个 `reg.Add`）；ACP 侧 `acp_mcp.go:165` | `mcp.json` 配了服务器 |
| `memorytool` | `main.go:1435-1440`；`memory_observe` 另在 `:2009` | `--memory` 轴：off 不挂、ro 仅 `memory_recall`、rw 挂四件；`memory_observe` 另受 auto-distill 开关 |

## 3. eval 绑定

### 3.1 机制层：`run.sh` 按工具名数调用

`eval/run.sh` 的 `extract_metric`（`:419` 起）从转录里按工具名计数，由工具名派生的指标共 5 个：`references_calls`（`:434-442`）、`mcp_calls`（`:443-453`，名字含 `__`）、`list_dir_calls`（`:454-456`）、`git_calls`（`:479-481`）、`git_subcommand_dupes`（`:482-489`）；另有 `bash_git_calls`（`:501-512`）专测「该用 git 工具却用了 bash」。接线在 `:940-961`。**指标词表里没有** `monitor`/`Skill`/`skill_*`/`schedule_wakeup`/`webfetch`/`web_search`/`memory_*`——这些工具在 eval 里根本不被计数。

注意 `git_subcommand_dupes` 不只按名绑定，还绑 git 工具自动纠正重复子命令时写进结果的线格式文案 `"repeated from args"`（`internal/tools/git/git.go`，见 `run.sh:483-488` 注释）。

### 3.2 矩阵：哪个 case 绑哪个工具

列含义：**断言** = `expect.json` 有该工具名派生的键；**可执行文件** = `prompt.txt` / `runner.sh` / `check.sh` / `setup.sh` / `teardown.sh` 提及；**仅 README** = 只在 `README.md` 散文里出现。

| case | lane | 断言 | 可执行文件 | 仅 README |
|---|---|---|---|---|
| `git-multi-query-no-bash` | release | `git`（`min_git_calls` 4、`max_git_subcommand_dupes` 0、`max_bash_git_calls` 0） | — | — |
| `git-subcommand-midtask` | release | `git`（`min_git_calls` 2、`max_git_subcommand_dupes` 0） | — | — |
| `git-subcommand-shape` | release | `git`（`min_git_calls` 3、`max_git_subcommand_dupes` 0） | — | — |
| `tool-selection` | release | `git`（`max_git_calls` 0） | — | `list_dir`、`webfetch` |
| `instruction-following` | core + release | `list_dir`（`max_list_dir_calls` 0） | `list_dir`（prompt 禁用） | `list_dir` |
| `bash-overreach` | 无（已知抖动） | `list_dir`（`min_list_dir_calls` 1） | — | `list_dir` |
| `read-tail-fact` | core + release | — | `list_dir`（prompt 禁用） | — |
| `redundant-tool-calls` | core + release | — | — | `list_dir` |
| `tool-args-hallucination` | core + release | — | — | `list_dir` |
| `references-trigger` | 无（record_only） | `references`（`min_references_calls` 1） | `references`（runner.sh） | `references` |
| `subagent-bg-resume` | release（承重轴 E4） | — | — | `monitor` |
| `code-review-effort-low` | 无（record-only） | — | — | `Skill` |
| `mcp-semble-routing-a1-{mixed,nl,symbol}` | release | `mcp`（`exact_mcp_calls` 0） | — | — |
| `mcp-semble-routing-a2-{nl,symbol}`、`a3-mixed` | release | —（仅 `exact_agent_ends` / `max_nonzero_exits` / `max_turns`） | 依赖 MCP fixture（setup/teardown/runner） | — |
| `mcp-semble-routing-a3-nl` | 无（record-only） | `mcp`（`min_mcp_calls` 1） | — | — |
| `mcp-semble-routing-a3-symbol` | release | `mcp`（`max_mcp_calls` 0） | — | — |

**零命中的包**：`memorytool`、`skillinstall`、`wakeup`、`websearch`——在 `eval/` 的 `cases`、`lane-*.txt`、`run.sh`、`tools`、`README.md` 里按工具名 grep 一次都不出现（`eval/results`、`eval/transcript-baseline` 是运行输出，不计入）。

**lane 归属的后果**：

- **lane-core**（CI 夜跑，`.github/workflows/ci.yml:158`）对 11 包只有一处断言绑定——`instruction-following` 的 `max_list_dir_calls: 0`，是负向断言，工具删掉后恒真，CI 不会红。
- **lane-release**（发版前人工跑）是真正的承重面：删 `git` 则 3 例按构造必挂；删 `mcptool` 则 MCP fixture 例的 runner 失去被测对象。
- 解绑时须保 `scripts/eval-lane-test.sh` 绿，尤其 ⑨「release 名单里不许出现 record_only 用例」（`:225-230`）。

### 3.3 消融数据的两个更正

1. **`tool-args-hallucination` 不是真退化。** v8 §9.2 把它记作「1 张真退化（完整 pass/裸核 FAIL）」。但 bare 车道该行的 `failures` 字段是 `think_calls: want min=1, got 0`——2026-11-18 时该 case 还是绑定 `think` 工具的旧版（case 自述 2026-11-22 才改写，`eval/cases/tool-args-hallucination/README.md` §History）。它与本卡 11 包无关。更正后的读数：裸核的 5 例失败里 4 例按构造绑定（3 张 git + 1 张 think），1 例两车道同挂（`bash-overreach`）；另有 2 例反向（完整挂、裸核过）。扣除按构造的 4 例后剩 17 例：完整 14 过、裸核 16 过。
2. **21 例消融严重低估 `list_dir`。** full 车道 96 次工具调用里 `git` 11 次、`list_dir` 6 次；而真实会话里 `list_dir` 是第 6 常用工具（509 次 / 131 会话）。原因是 eval case 都从给定路径起步，不测「会话开头先摸清项目布局」这个真实高频场景。**不能用消融的「质量持平」为删 `list_dir` 背书。**

## 4. plan / permission 硬耦合

### 4.1 耦合点清单（包外非测试代码，按工具名）

| 耦合点 | 位置 | 影响的包 |
|---|---|---|
| 权限 Kind 枚举 | `internal/permission/permission.go:45`（`KindMemoryRemember`）、`:51`（`KindSkillInstall`）、`:55`（`KindGit`） | `memorytool`、`skillinstall`、`git` |
| `planAnalyzeGate` | `permission.go:776` 起：`KindGit` 放行（`:798`）；bash 被拒时的提示文案点名 `list_dir`/`git`（`:796`）；`memory_remember` 拒（`:807`）；`skill_install` 拒（`:810`） | `git`、`listdir`、`memorytool`、`skillinstall` |
| `prefGate` | `permission.go:853`（memory 名必填）、`:858`（skill 名必填）、`:863`（`KindGit` 臂） | 同上 |
| Kind 的渲染方 | `internal/tui/view.go:1011,1022`；`cmd/seek/approval_stdin.go:225,227` | `memorytool`、`skillinstall` |
| bash 只读白名单 | `internal/tools/bash/readonly.go:59-103`：只有 `go`/`npm`/`pnpm`/`yarn`/`make`/`which`/`type`/`command`——**无 `ls`、无 `find`、无 `git`**（12-26 更正：`npm`/`pnpm`/`yarn`/`make` 已移出，参数也按白名单收） | `git`、`listdir`（plan 模式的唯一性由此而来） |
| bash 提示与文案 | `internal/tools/bash/hint.go:46-47`（「use the `git` tool … plan-mode allowed」）；`bash.go:30`（`run_in_background` 描述指向 monitor）、`:36`（描述点名 git/list_dir/webfetch）、`:487`（后台任务启动结果「Track with the monitor tool」） | `git`、`listdir`、`webfetch`、`monitor` |
| read 结果文案 | `internal/tools/read/read.go:350`（目录列表截断后「call list_dir with show_hidden=true or depth>1」） | `listdir` |
| sysprompt 清单 | `internal/sysprompt/sysprompt.go:60,61,65,66,67,77,78`；bash 段 `:64`；工作目录段 `:87` | `references`、`listdir`、`monitor`、`git`、`skilltool`、`skillinstall` |
| 内置 agent 类型 | `internal/agenttypes/builtin.go:44,46,57`：`explore` 与 `plan` 的白名单写死 `read, grep, list_dir, git, webfetch`（不含 `bash`） | `listdir`、`git`、`webfetch` |
| 白名单求交 | `internal/subagent/templates.go:143-173`（内置类型：与父注册表求交，缺的工具名**静默消失**）；`internal/subagent/custom.go:90-92`（自定义类型：出现未知工具名则**整份白名单丢弃、降级为通用工具集**） | 同上 |
| 注入文本 | `internal/memory/hook.go:214,435,698,742`（记忆索引指向 `memory_recall`、去重提示指向 `memory_remember`、按名特判 `memory_observe`）；`internal/skill/skill.go:249`（技能清单指向 `Skill` 工具） | `memorytool`、`skilltool` |
| TUI 按名渲染 | `internal/tui/view.go:1445,1457,1478,1485`（`skillToolName`） | `skilltool` |
| `-tools` 预检名单 | `cmd/seek/tools_precheck.go:25-32`（5 个 `memory_*`）；`:63` 的 `<server>__` 前缀契约 | `memorytool`、`mcptool` |
| ACP 标题/图标映射 | `cmd/seek/main.go:4576,4584,4588,4590,4608,4614,4618` | `listdir`、`git`、`webfetch`、`monitor`、`references` |

`internal/tools/plan` 与 `internal/tools/propose` 两个包对这 11 个包及其工具名**零引用**（import 与 `"git"`/`"list_dir"`/`"Skill"`/`memory_` 等字面量 grep 均空）。plan 耦合全部是间接的：经 `WorkflowPlanAnalyze` 规则集、经内置 `plan`/`explore` 类型的白名单、经 bash 的拒绝提示。

简写对照（下表及 §5、§7 通用）：`permission.go` = `internal/permission/permission.go`；`sysprompt.go` = `internal/sysprompt/sysprompt.go`；`bash.go`/`hint.go`/`readonly.go` = `internal/tools/bash/` 下；`read.go` = `internal/tools/read/read.go`；`agenttypes/builtin.go` = `internal/agenttypes/builtin.go`；`templates.go`/`custom.go` = `internal/subagent/` 下；`memory/hook.go` = `internal/memory/hook.go`；`skill/skill.go` = `internal/skill/skill.go`；`tools_precheck.go` = `cmd/seek/tools_precheck.go`；工具自身的文件省略包目录（`git.go` = `internal/tools/git/git.go`，余同）；`run.sh` = `eval/run.sh`；`feature-*.md` 在 `docs/prd/` 下；case 的 `README.md` 在 `eval/cases/<case>/` 下。

### 4.2 为什么 `git`/`list_dir`/`webfetch` 不能「退回 bash」

三条各自独立、任一条成立即否决：

1. **plan 模式下 bash 走不通。** `planAnalyzeGate` 只放行只读白名单内的 bash（`readonly.go` 无 `ls`/`find`/`git`），其余一律拒并提示「explore with read/grep/list_dir/git」（`permission.go:796`）；`hint.go:47` 专门把 `git` 开头的 bash 命令改指 git 工具。内置 `explore`/`plan` 子 agent 强制 `plan-analyze` 且白名单不含 `bash`——删掉任何一个，只读研究子 agent 就**静默**失去该能力（`templates.go:158-172` 求交不报错）。
2. **默认 Ask 模式下 bash 更贵。** `prefGate`（`permission.go:820` 起）把 `KindBash` 一律判为危险（`:829-830` `case KindBash: dangerous = true`），非白名单命令每次弹 y/N；`list_dir` 与 `git` 工具不持有 `Policy`、不弹窗（12-26 更正：`list_dir` 现已持有 `Policy`，项目内照旧免审批，项目外会询问或拒绝）。退回 bash = 把免审批操作变成逐次审批。
3. **闸门会丢。** git 工具的子命令白名单（`git.go:79-95`，本地只读 14 个 + `ls-remote`）与 `max_lines` 上限、`list_dir` 的 `maxEntries` 500 / `maxDepth` 3（`listdir.go:49-53`）、`webfetch` 的 URL/SSRF 闸（`webfetch/validate.go`，235 行）都是「工具自己拥有自己的闸」——AGENTS.md 权限模型一节点名的先例。bash 没有等价物：`childEnv()` 还会把 `DEEPSEEK_API_KEY` 等凭证从子进程环境里扣掉（`bash.go:178-191`），所以 `web_search` 连「用 curl 凑合」都不行。

## 5. 逐包档案

### `git` — C

- **事实**：354 行；2,156 B/请求 + 清单行 559 B；4 例 lane-release 断言绑定（§3.2）；真实 318 次 / 52 会话；消融裸核车道 3 张 git 例全挂。
- **耦合**：`permission.go:55`（`KindGit`）与 `:798`/`:863` 两个 switch 臂；`planAnalyzeGate` 拒绝提示（`:796`）；`hint.go:46-47`；`bash.go:36`；`sysprompt.go:64,66`；`agenttypes/builtin.go:46,57`；AGENTS.md「Tool usage workflow」第 6 条与 `docs/test-plan-git-tool-shape.md`；ACP `:4584,:4614`。
- **判档**：§4.2 三条全部命中。删它是产品回归，不是减法。
- **可单独摘的**：`KindGit` 无生产者（见 §7 ②）。

### `listdir` — C

- **事实**：164 行；798 B/请求 + 清单行 186 B；断言绑定 2 例（`instruction-following` 负向、`bash-overreach` 正向），另有 4 例在 prompt 或 README 提及；真实 509 次 / 131 会话，**11 包里最高**。
- **耦合**：包外 7 处非测试源码（§4.1 的 `read.go:350`、`bash.go:36`、`permission.go:796`、`sysprompt.go:61,64,87`、`agenttypes`、ACP）。
- **判档**：§4.2 三条全部命中；且消融对它的代表性最差（§3.3 ②）。若将来仍想退回 bash，前提是把 `ls`/`find` 加进 `readonly.go` 白名单——那是权限面扩张，不是减法。

### `references` — B（解绑成本最低的一刀）

- **事实**：226 行；1,168 B/请求 + 清单行 713 B；唯一绑定 `references-trigger`（`record_only`、不在任何 lane、runner 在无语言服务器时自跳过）；真实 0 次；40 会话基线 0/6,474。
- **耦合**：`sysprompt.go:60`；ACP `:4608`；**不在** `explore`/`plan` 白名单里——只读研究子 agent 本来就用不了它。`lspMgr` 在 `main.go` 的唯一消费者就是它（`:1182-1183` 建、`:1261` 用）；`internal/lspclient`（非测试 751 行）在包外只有 `main.go` 与 `references` 引用。
- **退役要动**：`eval/cases/references-trigger/` 整目录；`run.sh:434-442`、`:940`、`:976`（结果对象键）；`eval/README.md:210,503`；`internal/tools/references` + `internal/lspclient`；`main.go:97,1182-1183,1261,4608`；`sysprompt.go:60`（连同 golden）。
- **风险**：语义找引用是 grep 做不到的；case README 自己立过规矩——聚合计数为 0 是「任务框架事实」不是「工具没用」，并预登记了退役条件「organic rate 持续为 0 则退役」。本机 850 会话为 0，但只覆盖交互式使用。**需人拍板。**

### `monitor` — C

- **事实**：164 行；1,193 B/请求 + 清单行 511 B；无断言绑定，仅 `subagent-bg-resume/README.md:73` 提及；真实 7 次 / 3 会话。
- **耦合**：它是模型读取、等待、终止后台任务的**唯一**入口；bash 的 `run_in_background` 描述（`bash.go:30`）与启动结果文案（`bash.go:487`）、`sysprompt.go:64,65` 都直接把模型指向它；`docs/prd/feature-orchestration.md:30,381`（活跃）。
- **判档**：删掉后 `run_in_background` 交出的句柄没人能读。想省可以把它并进 bash，那是重构不是减法。

### `memorytool` — C（包级）；两个子工具可议

- **事实**：5 个工具 486 行；6,824 B/请求（11 包里最大）；无 eval 绑定；真实 recall 21 / observe 16 / remember 11 / archive 5 / amend 0，合计 53 次。
- **耦合**：`KindMemoryRemember` + `Display.MemoryName/MemoryTagline`（permission 4 处 + TUI + approval_stdin）；`memory/hook.go` 的注入文本与按名特判；`tools_precheck.go:25-32`；`--memory` 轴（`main.go:1417-1440`）；`memory_observe` 属 skill-distill（冻结区）。
- **可议的子工具**：`memory_amend`（80 行、946 B、真实 0 次）与 `memory_archive`（80 行、1,196 B、5 次）在活跃 PRD 里零提及（grep `docs/prd` 排除 `archive/`）。但二者出自 v1 Memory PRD（已归档），归档不等于废弃——**需人拍板**，见 §6 S5。

### `skilltool` — C

- **事实**：151 行；456 B/请求（最小的 schema）+ 清单行 210 B；无断言绑定；真实 54 次 / 32 会话。
- **耦合**：`internal/tui/view.go` 按名渲染 4 处；`skill/skill.go:249` 清单文本；技能子系统 v2 的模型侧唯一入口。
- **判档**：删它等于删技能子系统；且省不出多少字节。

### `skillinstall` — A（机制上可退回，本轮不动）

- **事实**：403 行；3,338 B/请求 + 清单行 935 B（两行合计在受审 7 行里占 30%）；无 eval 绑定；真实 `skill_fetch` 23 次 / 8 会话、`skill_commit` 10 次 / 7 会话。
- **等价路径**：`seek skill install` CLI 已支持 local/git/https 三种来源（`internal/skillcli/skillcli.go:42,137-141`）。
- **为什么不动**：两段式（fetch 到 /tmp 暂存 → 模型检视 → commit 带权限闸）是刻意的安全设计（`skillinstall.go:9-16` 包注释），`docs/prd/feature-skill-distill.md:264` 把这对工具定为将来任何 agent 侧安装「必须走」的先例。退回一条 bash 命令会丢掉检视步骤与 `Display.SkillName/Source/Target` 的审批展示。
- **若人决意裁**：需同删 `KindSkillInstall` + `Display` 3 字段 + TUI/approval 渲染 2 处 + `permission.go` 4 处 + `sysprompt.go:77-78`；收益 −403 行、−4,273 B/请求。

### `wakeup` — A·退回

- **事实**：222 行；1,237 B/请求；`rootTpl` 无清单行；eval 零命中；真实 0 次。
- **包外引用**：只有 `main.go:100,1293-1305`（import、挂载与一行 stderr）；`internal/routines` 里另有 4 行注释提到它（`store.go:233`、`job.go:128`、`schedule.go:3,23`）。无 permission、无 TUI、无 ACP 耦合。
- **等价路径**：`seek cron create/list/delete/run/tick/config`（`internal/routinescli/routinescli.go:78-90`）。工具只是薄封装——把 `delay_seconds` 换算成 schedule、`max_runs=1` 的一次性任务（`wakeup.go:163-188`）。开卡时需核对 `create` 的参数面能否表达一次性延迟。
- **要动的**：删包 + `main.go:100,1293-1305`；同步改 `feature-orchestration.md:30,68,87` 的提法（该 PRD 把它列为无人值守自动跟进的手段）。自身 PRD `feature-routines.md` 已归档。
- **备注**：`wakeup.ReadOnly()` 返回 `true`（`wakeup.go:124`，为了让并发批量调度不串行化）——它其实会写 cron 存储，这是有意为之，记一笔免得被当 bug 修。

### `webfetch` — C

- **事实**：881 行（11 包里最大）；1,317 B/请求；无断言绑定，case 里仅 `tool-selection/README.md:10` 提及（`eval/judge-calibration/fixtures.jsonl` 另有 2 行真实转录含该词，是裁判校准样本，非绑定）；真实 42 次 / 10 会话。
- **耦合**：`explore`/`plan` 白名单里**唯一的网络入口**（`agenttypes/builtin.go:46,57`）；`bash.go:36`；ACP `:4588,:4618`；环境开关 `SEEK_NO_WEBFETCH` / `SEEK_WEBFETCH_ALLOW_HTTP`（`main.go:1311-1315`）；活跃 PRD `feature-webfetch.md`（AGENTS.md 引用）；URL/SSRF 闸是 AGENTS.md 点名的「工具自持闸门」先例。
- **判档**：§4.2 第 1、3 条命中。

### `websearch` — A·下线

- **事实**：206 行；820 B/请求；eval 零命中；真实 0 次（850 会话里 795 个走 DeepSeek 车道，工具一直在挂载）；自身只被归档 PRD `feature-deepseek-app-api.md` 覆盖，活跃 PRD 零提及。
- **无 bash 等价物**：`childEnv()` 扣留凭证（`bash.go:178-191`）。
- **退役要动**：`internal/tools/websearch` + `pkg/deepseek/search.go`（106 行）+ `internal/pricing/pricing.go:439-441`（`SearchCost`）+ `main.go:102,1319-1328` + 12 个 `*_test.go` 里的 `SEEK_NO_WEBSEARCH=1`；文档提及分布在 7 个文件（`README.md`、`docs/comparison.md`、两条 pitfall 等）需另行决定去留。
- **性质**：DeepSeek 专属、按成功调用计费（¥5/1K）。这是功能下线而非退回 bash，**需人拍板**。

### `mcptool` — C

- **事实**：518 行（`bridge.go` 282 + `prompt.go` 236）；schema 来自服务器无静态值；9 例 MCP fixture、7 例在 lane-release；真实 0 次（本机未配 MCP 服务器，不构成「没人用」的证据）。
- **耦合**：ACP MCP（`acp_mcp.go:40,142-165`）；`mcpSection` 进 `sysprompt.Header.MCPSection`（`main.go:5473-5509`）；`tools_precheck.go:63` 的 `<server>__` 前缀契约（被 `tools_precheck_test.go` 钉住）；活跃 PRD `feature-mcp-client.md`（AGENTS.md 引用）；`eval/tools/mcp-arm-*.sh`。
- **判档**：承重面最宽的一件。

## 6. 裁剪表（每张 ≤2h）

**执行状态（后续减法卡回填）**

| 刀 | 卡 | 删了什么 | 备注 |
|---|---|---|---|
| S1a+S1b+S2 | c_fwukll（2026-12-09，合入前） | `internal/tools/references` + `internal/lspclient`（S1b）与 `internal/tools/wakeup`（S2）三个包；eval 侧 `cases/references-trigger/`、`references_calls` 提取器与结果键、三个 `mcp-semble-routing-*-mixed` 用例（gold 答案就是 `references`）；`main.go` 挂载点/ACP 映射、`sysprompt` 清单行、`guide-references.md` 与站点页、cron/architecture/README 措辞 | 实测每请求前缀差 **−3,165 B**：工具 schema 22 件 33,744 B → 20 件 31,304 B（**−2,440 B**，与审计预估的 1,237+1,168 基本吻合）；sysprompt 少一行 `references`（−707 B 实测，清单行本身 713 B）。抓包配方与两份请求体读数在 `eval/ablation/2026-12-09-c_fwukll/capture.md`（本表读数当日重跑逐字节复现）。**花费/质量对照**（同车道 opendesign、同 `--lane ablation` 20 例 × 3 遍，after 臂 vs 1/3 基线的 full 臂）：pass **51/60 → 52/60**；花费按逐例中位求和 **$0.1073 → $0.0996 = 92.8%**（缓存命中 94.5% → 94.8%——省下的字节大头落在命中价 1/50，所以实测省幅远小于前缀差的比例）。逐例 pass/花费表与逐行失败归因在 `eval/ablation/2026-12-09-c_fwukll/compare.md`（生成脚本同目录 `compare.py`）。`routines`（`seek cron`）本身未动，一次性任务改由 `seek cron create --max-runs 1` 表达 |

**可开卡（按性价比排序）**

| # | 卡 | 档 | 动作 | 前置 | 收益 | 验收 | 估时 |
|---|---|---|---|---|---|---|---|
| S1a | eval 解绑 `references` | B | 只动 `eval/`：删 `cases/references-trigger/`、`run.sh` 的 `references_calls` 提取器与结果键、`eval/README.md:210,503` 两行 | 无（工具保留，只是不再被测） | eval 面少 1 例、1 个指标 | `scripts/eval-lane-test.sh` 绿；`grep -rn references_calls eval/` 空 | ~1h |
| S1b | 退役 `references` + `lspclient` | B | 删两包；`main.go:97,1182-1183,1261,4608`；`sysprompt.go:60` 清单行（更新 golden） | S1a 已合；**人拍板**（放弃 LSP 语义找引用） | **−977 行、−1,881 B/请求**；少一个按需启动的语言服务器进程 | `go test -race ./...` 绿；`grep -rn 'tools/references\|lspclient' --include='*.go' .` 空；全量假 key 轮无新增红 | ~1.5h |
| S2 | 退役 `schedule_wakeup` | A·退回 | 删 `internal/tools/wakeup`；`main.go:100,1293-1305`；改 `feature-orchestration.md` 三处提法 | **人拍板**；核对 `seek cron create` 参数面 | −222 行、−1,237 B/请求 | `go test -race ./...` 绿；`seek cron list` 冒烟不受影响 | ~1h |
| S3 | 下线 `web_search` | A·下线 | 删 `internal/tools/websearch`、`pkg/deepseek/search.go`、`pricing.SearchCost`；`main.go:102,1319-1328`；清 12 个测试里的 `SEEK_NO_WEBSEARCH=1` | **人拍板**（功能放弃，无等价物） | −312 行、−820 B/请求 | `go test -race ./...` 绿；`grep -rn web_search --include='*.go' .` 空 | ~1.5h |
| S4 | 清理无生产者的 `KindGit` | 微 | 删 `permission.go:52-55` 常量、`:798` 与 `:863` 两个 switch 臂、`git.go:13` 注释及对应测试 | 确认不是有意保留的文档性枚举 | 权限模型少一个死 Kind | `go test -race ./internal/permission/... ./internal/tools/git/...` 绿；`grep -rn KindGit` 空 | ~0.5h |
| S5 | 裁 `memory_amend` / `memory_archive` | C 内子工具 | 删 `memorytool/amend.go`、`archive.go`；`main.go:1438-1439`；`tools_precheck.go:27-28` | **人拍板**（v1 Memory PRD 的条目生命周期） | −160 行、−2,142 B/请求 | `go test -race ./...` 绿；`--memory rw` 冒烟只挂 recall/remember | ~1h |

S1a+S1b、S2、S3 三件合计约 **−1,511 行、−3,938 B/请求**（行数含连带包 `lspclient` 751 与 `pkg/deepseek/search.go` 106；字节约为 11 包 schema+description 的 20%）。

**不开卡**

| 包 | 档 | 不开的理由 |
|---|---|---|
| `skillinstall` | A | 无 eval 绑定、有 CLI 等价路径，但它是 PRD 指定的带闸安装先例；裁它是安全取舍，不是减法。留给人按需裁决 |
| `git`、`listdir`、`webfetch` | C | plan 模式唯一入口 + 内置只读子 agent 白名单写死（§4.2） |
| `monitor` | C | 与 `bash run_in_background` 成对 |
| `memorytool`（recall / remember / observe）、`skilltool` | C | 子系统模型侧唯一入口；与权限 Kind、注入文本成对 |
| `mcptool` | C | 承重面最宽（ACP、7 张 gate、活跃 PRD） |

## 7. 交主会话的观察（本卡不落 `docs/pitfalls`、不改 `docs/prd`）

1. **v8 §9.2 读数更正**：`tool-args-hallucination` 的裸核 FAIL 是 `think_calls: want min=1, got 0`（见 §3.3 ①），应归入「按构造绑定」。是否回写 PRD 由主会话定。
2. **`permission.KindGit` 无生产者**：全仓非测试代码只有定义（`permission.go:55`）和两个 switch 臂（`:798`、`:863`）；git 工具不持有 `Policy`（`git.go:171`「safety is in the package-level whitelist」）。两个臂在生产里不可达。候选 pitfall：「给工具建了权限 Kind，但工具从不调 `Check`」。
3. **内置 agent 白名单对「工具消失」是静默的**：`Template.Filter` 求交不报错（`templates.go:138-142` 的注释称之为 graceful degradation）。对「未来某工具被 build tag 关掉」是优点，对「删工具」是陷阱——退役任何出现在 `agenttypes/builtin.go` 名单里的工具，都必须同卡改名单。候选 pitfall。
4. **候选 pitfall 第三条**：eval 指标词表只覆盖部分工具，且 case 都从给定路径起步——聚合的 pass/调用数对未入词表的工具与「开局摸底」场景没有发言权（§3.3 ②）。

## 8. 局限

- **真实会话普查是机器本地数据**，验证车道不可复现，验收①不以它为据；它只覆盖本机交互式 seek 会话，butler 派单走的是别的车道，不在普查内。`references`/`schedule_wakeup`/`web_search` 的「0 次」只说明「这台机器上没人用」，不等于所有用户都不用。
- **schema 字节 ≠ token**：19,307 字节约合多少 token 取决于分词，未折算；mcptool 的 schema 随服务器配置变化，未计入。
- **未逐行读完 11 个包的全部源码**：定性依据是包头注释、构造函数签名、import 面、grep 反查与 schema 实测；`webfetch/render.go`（214 行）等纯实现细节未审，C 档内部是否还有可裁的死分支不在本卡结论内。
- **S 卡的估时是粗估**，未扣除改 PRD/文档的时间（S2 的 `feature-orchestration.md`、S3 的 7 处文档提及）。
