### Paseo waits out a quiet window for slash commands an agent never sends — send an empty `available_commands_update`
- **Saw**: seek never sent `available_commands_update`; Paseo's first `listCommands()` for every seek agent blocked until its timeout.
- **Why**: Paseo's ACP provider waits for the inventory after `session/new` (`waitForInitialCommands`, 1.5 s default, 600 ms quiet window per batch) and only an EMPTY batch settles it immediately (`acp-agent.js` `available_commands_update` case).
- **Fix**: c_zbxkgu — `SessionStarted` (after the new/load response) always sends the inventory: installed skills, or `availableCommands: []`.
- **Lesson**: "optional" ACP notifications can be load-bearing for a client's latency; read the client's wait logic, not just the schema.
- **Refs**: `internal/acp/updates.go` SessionStarter, `cmd/seek/acp_commands.go`.
