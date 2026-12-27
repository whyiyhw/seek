### A project folder on PATH runs its programs unasked
- **Saw**: with the project's `bin` on PATH (direnv, npm), the unasked `go version` started a program that `go.mod`'s `toolchain` line named, `go env` its `cc`, and seek's own startup its `git`.
- **Why**: we checked only where `go` itself lies; go looks up toolchains, compilers and git by name, git its filters. `git`, `sandbox-exec`, ACP's `env` and `cmd.exe` were the first on PATH.
- **Fix**: `childenv`: `OutsidePath` hides the project's folders from unasked go commands, `Git` does so for every git seek starts and refuses one from the project (guarded); others: fixed paths.
- **Lesson**: vet what a program looks up, not only the program: an unasked call gets its own PATH.
- **Refs**: `internal/childenv/path.go`, `internal/guards/git_test.go`, `cmd/seek/read_gate_e2e_test.go:TestReadGateE2E_ProjectProgramsOnPath`
