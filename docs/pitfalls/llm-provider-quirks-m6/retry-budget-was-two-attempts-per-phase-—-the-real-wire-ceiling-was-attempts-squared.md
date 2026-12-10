### 网关抖一下就是「整轮死」——两次尝试、一个固定 500ms，两层各自发预算
- **Saw**: `openai: http: Post "https://amr-link.open-design.ai/…": unexpected EOF (after 2 attempts)`——一次 EOF 终结整轮（OpenDesign，2026-12）。
- **Why**: 预算 2 次、退避固定 500ms、不分失败类，而网关抖 5~30 秒是常态；open 与 read 各带一份 `maxRetries`，真天花板是 attempts²，报错只报一层；openai 与 deepseek 各抄一份常量；`Retry-After` 从未被读。
- **Fix**: 抽 `pkg/retry`（仅 stdlib，两 lane 可 import）：一个 `Ladder` 贯穿 open+read（`N attempts` 即 N 次 POST）；按类分流——Fast 0.5/1/2/4s ±25% jitter（累计 ≤8s）、Timeout 1 次（3s 后）、Empty ≤2 次、429/503 遵守 `Retry-After`（超 `Max` 即停）；非流式调用仍一次重试。
- **Lesson**: 重试次数是分层概念（会话/agent/传输），任一层写常量都会被别处重复发明；收敛到一个 package、一个 Ladder，"(after N attempts)" 才是真的。
- **Refs**: `pkg/retry/retry.go`、`pkg/llm/provider/openai/client.go`（`newLadder`）、`pkg/deepseek/retry.go`、卡 c_46gjsq
