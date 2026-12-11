### A shebang stub can't be the exec target on Windows — re-exec the test binary from TestMain
- **Saw**: Windows CI only: `TestRunner_SpawnShape` / `TestRun_SpawnsAndPrintsHandle` died with `exec: "…\seek-stub": executable file not found`.
- **Why**: the "seek binary" was a `#!/bin/sh` script; CreateProcess runs only PE files (`.exe`), so a renamed script would not help either.
- **Fix**: `TestMain` acts as the stub when an env var is set (it survives `childenv` scrubbing); `Exe = os.Executable()`. The detached stub keeps its cwd and log handle until it exits, so a cleanup retries `RemoveAll` before `t.TempDir`'s (LIFO).
- **Lesson**: a fake executable must be a real binary; the Go-native one is the test binary. Wait for any detached child to exit before Windows `TempDir` cleanup.
- **Refs**: `internal/taskproc/runner_test.go` `TestMain`; sibling `subprocess/exec-ing-an-extensionless-go-build-…`.
