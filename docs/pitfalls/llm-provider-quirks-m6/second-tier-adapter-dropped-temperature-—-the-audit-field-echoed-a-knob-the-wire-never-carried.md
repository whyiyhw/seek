### 适配器把 deepseek.ChatRequest 翻成 llm.ChatRequest 时漏掉 Temperature —— 审计字段说有、wire 上没有

- **Saw**: `seek judge` 走二线车道（openai/anthropic/gemini/glm/opencode/opendesign/compatible）时请求体不带 `temperature`，而输出 `_meta.temperature=0` 照旧；PRD §4 D6 的确定性钉子只在 DeepSeek 一线生效。
- **Why**: `cmd/seek/autopilotcron.go` 的 `llmChatClient.Chat` 逐字段手写翻译，**手写清单**随 `llm.ChatRequest` 长大而漂移；`Temperature` 加进来时没人回头看这处翻译点，单测也只断言它当时覆盖的字段。
- **Fix**: 转发 `Temperature: req.Temperature`（nil 保持 nil = wire 无 key，显式 0 原样送达）；`cmd/seek/autopilotcron_test.go` 的 `TestLlmChatClient_TemperatureRidesThrough` 用表驱动钉住两个状态。card c_zjvbvt。
- **Lesson**: `_meta` 里被 echo 的旋钮必须有「确实上了 wire」的测试，否则审计字段只是自述；跨类型的手写翻译点每加一个字段都要在**另一端**补断言。
- **Refs**: `cmd/seek/autopilotcron.go` (llmChatClient.Chat), `pkg/llm/llm.go` (ChatRequest.Temperature), `internal/judge/judge.go` (WithTemperature), `docs/pitfalls/go-language/a-float64-omitempty-knob-cannot-express-explicit-zero-—-and-zero-is-the-point.md`
