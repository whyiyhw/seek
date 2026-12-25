# c_qi3l36 证据：session/close 实现 + 会话表淘汰

日期 2026-12-25。分支 `drive/c_qi3l36`。本卡改 seek 产品代码（`internal/acp`、`cmd/seek`、`scripts/acp-smoke-test.sh`）。

一句话结论：`session/close` 现在被 dispatch 并回 `{}`（不再 -32601），`initialize` 按 schema 的对象形状申报
`sessionCapabilities.close`；关闭先存盘再丢内存态，**同一进程里「一次 load 再 close」循环下 RSS 不再随会话数线性增长**
（下面的实测：不 close 40→138MB，close 26→27MB）。

## 1. 现场（卡片原文的复述）

- 14h 里 29 次 `session/close`，全部回 `{"code":-32601,"message":"method not handled: session/close"}`。
- 调用方 Paseo `acp-agent.js` 的 `closeLoadedSession`：`if (!probe.initialize.agentCapabilities?.sessionCapabilities?.close) return;`
  —— 而 seek 只申报了 `list`，所以除了那 29 条错误帧（1s 超时 `.catch` 全吞），**客户端本来就不再来**。
- `grep 'delete(b.sessions'` 零命中：每个 session/new 与 session/load 都塞进一份带完整历史的 `*session.Session`。
- 现场进程 pid 77661 跑 7h23m、RSS 144MB（同线其余进程 21–29MB）。

## 2. 真二进制 trace：close 的帧与结果（`scripts/acp-smoke-test.sh` §3h 的同一形状）

`scripts/close-trace.py`（本目录）起 `SEEK_ACP_LOG` 的真 `seek acp`，initialize → session/new → close → 再 close：

```
caps: {"list": {}, "close": {}}                    # 申报（对象在场=支持）
close #1: {"jsonrpc":"2.0","id":3,"result":{}}      # 正常 result，不是 -32601
close #2: {"jsonrpc":"2.0","id":4,"error":{"code":-32000,"message":"unknown session …"}}
stderr 末行: acp: session closed id=… (live sessions=0)
trace: session/close requests=2  errors=0  -32601=0  results=1
```

`scripts/acp-smoke-test.sh` 的 §3h 在真二进制上再钉四条：close 回 result 且表项释放；关闭后 prompt 回「was closed」
（不静默回落）；未知 id 回 -32000；**transcript 仍在、session/load 仍可复载**（close 不是墓碑）。

## 3. 内存实测：close 真的把内存还回去

`scripts/rss-probe.py`（本目录）造 60 份 transcript（每份 2500 条 ~300B 消息，约 750KB），按 Paseo 的真实形状
**一次 load 一个、随即 close**（对照组不 close），每 10 个采样一次 RSS：

```
transcripts=60 x 2500 msgs (one at a time, Paseo's shape)
NO close : RSS MB every 10 loads: [40, 62, 81, 103, 119, 138, 138]
WITH close: RSS MB every 10 loads: [26, 27, 27, 27, 27, 27, 27]
growth no-close 40->138 MB, with-close 26->27 MB
```

对照组（不 close）线性涨到 138MB —— 与现场 144MB 同一量级；close 版全程平在 26–27MB。

## 4. 为什么必须连「共享机器」一起清

只删表项还不够：installed 会话的历史同时存在于 agent 的消息切片与 `b.sess` 槽位，那才是最大的一份。

同形状的一次性「40 份全 load 再全 close」实验（`GOGC` 默认）里：
- 只删表项时 RSS 从 16MB 涨到 162MB，close 后仍是 162MB（堆留 83MB）—— 单次读数上看不出释放；
- installed 时连共享机器一并复位后，第 3 节的**循环**形状（load 一个 close 一个）把每份历史逐轮释放，
  RSS 全程 26–27MB。
- 说明：Go runtime 不会立刻把空闲堆还给 OS，所以「全 load 再全 close」的单点读数仍可能偏高；验收口径取
  **「同样操作序列下 RSS 是否随会话数线性增长」**（第 3 节的对照实验），而不是单点绝对值。Paseo 的真实形状正是
  load 一个、close 一个，所以第 3 节就是该口径。

## 5. 未做的验收项（沙盒外，交接）

- 「真实 Paseo 关闭一次会话，SEEK_ACP_LOG 里不再出现 -32601」：需要在装有 Paseo 的本机会话里跑（本卡只做到
  真二进制 + 同形状的 trace，见 §2）。**上游还有一个前置**：Paseo 0.22.4 / 0.22.5-nightly 的插件线
  `initialize` 手写 clientCapabilities（c_zo7iao，getpaseo/paseo#14774），只影响 `terminal`/`session.compaction`；
  `sessionCapabilities.close` 是 **agent 侧**申报、客户端读它的 response，不受那段手写影响 —— 但仍需一次真机复测确认。
- 「长跑一次 ≥5h 的 Paseo 会话后 RSS 不再随 session 数线性增长」：同上，需要真机长跑；本卡给的是同形状的
  加速对照实验（§3），量级与现场的 144MB 一致。
