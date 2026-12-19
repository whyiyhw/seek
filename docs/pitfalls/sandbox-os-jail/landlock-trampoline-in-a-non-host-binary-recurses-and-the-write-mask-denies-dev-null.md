### Landlock trampoline in a non-host binary recurses, and the write mask denies /dev/null
- **Saw**: ubuntu CI only: a sandboxed `echo` in `internal/tools/bash` timed out at 2m; the worker's `git push` exited 128 with `could not open '/dev/null'`.
- **Why**: `Argv` re-execs `os.Executable()`. A `go test` binary never calls `RunTrampolineIfRequested`, ignores the marker and re-runs its suite, which re-execs again. Separately, a handled `WRITE_FILE` covers `/dev/null`, which git opens O_RDWR.
- **Fix**: `Argv` exits 127 (`seek sandbox:`) unless the hook ran; test binaries call it in `TestMain` (2026-12-18: `cmd/seek`'s TestMain did not, so `TestSubagentYoloSandbox_ConfinesChildBash` passed the "outside denied" leg for the wrong reason and failed the "inside lands" leg on ubuntu; seatbelt hid it on macOS). `/dev/{null,zero,full}` get file-only rights (a directory right on a file returns EINVAL).
- **Lesson**: a re-exec target must prove it handles the re-exec. Port seatbelt's implicit grants too.
- **Refs**: `internal/sandbox/sandbox_linux.go`, `internal/tools/bash/main_test.go`
