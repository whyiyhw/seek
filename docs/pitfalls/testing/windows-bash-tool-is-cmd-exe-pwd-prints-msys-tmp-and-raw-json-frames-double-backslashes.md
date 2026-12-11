### Windows bash tool is cmd.exe: `pwd` prints MSYS /tmp/…, and raw JSON frames double backslashes
- **Saw**: `TestACPMultiSessionE2E_TwoSessionsCrossing` timed out on Windows waiting for the session dir in a frame; the `pwd` output was `/tmp/Test…/002`.
- **Why**: the bash tool runs `cmd.exe /C` on Windows. `pwd` is not a cmd builtin, so Git's MSYS `pwd.exe` on PATH ran and printed the POSIX form. And a native path can never match raw `params` bytes, where each `\` is escaped as `\\`.
- **Fix**: on Windows the canned upstream sends `cd` (the cmd builtin, native form). The test anchors sessions on EvalSymlinks'd dirs (this also expands 8.3 `RUNNER~1`) and matches the JSON-escaped path.
- **Lesson**: a Windows path asserted against raw JSON must be JSON-escaped first. POSIX commands in Windows tool tests depend on what is on PATH.
- **Refs**: `cmd/seek/acp_multi_e2e_test.go`
