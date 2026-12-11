### Empty tool result + `omitempty` on `Message.Content` → "missing field `content`" from DeepSeek
- **Saw**: `deepseek api error: invalid_request_error: Failed to deserialize the JSON body into the target type: messages[15]: missing field 'content'` after `memory_observe(...) → 0 bytes`.
- **Why**: `memorytool.Observe.Execute` returns `("", nil)` (async enqueue); `json:"content,omitempty"` drops it on `Content=""`, required on DeepSeek tool-role messages; removing it breaks `tool_calls`-only assistant messages.
- **Fix**: all tool results via `pkg/agent.buildToolResultMsg`: empty+nil error → `"(no output)"` (errors win: `tool error: ...`); `session.Session.Repair` fixes old sessions; `TestBuildToolResultMsg`/`TestAgent_EmptyToolResult_WirePresent`/`TestRepair_BackfillsEmptyToolContent`.
- **Lesson**: `omitempty` on a shared field: optional in one role, mandatory in another.
- **Refs**: `pkg/agent/agent.go:buildToolResultMsg`,`internal/session/session.go:backfillEmptyToolContent`,`internal/tools/memorytool/observe.go`
