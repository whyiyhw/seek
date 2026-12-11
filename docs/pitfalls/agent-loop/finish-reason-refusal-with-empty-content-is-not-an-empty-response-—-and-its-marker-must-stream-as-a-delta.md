### `finish_reason:"refusal"` with empty content is not an "empty response" — and its marker must stream as a delta
- **Saw**: refusal (HTTP 200, zero deltas, `finish_reason:"refusal"`, `safety_check` opt-in) hit `agent: model returned an empty response`; the first marker fix rendered blank.
- **Why**: empty guard judges shape, not finish_reason — but a refusal is an empty that IS the answer; the TUI commits accumulated deltas (`m.curContent`), not `MessageEnd`'s `Message`.
- **Fix**: `isSafetyRefusal(finish)` (`refusal` | `content_filter`) runs BEFORE the guard → `safetyRefusalMarker` becomes assistant content via MessageStart/MessageDelta; no ErrorEvent/retry/AutoContinue; `pkg/agent/agent_test.go:TestAgent_SafetyRefusal_*` (one request; marker in history + deltas).
- **Lesson**: finish_reason before shape guards; synthetic content via the delta path.
- **Refs**: `pkg/agent/agent.go` (`runTurnDeepSeek`), `internal/tui/update_agent.go:350`, `docs/prd/archive/feature-deepseek-app-api.md` §5
