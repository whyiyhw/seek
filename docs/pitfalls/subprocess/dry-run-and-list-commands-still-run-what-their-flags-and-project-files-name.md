### Dry-run and list commands still run what their flags and project files name
- **Saw**: bash's no-approval list matched only the first words: `go vet -toolexec=…` and `make -n` ran programs, even in plan mode.
- **Why**: `make -n` runs `$(shell …)` and `+` lines; `pnpm ls` loads `.pnpmfile.cjs`, yarn `yarn-path`; `npm ls` writes and deletes logs where `.npmrc` says; `go list` calls hg (`.hg/hgrc`); `go mod download` writes `go.sum`; quotes and globs hide flags; cmd.exe tries `./go.bat` first.
- **Fix**: `readonly.go`: allowlisted flags, plain words, programs outside the project; make and npm-likes dropped; `.hg` writes gated.
- **Lesson**: before calling a command read-only, ask what its flags and project files can start.
- **Refs**: `internal/tools/bash/readonly.go`, `internal/permission/permission.go:inVCSDir`, `cmd/seek/read_gate_e2e_test.go:TestReadGateE2E_SafeCommandsCannotRunPrograms`
