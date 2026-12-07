### `agent_end` 的 token 是会话至今累计 —— 对 `-resume` 链上的 `agent_end` 求和会把历史重复记账
- **Saw**: 真 seek 打一个 usage 恒定的假端点（每次请求实报 prompt 7），fresh → `-resume` → `-resume` 三次调用，`agent_end.prompt_tokens` 依次读 7 / 14 / 21；`turn_end` 每次都是 7。10 步 resume 链上对 `agent_end` 求和得 5500，真实计费是 1000（5.5 倍）。
- **Why**: `agent_end` 报的是 `cache.Tracker.Cumulative()`，而 `-resume` 时 `cmd/seek/main.go` 先把先前会话保存的 usage 经 `Tracker.SetBase` 回放进 tracker（本意是让状态栏显示会话累计）。所以它是存量（会话线走到哪了），不是流量（这次调用花了多少）；`turn_end` 才是单次请求的流量。
- **Fix**: `eval/run.sh` 的 `billed_tokens`：同一 session 的 `agent_end` 只取末段，不同 session / 无 session_id（`-no-save`）的调用相加。`scripts/eval-ablate-test.sh` ④ 用真二进制把这对契约钉死——seek 侧断言 100/200/300，eval 侧断言行记 300（card c_bf4q4x）。
- **Lesson**: 两条。① 从 JSONL 事件里读「计费量」之前，先分清它是流量还是存量；带 `-resume` 的链上，存量相加就是重复记账。② 手写的合成事件流只能证明「读法符合你假设的语义」，钉不住语义本身——重派前的求和修法在手写流上自洽且全绿。跨系统契约（seek 的输出 ↔ eval 的读法）要用真二进制 × 可控端点来钉，数据由对方产生，不由测试作者编。
- **Refs**: `cmd/seek/main.go`（`tracker.SetBase` 与 `agent_end` 组装处）、`internal/cache/cache.go`（`SetBase` / `Cumulative`）、`eval/run.sh`（`billed_tokens`）、`scripts/eval-ablate-test.sh` ④、card c_bf4q4x
