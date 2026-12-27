### Cron run lost stdout — cmd.Wait before the pipe reader drained
- **Saw**: macOS CI `TestSpeakerSibling_FiresOnCronTerminalEvent` got an empty run summary instead of the stub's `hi from cron`.
- **Why**: `internal/routines` `tick.go`/`trigger.go` read `StdoutPipe` in goroutines but called `cmd.Wait()` before `streamersWG.Wait()`; Wait closes the read end at exit, so unread output is dropped, in real run records and notifications too.
- **Fix**: `cmd.Stdout`/`Stderr` = `chunkWriter` (os/exec owns the copy, Wait drains it) + `cmd.WaitDelay = outputDrainDelay` so a grandchild holding the pipe can't hang Wait; `exec.ErrWaitDelay` maps to completed.
- **Lesson**: with `StdoutPipe`, drain before Wait; better, hand os/exec an io.Writer and bound it with WaitDelay.
- **Refs**: `internal/routines/tick.go`, `internal/routines/trigger.go`, `internal/routines/output_drain_test.go`
