### ACP transcripts carry `effort: ""` although they ran at max
- **Saw**: restoring a session's saved effort on `session/load` would drop every older Paseo conversation from max reasoning to none.
- **Why**: `session.New` never sets `Effort`; only TUI exit paths copied `ag.Effort()` into the header, so ACP-lane transcripts were written with `""` while the agent ran at the process default `max`. `""` on disk also means a deliberate "off" — the two are indistinguishable.
- **Fix**: c_zbxkgu — `saveTurn` now persists `ag.Effort()`; `LoadSession` restores a non-empty value and reads `""` as the process default, not "off" (an explicit "off" pick in Paseo therefore does not survive a reload).
- **Lesson**: before restoring a header field, check every writer of it; an omitempty default that the writers never filled is "unknown", not "zero".
- **Refs**: `cmd/seek/main.go` LoadSession / saveTurn, `cmd/seek/acp_paseo_test.go:TestACPBackend_Effort_PersistAndLoad`.
