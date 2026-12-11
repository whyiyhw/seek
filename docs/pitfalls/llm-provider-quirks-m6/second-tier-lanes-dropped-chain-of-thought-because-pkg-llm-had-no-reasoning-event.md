### Second-tier lanes dropped chain-of-thought because pkg/llm had no reasoning event
- **Saw**: thinking reached TUI / ACP `agent_thought_chunk` only on DeepSeek, not GLM / OpenCode / OpenDesign; thinking-only turns booked "budget exhausted by hidden reasoning" though CoT streamed.
- **Why**: `pkg/llm`'s event sum type had no reasoning case; openai adapter's `streamDelta` had only `content` + `tool_calls`. Gateways send `reasoning_content` (DeepSeek/GLM) or `reasoning` (OpenDesign), some both (same text).
- **Fix**: `llm.ReasoningDelta`; adapter takes `reasoning_content` else `reasoning` (never both), non-strings ignored, counted as emitted. `runTurnLLM` accumulates `ReasoningContent`, streams `MessageDelta{Reasoning:true}`; `llm.Message` has no reasoning slot → request bytes unchanged (`TestRunTurnLLM_ReasoningNeverOnWire`). c_7caqcj.
- **Lesson**: lane A has a feature B silently lacks → check the generic sum type first — no case, no adapter can emit it.
- **Refs**: `pkg/llm/provider/openai/reasoning_test.go`; anthropic `thinking_delta` / gemini `thought` unmapped.
