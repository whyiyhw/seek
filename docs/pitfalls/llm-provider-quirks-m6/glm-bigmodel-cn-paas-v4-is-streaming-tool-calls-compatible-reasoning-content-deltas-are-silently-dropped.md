### GLM (bigmodel.cn paas/v4) is streaming-tool_calls compatible; `reasoning_content` deltas are silently dropped
- **Saw**: `--provider glm` smoke (glm-5.3, coding-plan key): tool loop and plan mode worked; stats `cache hit 0/0 ratio n/a`, TTFB 11.8–42.5s.
- **Why**: OpenAI Chat Completions shape — `delta.tool_calls[]` keyed by `index`, `finish_reason:"tool_calls"`, final-chunk usage (`stream_options.include_usage` honored) — plus `reasoning_content` deltas the openai wire types don't declare; `encoding/json` skips them: thinking is dead air, cache stats empty.
- **Fix**: none needed: `compatible.New` + pinned default `https://open.bigmodel.cn/api/paas/v4/chat/completions` as `case "glm"` in `buildProvider`; if silent thinking hurts UX, pass `reasoning_content` through (deepseek's Reasoning shape).
- **Lesson**: verify "OpenAI-compatible" thrice: streaming tool_calls delta shape, usage-in-stream opt-in, what your wire types DON'T parse.
- **Refs**: `cmd/seek/main.go:buildProvider` (`glmBaseURL`),`pkg/llm/provider/openai/client.go:streamDelta`,`docs/book/chapter-14.md`
