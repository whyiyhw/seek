### The terminal lifecycle observer must be the LAST defer registered — and must not inherit the cancelled ctx
- **Saw**: c_xt6ql7 near-misses: (1) `defer reg.NotifyStop(...)` registered after `defer close(out)` runs post-close — `for ev := range ch` returns before the side effect lands; (2) `NotifySubagentStop` in `runAndFinish` fires after `sp.cancel()`: shell hooks get `sp.runCtx` = `context.Canceled`, `exec.CommandContext` kills `bash -c` at once (audit row written, exit -1, command never runs).
- **Why**: defers run LIFO; a terminal event reports on a cancelled thing, it isn't part of it — inheriting cancellation is always wrong.
- **Fix**: `PromptFiles` defer order: currentEvents cleared → Stop → `close(out)`; `NotifyStop`, `NotifySubagentStart`/`NotifySubagentStop` dispatch with `context.WithoutCancel(ctx)`, nil-guarded (`WithoutCancel(nil)` panics). `TestAgent_Stop_*`, `TestSubagentStartStop_*`.
- **Lesson**: every terminal observer: last defer in its goroutine + `context.WithoutCancel`.
- **Refs**: `pkg/agent/agent.go:PromptFiles`, `internal/subagent/manager.go:runAndFinish`, `docs/prd/feature-orchestration.md` D15
