### 网关抖一下就是「整轮死」——两次尝试、一个固定 500ms，两层各自发预算
- **Saw**: `openai: http: Post "https://amr-link.open-design.ai/v1/chat/completions": unexpected EOF (after 2 attempts)`，一次 EOF 就终结整轮（OpenDesign lane，2026-12）。
- **Why**: (a) 预算只有 2 次尝试、退避固定 500ms、不分失败类，而网关上「抖动 5~30 秒」是常态；(b) open 与 read 各带一份 `maxRetries`，线上真天花板是 attempts²，"(after N attempts)" 只报一层；(c) `pkg/llm/provider/openai` 与 `pkg/deepseek` 各抄一份常量块；(d) `Retry-After` 从未被读。
- **Fix**: 抽出 `pkg/retry`（只依赖 stdlib，两 lane 都可 import——layer-lint 只禁 `pkg/deepseek → pkg/llm`）；`Policy{Attempts, Base, Max, Jitter, TimeoutWait, TimeoutAttempts, Attempts per class, Budget}` + 一个 `Ladder` 贯穿 open 与 read（同一池子计数，`N attempts` 即 N 次 POST）；按失败类分流——Fast 0.5/1/2/4s（±25% jitter，累计 ≤ 8s），Timeout 只 1 次（3s 后），Empty 上限 2 次（每次都全 prompt 重付），429/503 的 `Retry-After` 原样遵守、超 `Max` 即停；非流式调用（Chat/Search/ASR/TTS/上传）仍一次重试，重发整份 payload。
- **Lesson**: 「重试次数」是分层概念——会话层、agent 层、传输层各有预算，任一写成常量都会被别处重复发明，线上天花板没人算得清；收敛到一个 package、一个 Ladder 实例，"(after N attempts)" 才是真的。
- **Refs**: `pkg/retry/retry.go`、`pkg/llm/provider/openai/client.go`（`newLadder`/`openStream`/`pumpStream`）、`pkg/deepseek/retry.go`（`retryCallWith`/`WithRetryPolicy`）、`pkg/deepseek/stream.go`、卡 c_46gjsq
