# c_zo7iao 跟进记录：Paseo initialize 手写 clientCapabilities（上游 #14774 第二条症状）

日期 2026-12-25。分支 `drive/c_zo7iao`。**本卡不改 seek 产品代码**：症状在上游，seek 侧只补一个回归闸与一次复测。

一句话结论：**上游仍未修**。安装用的最新构建（stable `0.22.4` 与我下载的 nightly `0.22.5-nightly.20261224.1`）里，那段手写字面量**逐字节相同**；本机两轮真机复测（共 22 次真实握手）`terminal/*`、`compaction_update` 仍各 0 帧。验收（装上修好的构建后跑一轮）**做不了**——没有修好的构建存在。已按卡片约定：不越沙盒纪律伪造，把该瓶颈交接，并把判据固化成可重复的脚本。

## 0. 症状与判据（卡片原文，复述以便单独阅读）

- 上游插件线 `@getpaseo/plugin/dist/server/acp-internal/connection.js` 的 `initialize` **手写** `clientCapabilities: { elicitation: { form: {} } }`，绕过同 bundle `acp-agent.js` 的 `BASE_ACP_CLIENT_CAPABILITIES`（`fs` + `terminal:true`）与 `buildACPClientCapabilities()`。
- 后果 1：`terminal/*` 0 帧 —— seek 只在客户端申报 `terminal` 时把前台 bash 交给客户端终端（`internal/acp/terminal.go` 的 `SupportsTerminal`）。
- 后果 2：`compaction_update` 0 帧 —— 该帧是 ACP schema 的 MUST-gate（`internal/acp/compaction.go` 的 `SupportsCompaction`），没申报就退化成可见的 `agent_message_chunk` 文本。
- 已作为第二条症状并入 getpaseo/paseo#14774 的评论（comment id 8050371212），不另开 issue。

## 1. 真机复测 A：stable 0.22.4（本机生产实例的既有日志）

`/tmp/seek-acp.log` + `/tmp/seek-acp.log.1`（Paseo 生产 daemon 的插件线 seek，`clientInfo.version=0.22.4`），用本卡新增的
`docs/evidence/c_zo7iao/scripts/measure-capabilities.py`（按 `(pid, 方向)` 重组帧——逐行 grep 会丢大帧，见 pitfalls
「SEEK_ACP_LOG lines are not frames」）：

```
== /tmp/seek-acp.log        pids=1  initialize=1  bare-literal=1
== /tmp/seek-acp.log.1      pids=16 initialize=16 bare-literal=16
   capabilities: {'{"elicitation": {"form": {}}}': 全部}
   terminal/* frames: {}                 # agent→client 一帧都没有
   compaction_update frames: 0
```

即 **17/17 握手都是那一个字面量**，这是卡片「35 次」的同一读数（日志已轮转，.1 只留 16 个 pid）。

## 2. 真机复测 B：nightly 0.22.5-nightly.20261224.1（比 stable 新一档）

上游 `releases.atom` 当天最新的 nightly 是 `v0.22.5-nightly.20261224.1`（built from `cf95fd29`，2026-12-24T22:07Z）。
下载 `Paseo-0.22.5-nightly.20261224.1-arm64.zip` 到 `/tmp/paseo-nightly/`，**不覆盖 `/Applications/Paseo.app`**（沙盒纪律），
用它自带的 `bin/paseo` + 一个**全新 hermetic home** `/tmp/zo7iao-home`（独立 `daemon.listen` 端口、独立 plugins 目录、
独立 `~/.local/bin/seek` 之外的同一二进制）起 daemon，再用 `paseo run` 驱动真实会话。

为了不花真钱、不碰真端点，两轮都用仓内的 hermetic 假端点（`eval/tools/`，stdlib python3）：

| 轮 | 端点 | 意图 | SEEK_AUTO_COMPACT |
|---|---|---|---|
| ① 压缩轮 | `fake_paas_glm.py`（PROMPT=5000） | 让 auto-compact 真触发，看压缩标记走哪条通道 | `1000`（必触发） |
| ② bash 轮 | `fake_scripted_endpoint.py`（SCRIPT 里一个 `bash` 调用） | 让前台 bash 真的跑，看终端车道走哪条 | `off` |

读数（`bash scripts/acp-paseo-capability-check.sh <log>`，`/tmp/zo7iao-acp.log` 累计两轮 5 个 pid）：

```
   FAIL ① initialize advertises terminal + session.compaction (0/5 handshakes)
   FAIL ② agent→client terminal/* frames ≥ 1 (got 0)
   FAIL ③ compaction_update frames ≥ 1 (got 0, plain-text fallbacks 2)
   VERDICT ACCEPTANCE-NOT-MET
```

按 pid 拆开（`measure-capabilities.py` 的重组帧）可确认两轮各自都真的跑到了那一步：

| pid 对 | 轮 | 现有证据 | 缺的 |
|---|---|---|---|
| 62306（独） | 冒烟 | 1 握手 | — |
| 86449 + 86459 | ①压缩轮 | 1 握手 + 1 条 `agent_message_chunk`「Context compacted. This turn is finished…」（turn-end 压缩）、1 帧 `usage_update` | `compaction_update` |
| 11434 + 11444 | ②bash 轮 | 1 握手 + 12 帧 `tool_call`（bash 真跑）+ 1 条「Context compacted — continuing the task」（mid-turn 压缩） | `terminal/create` |

每轮都是**两个** pid（插件线的 agent 进程与会话进程各一），所以「7 次握手」的旧读数应读作 5。

轮①还留下两条正向证据，说明「压缩确实发生、但只走了文本兜底」：

- `usage_update` 一帧（上下文计量正常，`Context reached 24122 tokens (auto-compact at 1000)` 的 in-band 提示）；
- 收尾 `agent_message_chunk` 文本 `"Context compacted. This turn is finished — nothing was interrupted…"` ——
  正是 `cmd/seek/acp_compact.go` 的 fallback 分支（未申报 → 独立 `messageId` 的可见文本）；
- `compaction_update` **0 帧**：`acp: compaction markers enabled (client advertises session.compaction)` 这行 stderr 也不曾出现。

轮②：bash 调用真的执行了（`tool_call` + `tool_call_update` 带 `rawOutput.exitCode=0`），**但没有一帧 `terminal/create`** ——
前台 bash 走了本地路径，卡片里没有 `{type:"terminal",terminalId}` 内容块。同时 `elicitation/create` 1 帧照常出现
（插件线的表单能力确实到线上了），说明**只有 terminal/compaction 两项被漏报**，不是整张能力表都没生效。

## 3. 上游是否已修：逐字节读 app.asar（两版对比）

从两个 `app.asar` 里按 asar header 的 offset 取出同名文件
`/node_modules/@getpaseo/plugin/dist/server/acp-internal/connection.js`：

| 版本 | 文件大小 | 第 501 行（initialize 的 clientCapabilities） |
|---|---|---|
| stable 0.22.4 | 123626 B | `clientCapabilities: { elicitation: { form: {} } },` |
| nightly 0.22.5-nightly.20261224.1 | 126138 B | `clientCapabilities: { elicitation: { form: {} } },` |

`diff` 两个文件共 489 行，**全部落在 steering 那半边**（`pendingWirePromptIds`、`mergeTurnOutcome`、`deferTurnOnRunningTools`、
`steer(...)`、`latestSteerReply` …），没有一行碰 `clientCapabilities`。同 bundle 的 `BASE_ACP_CLIENT_CAPABILITIES` 两版都在
（各 3 处命中），`buildACPClientCapabilities(` 也各 3 处 —— 也就是说修的路径就在旁边，这条 literal 没接上去。

上游主分支同一时刻的 TypeScript 源（`packages/plugin/src/server/acp-internal/connection.ts`，raw.githubusercontent，
2026-12-25 取）第 821 行仍是同一句手写字面量 —— nightly 不是「旧构建」，是 main 就该这样。

上游 issue 状态（GitHub HTML，同日取）：`"state":"OPEN"`，label 依次为 `diagnosing → diagnosed → needs-maintainer`；
最新一条评论是 `paseo-bot` 2026-12-24T22:02:04Z 的回帖，**只谈了 steering 那半边**（结论是「保持 opt-in 在插件注册处」），
对第二条症状（能力表）一字未提。我方的评论 8050371212 在场。

## 4. 一条会误导后续判断的新读数：只补申报不补 handler 更糟

卡片里写的「等上游发布修好的构建」隐含一个假设：把 `terminal:true` 加进那个字面量就够了。读内嵌 SDK 后**不是**：

- `@getpaseo/plugin/node_modules/@agentclientprotocol/sdk/dist/acp.js:1113` 的 `legacyClientApp` **无条件**注册
  terminal 五方法，handler 体是 `await implementation.createTerminal?.(ctx.params)` —— 没有实现时返回 `undefined`；
- `registerAppRequest` 把这个返回值直接交给 `responder.respond(response)`，而
  `RequestResponder.respond` 是 `respondWithResult({ result: (response ?? null) })`（`jsonrpc.js:252`）——
  于是**未实现的 `terminal/create` 回的是 `{"result":null}`，不是 `-32601`**；
- seek 侧 `internal/acp/terminal.go` 的 `ParseCreateTerminalResult` 把空 id 读成硬错误（`no terminalId`），
  `cmd/seek/acp_terminal.go` 的 `trip()` 于是**当场熔断**：stderr 一行 `acp: terminal channel disabled for this session`，
  这次会话此后每个 bash 都本地跑。

结论：终端车道要求「**能力申报 + handler**」成对补齐；压缩标记车道只缺申报（插件线**已经有** `compaction_update` 的
handler —— `pendingCompactions` → `timeline.item {type:"compaction", status}`，两版都在）。这条已写进上游评论所指的
建议与 pitfalls（同一目录另一条 Paseo 双线路条目）。

## 5. 把判据固化成脚本（本卡唯一常驻产物）

`scripts/acp-paseo-capability-check.sh`：

- **裸跑（fixtures）**：在一份 mktemp 沙盒里造三份合成日志 —— 「未修上游形状」（只有 elicitation、无 terminal 帧、
  压缩退化成文本）必须判 **NOT-MET**；「已修形状」（capabilities 带 `terminal` + `session.compaction`、一帧外发
  `terminal/create`、一帧 `compaction_update`）必须判 **MET**；「方向反了」的那份（同一份改成把 `terminal/create` 记在
  入向 `<<`）必须仍判 **NOT-MET** 且只红在第②条 —— 这是本卡的一个真实教训：`<<` 是入向（client→seek）、`>>` 是出向
  （seek→client），拿 `<<` 数 seek 自己发的帧，接上修好的上游也照样读成 0。另有一份把一帧拆成 5 个 write chunk 的日志，
  必须能重组（防「逐行 grep 丢大帧」那个已记录的坑）。断言四个方向都咬得住，否则脚本自己红。
- **带参（真实闸）**：`bash scripts/acp-paseo-capability-check.sh <SEEK_ACP_LOG>`，三项判据逐条 PASS/FAIL + 一行
  `VERDICT ACCEPTANCE-MET|ACCEPTANCE-NOT-MET`，exit 0/1。
- 进 selftest 发现名单（`scripts/*.sh` 自动覆盖，无需登记），实测
  `bash scripts/selftest.sh acp-paseo-capability-check` → `fixtures ok`。

带参形态**不是车道能力**：它要一台装着修好版 Paseo 的机器 + 一次真会话，与沙盒无关。

## 6. seek 侧未改代码的理由（不是「没时间」）

- 上游没有拒绝修（issue 仍 OPEN、仍挂在 maintainer 队列），卡片写的「若上游拒绝修 → 评估 seek 侧降级方案并另开卡」
  的触发条件**未成立**；
- seek 侧的降级方案本身没有价值：不申报就不发（`NewCompactionUpdate` 的 `advertised` 闸）是 schema 的 MUST，
  而「忽略客户端的 `terminal:false` 也硬发 `terminal/create`」会直接吃到 `{result:null}` 并被熔断 —— 等于把一条能用的
  本地路径换成一条必败的往返。声明一个客户端没实现的能力，比不声明更糟（同目录 pitfalls 已有同形条目）。

兜底验证：本次改动不碰 `.go`，仍跑了一遍相关断言（`go test -race`，
`TestClientCapabilities_SupportsTerminal|SupportsCompaction|TestACPCompactMarker_InitializeArmsFromCapability|
TestACPAutoCompact_AdvertisedEmitsCompactionUpdates` + `TestACPBackend_Terminal|TestACP.*Terminal|TestParseCreateTerminal`
于 `./internal/acp ./cmd/seek`）：全绿，证明「一旦对端申报，两条车道都会用起来」在 seek 侧没有额外缺陷。

## 7. 留给主会话 / 人的交接（沙盒做不了的项）

1. **验收本体**：等上游发布修好的构建 → 装到主检出的 `/Applications/Paseo.app`（沙盒纪律禁止我动它）→ 跑一轮含 bash
   与一次压缩的 seek 会话（生产 daemon，`SEEK_ACP_LOG=/tmp/seek-acp.log`）→
   `bash scripts/acp-paseo-capability-check.sh /tmp/seek-acp.log`。三项全 PASS 才算闭合。**谁补证：主会话/人**。
2. **上游催办 / 复议**：若 maintainer 迟迟不动，可在 #14774 补一条只谈能力表的评论（本次复测的读数与「handler 必须成对」
   已在第 3/4 节备好）。**谁做：人**（我这边的 lane 不能调 GitHub API）。
3. **安装新版**：写 `/Applications/Paseo.app`（沙盒外正式文件）只能由主会话/人执行。
4. 临时产物（`/tmp/paseo-nightly/`、`/tmp/zo7iao-home/`、`/tmp/zo7iao-*.log`、`/tmp/sdk/`）不入库，可随时删。

## 8. 复现步骤（给下一个人）

```sh
# A. stable 读数（既有生产日志）
python3 docs/evidence/c_zo7iao/scripts/measure-capabilities.py /tmp/seek-acp.log /tmp/seek-acp.log.1
bash scripts/acp-paseo-capability-check.sh /tmp/seek-acp.log

# B. 新构建读数（hermetic home，不碰 /Applications）
#   1) 解包 nightly 到 /tmp/paseo-nightly/（unzip -d app）
#   2) 写 /tmp/zo7iao-home/config.json：独立 daemon.listen 端口 + plugins.seek-provider 指向本机
#      ~/.paseo/local-plugins/seek-provider 的副本 + agents.providers.seek.env 里塞
#      SEEK_ACP_PROVIDER=glm / GLM_BASE_URL=<fake endpoint> / SEEK_ACP_LOG=/tmp/zo7iao-acp.log
#   3) <nightly>/bin/paseo daemon run --home /tmp/zo7iao-home &
#   4) python3 eval/tools/fake_paas_glm.py &     # PROMPT=5000, PORT=<free>
#      <nightly>/bin/paseo run "report the context window" --home /tmp/zo7iao-home \
#        --provider seek --new-workspace local --cwd /tmp/zo7iao-ws --wait-timeout 90s
#   5) bash scripts/acp-paseo-capability-check.sh /tmp/zo7iao-acp.log

# C. 脚本自测（确定性、车道可跑）
bash scripts/selftest.sh acp-paseo-capability-check
```
