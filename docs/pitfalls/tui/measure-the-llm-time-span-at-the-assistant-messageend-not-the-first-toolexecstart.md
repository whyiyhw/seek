### Measure the LLM-time span at the assistant MessageEnd, not the first ToolExecStart
- **Saw**: the first exit-summary draft closed the per-turn LLM span at the first `ToolExecStart` (or `TurnEnd` for tool-less turns) — overcounting agent-side arg-parsing/tool-lookup, inconsistent across turn shapes.
- **Why**: pkg/agent events carry no timestamps, so timing is measured at the consumer; the sequence is `TurnStart → deltas → assistant MessageEnd → ToolExecStart…End → TurnEnd`, and only the assistant-role `MessageEnd` marks "stream done".
- **Fix**: close in `MessageEnd` for `RoleAssistant` (not `RoleTool`); defensively close + zero `turnStart` at `TurnEnd`/`AgentEnd`/`ErrorEvent` (`turnStart != zero` guard prevents double-close).
- **Lesson**: anchor a span to its real end event and exclude same-type non-matching events (`RoleTool`); a role check + zero-value guard prevents double/missed close.
- **Refs**: `internal/tui/update_agent.go:applyAgentEvent`, `internal/tui/summary.go`, `pkg/agent/agent.go`
