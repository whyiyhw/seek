### Cross-compile failure: platform-specific syscall in non-tagged file
- **Saw**: goreleaser failed `undefined: syscall.Kill` cross-compiling for Windows, though CI's `go build ./...` on a Windows runner passed; only release (all targets cross-compiled on one Linux runner) hit it.
- **Why**: `syscall.Kill(-pid, SIGKILL)` sat in `bash.go` without a build constraint; native Windows builds resolve platform-specific `syscall` re-exports, cross-compiles FROM Linux can't.
- **Fix**: `killProcessGroup(cmd)` split into `bash_unix.go` (`//go:build !windows`) / `bash_windows.go` (`//go:build windows`), like `detachStdin`; every Unix-only syscall behind a build tag.
- **Lesson**: native-Windows `go build ./...` is NOT a cross-compile guard — add `GOOS=windows GOARCH=amd64 go build ./cmd/seek` on the Linux runner mirroring the goreleaser matrix.
- **Refs**: `.github/workflows/ci.yml`, `internal/tools/bash/bash.go`, `internal/tools/bash/bash_unix.go`, `internal/tools/bash/bash_windows.go`
