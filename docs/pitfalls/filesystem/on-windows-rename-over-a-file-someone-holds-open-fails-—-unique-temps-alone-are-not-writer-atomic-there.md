### On Windows, rename over a file someone holds open fails — unique temps alone are not writer-atomic there
- **Saw**: after `internal/atomicfile` landed (macOS green), CI windows-latest failed the concurrent-writer tests with `rename …tmp …manifest.json: Access is denied`, memory loads hit `being used by another process`, and `acp.log` rotation silently never happened.
- **Why**: `MoveFileEx(REPLACE_EXISTING)` fails while any handle on the target lacks `FILE_SHARE_DELETE` (every `os.Open` does) or another rename onto it is in flight. The same applies to renaming an open log.
- **Fix**: on Windows the rename retries ACCESS_DENIED / sharing violation within 2s (cmd/go robustio). `atomicfile.ReadFile` and the trace log open with `FILE_SHARE_DELETE`. Elsewhere it is the plain os calls.
- **Lesson**: a filesystem concurrency fix verified only on macOS is unverified. Push a branch and dispatch CI before merging.
- **Refs**: `internal/atomicfile/atomicfile_windows.go`, `internal/acp/tracelog_windows.go`.
