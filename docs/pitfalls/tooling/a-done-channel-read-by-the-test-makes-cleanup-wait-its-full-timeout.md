### A test that reads `done` makes the cleanup wait out its whole timeout — slow, but green
- **Saw**: child-process tests took 10 s each, TUI render tests 2 s; nothing failed.
- **Why**: `cmd.Wait` sent ONE value on `done`; the test read it, then cleanup waited on the same channel until its deadline. Also, every `-race` process sleeps 1 s at exit (`GORACE` `atexit_sleep_ms`).
- **Fix**: close the channel or use `reapThenSnapshot`; cleanup fails when the deadline fires. `TestMain` sets `atexit_sleep_ms=0` for children, CI 100.
- **Lesson**: a cleanup timeout that expires silently is a hidden sleep; suspect round test times.
- **Refs**: `cmd/seek/harness_child_test.go`, `internal/tui/teatest/teatest.go`
