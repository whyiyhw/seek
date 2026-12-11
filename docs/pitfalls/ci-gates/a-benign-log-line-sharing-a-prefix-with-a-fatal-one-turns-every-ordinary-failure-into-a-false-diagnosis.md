### A benign log line sharing a prefix with a fatal one turns every ordinary failure into a false diagnosis
- **Saw**: seek's runner-failure detector substring-matched `"seek sandbox:"` — safe only as every such line in `internal/sandbox/sandbox_linux.go` ends in `os.Exit(127)`.
- **Why**: dsh's launcher prints `landlock-run: partial enforcement (older Landlock ABI)` on success; matching the `landlock-run:` prefix + nonzero exit made ripgrep's exit 1 ("no matches") a sandbox failure, breaking `glob`/`grep` on old-ABI hosts.
- **Fix**: per-line marker match minus an exact-compared notice list (a prefix test = same ambiguity); empty, so new informational `seek sandbox:` lines join it same-change (`TestDiagnoseSandbox_BenignNoticeIsNotRunnerFailure`).
- **Lesson**: subtract informational lines explicitly, match per line.
- **Refs**: `internal/tools/bash/sandboxhint.go:benignSandboxNotices`,`internal/tools/bash/sandboxhint_test.go`, dsh `docs/postmortem/0004-landlock-partial-notice-misclassified-child-failures.md`
