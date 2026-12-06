### Attributing a failure to the sandbox needs three gates, because the errno text alone is worthless
- **Saw**: scanning output for "Permission denied" / "Operation not permitted" to blame the sandbox is usually wrong — both are common in ordinary tool output (root-owned file, bad chmod, `find` on `/proc`).
- **Why**: the errno text describes the syscall result, not its cause: a denial and an ordinary permission problem are byte-identical in stderr.
- **Fix**: three gates, all required: `t.sandbox != nil`, non-zero exit, platform signature (EPERM darwin/seatbelt, EACCES linux/landlock). Runner failure uses seek's own `seek sandbox:` / `sandbox-exec:` marker, not exit code (127 also means "command not found"), and is checked FIRST.
- **Lesson**: before diagnosing from a string, ask what ELSE produces it. Validate against a REAL denial — hand-written errno text proves only the matcher (`TestBash_SandboxDenial_IsAttributed`).
- **Refs**: `internal/tools/bash/sandboxhint.go`、`internal/tools/bash/sandboxhint_test.go`、`internal/tools/bash/sandbox_test.go:TestBash_SandboxDenial_IsAttributed`、`packages/sandbox/sandbox/src/index.ts:95-116`
