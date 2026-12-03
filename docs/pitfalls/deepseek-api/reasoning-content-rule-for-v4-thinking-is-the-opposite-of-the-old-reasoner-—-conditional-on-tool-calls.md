### `reasoning_content` rule for V4 thinking is the OPPOSITE of the old reasoner — conditional on tool_calls
- **Saw**: V4 thinking 多轮里 turn 1 有 tool_call，turn 2 拿 400：`The 'reasoning_content' in the thinking mode must be passed back to the API`；`pkg/deepseek.StripReasoningContent` 无条件清该字段。
- **Why**: V4 改了契约：pre-V4 的 `deepseek-reasoner`（2026-07-24 退役）拒收回传的 `reasoning_content`；V4 thinking 对 tool-call 轮反过来——后续所有轮必须回传，无 tool_calls 的普通 assistant 轮仍可丢。
- **Fix**: `StripReasoningContent` 在 `len(ToolCalls) > 0` 时保留，其余剥离；`TestAgent_PreservesReasoningContentOnToolCallTurns` 断言重发 body。
- **Lesson**: provider 契约会在大版本间反向——上一代承重的坑对下一代可能 100% 错，换模型家族时逐条对厂商文档复核每个「必须」。
- **Refs**: `pkg/deepseek/stream.go:StripReasoningContent`, `pkg/agent/agent_test.go:TestAgent_PreservesReasoningContentOnToolCallTurns`, api-docs.deepseek.com/guides/thinking_mode
