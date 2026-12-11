### session/load of a deleted worktree failed the whole load — history unviewable
- **Saw**: Paseo resumes an archived agent by spawning `seek acp` in `~` and sending `session/load` with the agent's old cwd; when the worktree had been deleted (2 of 251 agents) the load errored and the client showed no history at all.
- **Why**: load did chdir + policy reanchor before replay, and treated a missing dir like any other anchor failure. "View" and "run" were one operation.
- **Fix**: `acp.ErrCwdGone` (missing or not-a-dir) → `loadDetached`: replay, record the session `cwdGone`, touch nothing shared (no chdir/reanchor/lane/install); `Prompt` refuses it with a `-32000` naming the dir, re-checking under the turn gate so a restored dir revives it.
- **Lesson**: resume targets outlive their directories; split replay from anchoring, and when the anchor is gone refuse loudly rather than run anywhere else.
- **Refs**: `cmd/seek/main.go:loadDetached`, `cmd/seek/acp_cwdgone_test.go`
