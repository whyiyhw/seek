### Injecting filesystem failure for cross-OS tests: chmod lies, file-as-dir is honest
- **Saw**: (design-time, M-B1) "failed skill write leaves no partial state" used a `chmod 0500` parent to fail `MkdirAll`/`WriteFile`; Windows dirs still `mkdir`, so injection silently succeeds and the third CI OS fails.
- **Why**: Windows `os.Chmod` sets the FILE read-only attribute; dirs keep ACLs. `stat("<file>/child")` is `ENOTDIR` on Unix, `ENOENT` on Windows — error branches aren't portable.
- **Fix**: a regular FILE where a dir must go (`<proj>/.seek`); assert the CONTRACT (error + zero residue via walk): `internal/skillmgr/writeproject_test.go` `TestWriteProjectSkill_FailureLeavesNoPartialState`. Whole store: file at the moved dir's path (`internal/compact` `blockStore`, c_hjsn2x); a dir AT a target file fails only after atomicfile's 2s Windows rename retry.
- **Lesson**: injection must fail for the same reason on all three OSes, else assert the invariant. Windows `Perm()` is synthesized (0666/0777) — gate only mode asserts on `runtime.GOOS`.
- **Refs**: `.github/workflows/ci.yml`
