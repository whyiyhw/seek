### `reasoning_content` rule for V4 thinking is the OPPOSITE of the old reasoner — conditional on tool_calls
- **Saw**: multi-turn V4 thinking session, tool_call in turn 1 → turn 2 400: `The 'reasoning_content' in the thinking mode must be passed back to the API`. `pkg/deepseek.StripReasoningContent` stripped it from every assistant message.
- **Why**: pre-V4 `deepseek-reasoner` (retired 2026-07-24) REJECTED retained prior `reasoning_content`; V4 thinking reverses this for tool-call turns — passed back in all later turns — plain assistant turns (no tool_calls) may still drop it.
- **Fix**: `StripReasoningContent` keeps `reasoning_content` where `len(ToolCalls) > 0`, strips elsewhere; a test asserts the resend body (Refs).
- **Lesson**: provider contracts can REVERSE between major versions — a load-bearing rule turns 100% wrong; re-validate every "must" against the vendor doc on model-family upgrades.
- **Refs**: `pkg/deepseek/stream.go:StripReasoningContent`, `pkg/agent/agent_test.go:TestAgent_PreservesReasoningContentOnToolCallTurns`, api-docs.deepseek.com/guides/thinking_mode
