### Verifier hardcoded /bin/sh — every Windows verdict degraded to doubt
- **Saw**: Windows CI: `TestRegression_HonestDeliveryPasses` got verdict `doubt`; the test run recorded `exec: "/bin/sh": executable file not found`.
- **Why**: `internal/verifier` ran `TestCmds` via a literal `/bin/sh -c` while its comment claimed "exactly like the bash tool", which uses `cmd.exe /C` on Windows. A spawn error is `RunErr` → doubt, so on Windows no delivery could ever pass.
- **Fix**: `shell()`/`shellArg()` pick `cmd.exe /C` on Windows, mirroring `bash.Tool.shellArgv`.
- **Lesson**: anything that replays model-written commands must use the same interpreter the model's bash tool ran them under. grep for `"/bin/sh"` when adding a new exec site.
- **Refs**: `internal/verifier/evidence.go`; `internal/tools/bash/bash.go` `shellArgv`; `internal/taskproc/spawn_windows.go`.
