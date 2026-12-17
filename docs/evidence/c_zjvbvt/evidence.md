# c_zjvbvt 证据：judge-engine 剩余工作项 2/3/4/5后半/6 收口

日期 2026-12-13。真 key 仅用于 §4 的端到端样例（DeepSeek 直连，`deepseek-flash`，
成本 $0.00032925）；其余全部是 httptest / 假 key / 本地 stdlib 桩。

## ① 工作项 2/3/4/5前半/7：已由前序卡落地并经本卡复核

本卡开工时 `main`（`ce58f296`）已包含 `a5e81a25`（工作项 2，c_jxwsfz）、`d5a4ef0b`（工作项 3，
c_lh6tlq）、`65f343ff`（工作项 4，c_xujwvq）、`d565d669`（5 前半，c_42a7rf）、`aaf554fa`
（7，c_qjuags）。复核方式：`git merge-base --is-ancestor <sha> main`（逐个 in-main）+ 读代码 +
跑对应测试。本卡没有重做它们，改动只是：

- `cmd/seek/tools_precheck.go` / `tools_precheck_test.go`：清掉「c_lh6tlq, not yet merged」这类
  已过期的合并期注记（哨兵早已进 main，行为不变）。
- `cmd/seek/judge.go` 头注 + `internal/judge/judge.go` 包注：把「CLI/并发/--isolated 是后续卡」
  的过时描述改成现状。

## ② 工作项 5 后半：行序语义取「保证」并测死

`cmd/seek/judge.go` 的有序 emitter 是唯一写入点（worker 只往 `results` 投递），因此
输出行序 = 输入行序是**实现保证**，不是「明确不保证」。钉死它的测试：

- `TestJudgeE2E_ParallelBoundedWholeLines`：`--parallel 4` + 慢后端，逐行断言 id 顺序，
  并断言 `maxInFlight <= 4` 且 `>= 2`（既要上界也要真的并发）。
- `TestJudgeE2E_ParallelOneIsSerial`：下界 `maxInFlight == 1`。
- `TestJudge_ConcurrentBatches`（`internal/judge`）：8 个并发 batch 各自保持自己的顺序，
  配合 `-race`。

## ③ 工作项 5 后半：取消语义（PRD §6 test bar「ctx 中途切断，半截输出仍是合法行」）

新增 `TestJudgeStream_InterruptedMidFlightKeepsEveryLineLegal`：ctx 在**调用飞行中**被取消
（不是预先取消），断言落盘文件仍是 N 行合法 JSON + `_meta`，飞行中的行变成 `"not judged"`
error 行、不带 verdict。`-race -count=5` 连跑通过。

真机复现（本地二进制 + 真端点 + 慢喂料管道，10s 后 SIGINT）：

```
$ slowfeed.sh | seek judge --rubric rubric.md --out cancel.jsonl \
    --provider deepseek --model deepseek-flash --parallel 2
judge: 1 of 4 row(s) carried an error — see the error rows in the output
exit=1
{"id":"s1","verdict":"keep", ...}
{"id":"s2","verdict":"gray", ...}
{"id":"s3","verdict":"keep", ...}
{"id":"s4","error":"not judged: context canceled"}
{"_meta":{"model":"deepseek-flash","rubric_sha256":"d2ee…","items":4,"kept":2,"dropped":0,
 "gray":1,"prompt_tokens":843,"cache_hit_tokens":384,"output_tokens":841,
 "cost_usd":0.000574602,"temperature":0,"effort":""}}
```

每一行都是独立合法 JSON；`items` 与行数一致（4 行）。

## ④ 端到端真实 JSONL 样例（供 winnow 试用）

输入 3 条（keep/drop/gray 各一的合成样例），`--provider deepseek --model deepseek-flash
--parallel 3`，真 key：

```
$ seek judge --rubric docs/notes-assets/judge-sample/rubric.md \
    --in docs/notes-assets/judge-sample/items.jsonl --out verdicts.jsonl \
    --provider deepseek --model deepseek-flash --parallel 3
exit=0
{"id":"w1","verdict":"keep", ...}
{"id":"w2","verdict":"drop", ...}
{"id":"w3","verdict":"gray", ...}
{"_meta":{"model":"deepseek-flash","rubric_sha256":"5b75f62d…","items":3,"kept":1,"dropped":1,
 "gray":1,"prompt_tokens":1095,"cache_hit_tokens":0,"output_tokens":275,
 "cost_usd":0.00032925,"temperature":0,"effort":""}}
```

完整输入/判据/输出三件套已入库 `docs/notes-assets/judge-sample/`（`rubric.md`、`items.jsonl`、
`verdicts.jsonl`），winnow 可直接照抄形状。

**车道陷阱实测（值得记一笔）**：同一条命令用 `--model deepseek-v4.1-flash` 打
`api.deepseek.com` 会 400 `The supported API model names are deepseek-flash, deepseek-v4-pro,
but you passed deepseek-v4.1-flash` —— `deepseek-v4.1-flash` 是 OpenCode/OpenDesign 网关的
wire id，不是官方 DeepSeek 的。judge 车道**没有**接 ACP 的 `acpStartupLaneGate`（那是 ACP
专属的启动闸），所以走 `--provider deepseek` + 网关 id 时得到的是每行一条 error row（exit 1），
不是进程级拒绝。两者都「按行隔离、整批不失败」符合 PRD §3.3 不变量 5，但 winnow 侧配
lane 时要用本车道自己的 id（DeepSeek 直连 = `deepseek-flash` / `deepseek-v4-pro`）。

## ⑤ 工作项 5 后半：零状态（PRD §6 test bar「跑完 ~/.seek 除 --memory=rw 外无任何新增文件」）

两层证据：

1. 单元/E2E：`TestJudgeE2E_LeavesSeekHomeUntouched` —— 在**种子** SEEK_HOME（soul.md、
   `skills/demo/SKILL.md`、`mcp.json`（含一个会 fork 的 stub server）、`AGENTS.md`、项目
   memory 目录）上跑完整 batch，比对跑前/跑后全树（path+size），断言零新增、零改写。
2. 真机：对**真实** `~/.seek`（11248 个文件）做前后全树对比：

```
before: 11248 entries
$ seek judge ... (真 key, 2 条)
exit=0
after:  11248 entries
diff: NO-NEW-FILES
```

（`--memory` 不在 judge 车道：本车道根本不加载记忆，所以「除 --memory=rw 外」在这条面上
退化为「无任何新增」。）

## ⑥ 工作项 6：`seek judge --isolated` 按构造即无操作

PRD §3.1 的命令形状里带 `--isolated`，但它对 judge 车道没有可关的东西（该车道不加载
skills / MCP / project-md / memory）。本卡的处理是**接受并声明**，不是拒绝：

- `parseJudgeFlags` 增加 `--isolated`（bool），表驱动测试 `"isolated accepted"`。
- 帮助文本单列 Isolation 段，明说「accepted, and a no-op BY CONSTRUCTION」。
- E2E 里 `--isolated` 不再是 unknown flag；unknown flag 的用例改用 `--nosuchflag`。
- 「按构造无操作」的**证据**由既有测试承担：`TestJudgeE2E_SpawnsNoMCPServer`（带 mcp.json
  不 fork）、`TestJudgeE2E_LeavesSeekHomeUntouched`（不读不写环境状态）、以及本车道从不
  import skill/mcp/projectmd/memory 包（`internal/judge` 的 `TestNoStateImports` 结构钉死 +
  `cmd/seek/judge.go` 的 import 白名单注释）。

`run()` 一侧的工作项 6（`--memory=off|ro|rw` + `--isolated`）由 c_4rp2py 落地、已在 main，
本卡复核未改。

## ⑦ 撕开的一个真 bug：judge 的 temperature=0 在二线车道上被静默丢弃

`cmd/seek/autopilotcron.go` 的 `llmChatClient.Chat`（judge 走二线 provider 时复用它）把
`deepseek.ChatRequest` 翻译成 `llm.ChatRequest` 时**没有转发 `Temperature`**。后果：judge 在
anthropic/openai/gemini/glm/opencode/opendesign/compatible 任何一条二线车道上，请求体都不带
`temperature`，而 `_meta.temperature=0` 照样打印 —— 审计字段声明了一个 wire 上不存在的旋钮。
DeepSeek 直连（一线，`dsClient` 直接实现 `Chatter`）不受影响。

修复：转发 `Temperature: req.Temperature`（nil 仍表示「wire 不带 key」，显式 0 原样送达）。
钉死：`TestLlmChatClient_TemperatureRidesThrough`（nil 保持 nil / 显式 0 存活）。

## 待补证（车道能力外）

无。真端点样例、零状态真机对比、取消真机复现都在本次做完并留了原始输出。
