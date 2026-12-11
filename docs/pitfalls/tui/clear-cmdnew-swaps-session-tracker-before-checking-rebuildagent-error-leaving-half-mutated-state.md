### /clear (cmdNew) swaps session/tracker before checking RebuildAgent error, leaving half-mutated state
- **Saw**: on a transient RebuildAgent timeout, `/new` had already swapped `m.opts.Session` to a fresh empty session, saved it to disk, and reset `m.opts.Tracker` (losing cumulative cost) — subsequent prompts sent the OLD agent's messages under the NEW session ID with zero cost tracked.
- **Why**: order was persist old session → new session + save → reset tracker → RebuildAgent → check error: both mutations committed before the failure-prone call.
- **Fix**: persist old session → RebuildAgent → check error → only on success swap session + reset tracker.
- **Lesson**: run the failure-prone step first and mutate state only after it succeeds (validate, then mutate).
- **Refs**: `internal/tui/commands.go:cmdNew`
