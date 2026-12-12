### Cron run lost stdout — cmd.Wait before the pipe reader drained
- **Saw**: macOS CI `TestSpeakerSibling_FiresOnCronTerminalEvent`: body `completed in 4750h55m34s` instead of the stub's `hi from cron` — the run summary was empty.
- **Why**: `internal/routines` `tick.go`/`trigger.go` read `StdoutPipe` in goroutines but called `cmd.Wait()` before `streamersWG.Wait()`; Wait closes the read end at exit, so unread output is dropped (os/exec docs: "incorrect to call Wait before all reads from the pipe have completed"). Real product loss: run records and notifications.
- **Fix**: `cmd.Stdout`/`Stderr` = `chunkWriter` (os/exec owns the copy, Wait drains it) + `cmd.WaitDelay = outputDrainDelay` so a grandchild holding the pipe can't hang Wait; `exec.ErrWaitDelay` maps to completed. `TestTick_OutputSurvivesFastExit`, `TestTick_GrandchildHoldingPipeStillCompletes`.
- **Lesson**: with `StdoutPipe`, drain before Wait; better, hand os/exec an io.Writer and bound it with WaitDelay.
- **Refs**: `internal/routines/tick.go`, `internal/routines/trigger.go`, `internal/routines/output_drain_test.go`
