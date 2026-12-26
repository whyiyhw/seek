### 判据只活在一个「nil 就放行」的探针上——探针为 nil 时断言恒绿，等于没证
- **Saw**: c_ple2ns 验收②要求「fake 工具回显 env 值，落盘 session 的 JSONL 里 grep 不到该值」。回归测试读 `agent.Messages()` 与 `SaveTo` 落盘文件，两层都过——把 seam 那行 `msg.Content = r.String(...)` 改掉重跑照样绿：`New` 没从环境取到值、`redactor` 为 nil，而 `nil` 的 `Redactor.String` 是文档写明的 no-op。
- **Why**: 「nil-safe 的装饰器」是产品面的正确设计，但它让**唯一那条断言**的失败变成静默：断了线 = no-op = 「grep 不到密钥」自动成立。反向断言（`not contains`）分不清「脱敏了」和「什么都没做」，需要一个正向前置。
- **Fix**: `pkg/agent/redact_seam_test.go` 两处正向锚：①`t.Setenv` 之后先断言 `ag.redactor != nil`；②落盘那层同时断言存在 `[redacted]` 标记。另配一条反向用例（无凭证环境下输出逐字节不变），把「什么都没做」变成合法预期。
- **Lesson**: 写「不该出现 X」的断言时先问「这段代码根本没跑，测试会不会也绿」；会绿的，在同一条路径上补一个「它确实跑了」的正向证据（探针非 nil / 标记存在 / 计数器 > 0）。
- **Refs**: `pkg/agent/redact_seam_test.go`、`internal/redact/redact.go` `String`（nil-safe 契约）、`pkg/agent/agent.go` `buildToolResultMsg`
