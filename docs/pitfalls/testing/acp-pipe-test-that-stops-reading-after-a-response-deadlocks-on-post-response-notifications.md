### ACP pipe test that stops reading after a response deadlocks on post-response notifications
- **Saw**: after merging `SessionStarted` (available_commands_update), `TestACPWire_LoadMissingCwd_PromptGetsJSONRPCError` hung `cmd/seek` until the 10m timeout.
- **Why**: the server writes those notifications on its read loop after the response. The test's per-call reader quit at the matching id, so the write blocked on the unbuffered `io.Pipe`. The read loop stalled, and the next `enc.Encode` request blocked with no timeout.
- **Fix**: one reader drains s2c for the whole test and forwards responses on a channel.
- **Lesson**: a pipe-driven protocol test must drain server output for its whole life, not per call. Real clients do, so only tests hit this.
- **Refs**: `cmd/seek/acp_cwdgone_test.go`; `internal/acp/server.go` SessionStarter.
