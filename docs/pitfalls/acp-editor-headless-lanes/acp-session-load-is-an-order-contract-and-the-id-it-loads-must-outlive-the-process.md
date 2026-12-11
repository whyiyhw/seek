### ACP session/load is an ORDER contract, and the id it loads must outlive the process
- **Saw**: `loadSession` was `false` since 柱 P (paseo/Zed never resumed).
- **Why**: (1) replay rides notifications; paseo registers the native id BEFORE awaiting load — result-first drops it; (2) `session/new` id was `filepath.Base(cwd)`: no file, cwd-bound; (3) ACP never called `store.Save` (TUI/print/rpc do).
- **Fix**: `session/load` inline in dispatch (replay+result: one write mutex); `cmd/seek/acp_replay.go` replays user/assistant→`*_message_chunk`, tool_calls/results→`tool_call(_update)`, skips system; `acpBackend.LoadSession` (`cmd/seek/main.go`): load→`Repair()`→`AnchorSession(cwd)`→`subagent.ResolveRoute`→`*b.sess = *loaded`→`ag.Reset`; `NewSession`→`session.ID`; `Initialize` sets `LoadSession` iff store-backed; `Prompt` calls `saveTurn` per `agent.TurnEnd`.
- **Lesson**: `loadSession:true` = durable ids AND replay.
- **Refs**: `internal/acp/server.go`,`docs/prd/archive/feature-paseo-provider.md` §2.4
