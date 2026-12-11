### Second-tier streams had no retry and swallowed sc.Err() — one HTTP/2 PROTOCOL_ERROR killed a whole round
- **Saw**: an opencode round died on `openai: http: Post "https://opencode.ai/inference/go/openai/v1/chat/completions": stream error: stream ID 37; PROTOCOL_ERROR; received from peer`.
- **Why**: `pkg/llm/provider/openai/client.go` (`streamBody`) did one bare `c.http.Do`, no retry (tier one has `retry.go` + `pumpChatStream`); `compatible.New` → `openai.NewCompatible` left opencode/glm/opendesign naked; `canRetry` matched neither a Do error nor the EOF never surfaced from `sc.Err()`.
- **Fix**: `openStream` retries transport/5xx/429 once@500ms; `pumpStream` re-opens a pre-event break; `readStreamBody` checks `sc.Err()`; attempts reuse the marshalled `[]byte`; a post-delta break commits the partial turn with `stream_error:`/`decode_error:` so `canRetry` re-issues.
- **Lesson**: "flaky" is a hypothesis — without `sc.Err()` on the tail, transport error and silent model look identical.
- **Refs**: `pkg/llm/provider/gemini/client.go:parseStream`, `pkg/deepseek/stream.go:pumpChatStream`, `pkg/agent/agent.go:canRetry`, c_koutux / c_54hsls / c_lqtt2m / c_pzq2h6
