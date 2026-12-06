### kill before the wrapper reports a pid recorded a kill it never performed
- **Saw**: `seek kill <id>` on a task whose record had only the spawner's `start` fact (no pid yet) printed `killed (SIGTERM)`; `seek ps` folded it to `killed` while the real task kept running — signal 0 went nowhere.
- **Why**: the record is two facts from two processes (spawner: metadata, wrapper: pid); `Runner.Kill` only guarded `Terminal()` and `Zombie`, so the sub-second `starting` window fell through to `sig(t.PID=0, SIGTERM)` (a no-op) plus an unconditional `killed` append.
- **Fix**: `Kill` refuses when `t.PID == 0` with a "still starting; retry in a moment" error and writes nothing — the record stays `starting` so the next `seek kill` works. `internal/taskproc/runner.go`; test `TestRunner_KillDuringStartWindowRefuses` (commit on drive/c_wvd7a7).
- **Lesson**: in an append-only fact log, "we tried" and "it happened" must not share a line — a fact written after an operation must be gated on that operation's own precondition (here: a real pid), or an observer later believes a lie it cannot undo.
- **Refs**: `internal/taskproc/runner_test.go`, `docs/prd/archive/feature-task-lifetime.md` §1.3
