# c_jisow4 证据：SEEK_ACP_LOG 一行一帧（写端按流装行）

日期 2026-12-25。分支 `drive/c_jisow4`（返工第 1 轮：上一轮会话在 20:51Z 异常结束时已把改动留在盘上，
本轮到 20:52Z 开工，原样续做并补完验证/落盘；返工第 2 轮：只改说明与注释里与事实不符的 4 处，
代码与测试未动，逐条见 §1 末与 §3）。

## 0. 症状与根因

- 症状（卡片）：172 MB 生产日志里 164 个入站片段逐行 `json.loads` 失败（26%）；`initialize` 被切在
  `…{"protoco"`（64 B）就断——专为 debug 握手而开的日志读不出握手。
- 本机复测生产日志（`/tmp/seek-acp.log` + `.1`，均是旧二进制所写；13:05 PST 快照）：入站行失败率 **58.18%**
  （.1，110 行中 64 行）与 **79.76%**（现行，84 行中 67 行）；两份日志里的 `initialize` 帧 **10/10、8/8 全碎**。
- 根因：`internal/acp/tracelog.go` 旧 `TraceLog.write` 给每次 `write(2)` 块加前缀并立刻落盘（不带 `\n`
  也落），一帧 JSON 因此跨多行；逐行解析只在帧一次读完时成功。

## 1. 修法（`internal/acp/tracelog.go`）

- 写端按流装行：`<<` 与 `>>` 各自缓冲未结束的尾巴（`TraceLog.pending[tag]`），遇到 `\n` 才把整帧
  渲染成一行 `<UTC ts> pid=<pid> <tag><frame>\n`；一次 `write(2)` 落盘（批内整帧合成一次写，保留原子性）。
- `Close` flush 残留帧；空写 `Write(nil)` 仍打一行带前缀空行（「无帧也看得出进程活着」）。
- 单帧超过 `tracePendingMax`（4 MiB，永不换行的坏流）时把缓冲落成一行，内存有界。
- 缓冲尾巴复制一份（不 alias 调用方 stdin 读缓冲）。
- 测试：`internal/acp/tracelog_test.go` 共 10 个 `TestTraceLog_*`——原有 4 个，**新增 6 个**（切帧一行可解析
  `SplitFrameIsOneParsableLine`、两 tag 独立、Close flush、尾不 alias、超长流有界、多进程 6×20 帧不交错含
  两半写入）；另把原有的 `EveryLineCarriesTimestampAndPid` 的「切帧」段改成整帧一行并加了空写断言。
- flush 时机（返工第 2 轮实测 `/tmp/jisow4-seek acp`，`SEEK_ACP_LOG` 指向临时文件）：写半帧后发
  SIGTERM、stdin 保持打开 → 1.5s 后进程仍在、日志里没有那半帧（`Serve` 只在 `Decode` 前查 ctx，
  `server.go:706`）；随后关 stdin（EOF）→ `Serve` 返回、`runACP` 的 `defer tl.Close()` 把残尾打出一行。
  所以注释/文档写的是「使 `Serve` 返回的退出（stdin EOF 等）会 flush；仅 SIGTERM 而 stdin 未关时不保证」。

## 2. 验收逐项

| # | 验收 | 结果 | 证据 |
|---|---|---|---|
| ① | 单测：一帧从中间切成两次写入 → 1 行可 json 解析 | 过 | `TestTraceLog_SplitFrameIsOneParsableLine`（64 B 切点）、`TestTraceLog_TagsBufferIndependently`、`TestTraceLog_MultiProcessAppendNoSplice`；把 `tracePendingMax` 改成恒真（模拟旧行为）时前两条即红 |
| ② | 真实 Paseo 一轮后 python 逐行 `json.loads` 失败率 <1%（基线 26%） | 过（沙盒内） | 见 §3：真 Paseo 0.22.4 daemon + 真 `seek acp`（本分支二进制），6 并发一轮：旧二进制入站失败 **17.02%**（48/282，`initialize` 12/12 碎）→ 新二进制 **0.00%**（0/252，`initialize` 12/12 完整）；同一测量脚本对生产 `/tmp/seek-acp.log*` 复核为 58–80%（旧二进制） |
| ③ | 多进程同文件追加行不交错（pid 前缀） | 过 | `TestTraceLog_MultiProcessAppendNoSplice`（6 子进程 ×20 帧，每帧分两半写；每行恰一个 pid 前缀、逐行可解析、按 pid 各 20 行）；§3 真 Paseo 6 并发同文件：帧行 583 逐行可解析（`<<` 252 + `>>` 331），12 个 pid = 6 个主进程各 77 行（38 `<<`/39 `>>`）+ 6 个会话进程各 4 行 `<<` 与 12–22 行 `>>`（共 121 行） |
| ④ | `go test -race ./internal/acp` 绿 | 过 | `ok github.com/whyiyhw/seek/internal/acp 3.594s`（`-count=1`）；`gofmt -l internal/acp/` 空 |

## 3. 真实 Paseo 复测（沙盒内，无真 key）

环境（上一轮搭好，仍在盘上；本轮到 13:11 PST 重跑 verification 轮）：

- `paseo` 0.22.4（`/opt/homebrew/bin/paseo`），两个 hermetic home：`/tmp/jisow4-old-home`（端口 64472，
  provider 指向 `/Users/whyiyhw/.local/bin/seek`，即**改动前**的生产二进制）与 `/tmp/jisow4-home`
  （端口 64471，provider 指向 `/tmp/jisow4-seek`：本分支源码 `go build -o /tmp/jisow4-seek ./cmd/seek`）。
- 两者用同一插件代码（`/tmp/jisow4-plugin/index.server.ts`，与 `~/.paseo/local-plugins/seek-provider`
  同源，只换二进制路径）；模型端点是仓内假端点 `eval/tools/fake_paas_glm.py`（端口 50199，`PROMPT=5000`），
  不是真端点。日志文件分别是 `/tmp/jisow4-old-acp.log`、`/tmp/jisow4-acp.log`。
- 本轮命令：各 6 个 `paseo run "Use the list_dir tool on the current directory then reply with OK-$i" \
  --home <home> --provider seek --new-workspace local --cwd /tmp/jisow4-ws --wait-timeout 180s` 并发同起；
  两份日志都是同一形态（6 个并发 agent，各带插件线主进程 + 会话进程，共 12 个 pid、同文件追加；每个 pid
  另有一行启动 banner，所以文件行数 = 帧行 + 12，旧 598、新 595 行，逐行都有 pid 前缀）：
  `/tmp/jisow4-old-acp.log` 由**改动前**二进制（`/Users/whyiyhw/.local/bin/seek`）写——6 个主进程各 79 行
  （40 `<<` / 39 `>>`，共 474），6 个会话进程共 112 行（各 7 行 `<<`；pid 77751 29 行、78153 19 行、77957/78032/78083/78245 各 16 行）；
  `/tmp/jisow4-acp.log` 由本分支新二进制写——6 个主进程各 77 行（38 `<<` / 39 `>>`，共 462），6 个会话进程共
  121 行（各 4 行 `<<`；pid 66069 20、66070 23、66071 19、66072 17、66073 26、66074 16 行）。
  新日志合计：帧行 462 + 121 = 583（`<<` 6×38 + 6×4 = 252，`>>` 6×39 + 97 = 331），加 12 banner = 595 行。
  按入站行数，旧的每个主进程多 2 行（`initialize` 被切成 3 段），每个会话进程多 3 行（`initialize` 切成 3 段、
  `session/new` 切成 2 段）；旧的会话进程出站 70 行、新的 97 行，那是各轮 session/update 条数不同。
  两份日志的逻辑入站帧同为 252（旧日志 282 行入站 = 252 帧 + 30 个续行碎片，其中 48 行单独 `json.loads` 失败）。

读数（`docs/evidence/c_jisow4/scripts/measure-lines.py`，逐行 `json.loads`，按前缀剥离；下表是 13:11 PST 的
快照读数）：

```
jisow4-old-acp.log: bytes=1019464 pids=12 payload=586 bad=48 (8.19%) inbound=282 bad=48 (17.02%) initialize=12 bad=12
jisow4-acp.log:     bytes=1026141 pids=12 payload=583 bad=0  (0.00%) inbound=252 bad=0  (0.00%) initialize=12 bad=0
```

快照之后（21:40:38–21:41:37Z）仍在跑的旧 home daemon 向 `/tmp/jisow4-old-acp.log` 追加了 12 行（6 个会话进程
各补一条 `session/close` 入站 + 一条 `-32601` 出站），现在对活文件重跑会读到 `bytes=1021138 payload=598
inbound=288 bad=48 (16.67%)`——多出的 6 条入站都能解析，前后对比仍是旧 17.0% → 新 0%。上文 §3 与 §2 ③
的逐 pid 行数都是快照口径（旧 586 帧行 / 新 583 帧行）。

前后样本前 9 行见 `logs/before-old-binary-head.log` / `logs/after-new-binary-head.log`（完整日志约 1 MB，
不入库）。测量脚本可对任何 SEEK_ACP_LOG 文件重跑（`python3 docs/evidence/c_jisow4/scripts/measure-lines.py <path>`）。

## 4. 落盘调整（`docs/pitfalls/`）

- 上轮新增的坑条（1604 B）让台账超预算（`weight.sh --check`: 520905B / 519500B，超 1405B）。
- 按 `docs/pitfalls/README.md`「Same-root consolidation」（余量 <1% 时同根合并，原件逐字搬进
  `absorbed/`）：把旧条 `acp-tracelog-lines-are-not-frames-a-per-line-trimmer-drops-the-biggest-ones.md`
  `git mv` 进 `absorbed/`（加 `[已吸收]`、首行元数据、指针行），新条压缩为同根合并条
  （`acp-tracelog-one-line-was-not-one-frame-…md`，1103 B）。
- `weight.sh --check docs/pitfalls`: **519403B / 519500B，余量 97B**；`pitfalls-count.sh --check` OK
  （live=508 absorbed=40）。返工第 2 轮在本沙盒重跑两条均为 rc=0（上一轮该脚本被权限层拒，未跑）。
- `docs/guide-zed.md` §6 同步「一行就是一帧」；返工第 2 轮改为：先剥前缀再 `jq`（`sed -E 's/^[^ ]+ pid=[0-9]+ (<<|>>) //'`），
  flush 口径改为「使 `Serve` 返回的退出（stdin EOF 等）会 flush；仅 SIGTERM 而 stdin 未关时不保证」。
- `scripts/acp-paseo-capability-check.sh` 头注/`frames()` docstring 改为「c_jisow4 之前的二进制所写日志如此，
  重组保留以兼容旧日志」（逻辑未动）。

## 5. 未做 / 交接

- 无产品或验收缺口。真 Paseo 复测用的是仓内假端点（无真 key），若要在真端点（DeepSeek/GLM）上再取一轮
  逐行失败率，交主会话/人按 §3 同法跑（不属本卡验收必做）。
- 未 push、未合 main、未动 `~/.local/bin/seek`（生产二进制保持改动前版本，沙盒只用 `/tmp/jisow4-*` 副本）。
