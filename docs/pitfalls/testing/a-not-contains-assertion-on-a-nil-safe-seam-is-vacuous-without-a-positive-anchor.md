### 判据只活在一个「nil 就放行」的探针上——探针为 nil 时断言恒绿，等于没证
- **Saw**: c_ple2ns 的验收②要求「让 fake 工具回显 env 值，落盘 session 的 JSONL 里 grep 不到该值」。按直觉写成的回归测试读的是 `agent.Messages()` 与 `SaveTo` 落盘文件，两层断言都过——直到把 seam 那行 `msg.Content = r.String(...)` 临时改掉重跑：测试照样绿，因为 `New` 没从环境里取到值、`redactor` 为 nil，而 `nil` 的 `Redactor.String` 是文档写明的 no-op。红灯要靠显式 `t.Fatal` 钉住「New 确实构建了 redactor」才出来。
- **Why**: 「nil-safe 的装饰器」是产品面的正确设计（测试、无凭证会话都不该分支），但它同时让**唯一那条断言**的失败模式变成静默：断了线 = 没有 redactor = no-op = 输出照旧 = 「grep 不到密钥」这条反向断言自动成立。反向断言（`not contains`）本来就无法区分「脱敏了」和「什么都没做」，它需要一个正向前置。
- **Fix**: `pkg/agent/redact_seam_test.go` 里两处正向锚：①`t.Setenv` 之后先断言 `ag.redactor != nil`（否则 `t.Fatal("the output-side seam is not wired")`）；②落盘那层同时断言存在 `[redacted]` 标记（不只是「没有密钥」）。另配一条反向用例（无凭证环境下输出必须逐字节不变），把「什么都没做」变成合法预期而非盲区。
- **Lesson**: 写「不该出现 X」的断言时，先问「如果这段代码根本没跑，测试会不会也绿」；会绿的，必须在同一条路径上补一个「它确实跑了」的正向证据（探针非 nil / 标记存在 / 计数器 > 0）。`nil` 即 no-op 的写法越优雅，这条越重要。
- **Refs**: `pkg/agent/redact_seam_test.go`、`internal/redact/redact.go` `String`（nil-safe 契约）、`pkg/agent/agent.go` `buildToolResultMsg`
