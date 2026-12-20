<!-- pitfalls-absorbed: original-section: filesystem -->
### [已吸收] A size+mtime freshness token misses the rename-over, which is how most tools change files
- **Saw**: a `(size, mtime)` token; formatters, codegen and `git checkout` rename a temp file over the target — same size common, coarse mtime can match → a stale write passes as unchanged.
- **Why**: size/mtime are CONTENT STATE, not file identity , which rename-over changes.
- **Fix**: token = `(dev, ino, size, mtime)`, like dsh's `dev:ino:size:mtimeNs:ctimeNs` (`packages/fs/fs-local/src/fsio.ts:74-75`), on Unix via `fi.Sys().(*syscall.Stat_t)`. Elsewhere `FileInfo` can't tell (Windows needs an open handle): `ident_other.go` returns `(0, 0)` — degrade to size+mtime, no fake identity equating unrelated files.
- **Lesson**: "changed?" ≠ "same file?" — agents' environments break the second; the regression test pins size AND mtime equal so only the inode differs.
- **Refs**: `internal/fsobserve/ident_unix.go`,`internal/fsobserve/fsobserve.go:Token`,`internal/fsobserve/fsobserve_test.go:TestCheck_RenameOverIsDetected`
- **已吸收**: 同根合并进 `write-blind-overwrite-guard-three-layers-missing-racy-keyed-on-content-state.md`（2026-12-19；本条为该根因下的一个症状，细节保留在此） → `docs/pitfalls/filesystem/write-blind-overwrite-guard-three-layers-missing-racy-keyed-on-content-state.md`
