### A panic-recover defer must sit INSIDE the stop observer — LIFO decides who reports the outcome
- **Saw**: `PromptFiles` panic containment (with a `NotifyStop` observer on `main`): recovering right after `defer close(out)` makes the observer see `Finish="max_turns"` (zero-ish default).
- **Why**: the rule ("terminal observer is the LAST defer, runs before `close(out)`") orders it only vs the close; only a defer registered after it runs first and can change what it reads.
- **Fix**: recover registered AFTER the Stop observer, before the `currentEvents` reset: sets `stopFinish = "error"`, emits `ErrorEvent`; observer reports the honest finish (c_vfgeam).
- **Lesson**: `PromptFiles` defer order is contract: `currentEvents` cleared → panic recover → Stop observer → `close(out)`; observers last, mutators just after, all before close.
- **Refs**: `pkg/agent/agent.go:PromptFiles`,`docs/pitfalls/hook-memory/the-terminal-lifecycle-observer-must-be-the-last-defer-registered-…`,`pkg/agent/termination_test.go`
