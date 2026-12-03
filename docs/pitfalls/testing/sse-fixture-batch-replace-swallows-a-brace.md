### Batch string replacement on an SSE fixture swallowed a brace — surfaced as an unrelated test's deterministic timeout
- **Saw**: a batch find/replace renaming a tool name inside an inline SSE `data:` line in `pkg/agent/agent_test.go` made `TestAgent_CancelDuringToolCallStreamDoesNotPoisonHistory` fail 10/10 with "never saw MessageStart from blocking server" — a different test than the edit, deterministic.
- **Why**: the pattern captured two trailing `}}`, the replacement had one → invalid JSON in the `data:` payload; the deepseek stream reader hit a decode error before any `EventToolCallDelta`, so `MessageStart` never fired and the 2s wait expired. Escaping hid the corruption in the diff.
- **Fix**: exact single-site pattern, bytes verified with `od -c` against the original line; 0/10 failures. (c_cs4dw6, 2026-11-22)
- **Lesson**: embedded JSON/SSE literals are byte contracts: after any scripted edit `od -c` the line against git HEAD; a "timeout" in a streaming test after touching fixtures elsewhere in the file → suspect the fixture, not goroutine timing.
- **Refs**: `pkg/agent/agent_test.go`, `pkg/deepseek/stream.go`, AGENTS.md §Code conventions.
