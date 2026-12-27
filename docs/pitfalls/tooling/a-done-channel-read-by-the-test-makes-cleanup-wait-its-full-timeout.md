### A test that reads `done` makes the cleanup wait out its whole timeout — slow, but green
- **Saw**: ACP / pty child-process tests took 10 s each, TUI render tests 2 s, CI 5 min; nothing failed.
- **Why**: `cmd.Wait` sent ONE value on `done`; the test read it, then cleanup selected on the same channel and sat until its deadline. Separately, every `-race` process sleeps 1 s at exit (`GORACE` `atexit_sleep_ms`): each test binary, and each child re-executing it.
- **Fix**: close the channel or read through `reapThenSnapshot`, and make cleanup `t.Errorf` when the deadline fires. `TestMain` sets `atexit_sleep_ms=0` for children; CI sets 100.
- **Lesson**: a cleanup timeout that expires silently is a hidden sleep. Look for tests whose time is a round number.
- **Refs**: `cmd/seek/harness_child_test.go`, `internal/tui/teatest/teatest.go`, `.github/workflows/ci.yml`
