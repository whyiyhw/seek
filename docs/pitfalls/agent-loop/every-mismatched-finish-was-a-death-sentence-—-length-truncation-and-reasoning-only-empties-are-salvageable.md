### Every mismatched finish was a death sentence — `length` truncation and reasoning-only empties are salvageable
- **Saw**: two 11-21 flash-lane deaths: large-arg `Write` tool_calls hit `finish_reason="length"` (16K cap) → turn refused, session over (628903ab); `reasoning_content`-only `finish=stop` → empty-guard error (c_geyjoo).
- **Why**: the guards protect correctness (orphan `tool_call_ids`; empty assistant 400s) but needn't kill: `length` has a known cause, reasoning-only is already billed/rendered.
- **Fix**: `length`+`tool_calls`: drop calls, keep text or stamp `truncationMarker`, nudge "被输出上限截断（max_tokens=N）… 一次只发一个调用、参数拆小"; `truncationHardStop=2` consecutive → error, productive turns reset. Reasoning-only: `errReasoningOnlyEmpty` (not `canRetry`) books `emptyResponseMarker`.
- **Lesson**: uncommittable turn ≠ dead session: drop the bad part, book a wire-legal marker, gate on consecutive failures; mark only where `started` is known.
- **Refs**: `pkg/agent/agent.go`,`pkg/agent/agent_test.go` (`TestAgent_LengthTruncatedToolCalls_SalvagedAndNudged`,`TestAgent_ReasoningOnlyEmpty_SelfHealsWithoutRetry`), c_7kco3z c_jdel6u
