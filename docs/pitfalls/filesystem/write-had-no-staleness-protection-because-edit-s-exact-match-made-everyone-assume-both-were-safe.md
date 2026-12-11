### `write` had no staleness protection because `edit`'s exact-match made everyone assume both were safe
- **Saw**: `edit` is safe by construction (exact `old_string` + occurrence count) so the whole mutation surface was assumed safe; `write` is bare `os.WriteFile` — it replaces a file never read or changed since.
- **Why**: opposite failure modes: edit's guard lives in its semantics, write's has none; checkpoints only help if a human notices the clobber — never in an unattended run.
- **Fix**: `internal/fsobserve`: `read` records a (size, mtime) token per path; `edit`/`write` refresh after mutation; `write` REFUSES (not warns) when the target exists and is unseen or changed.
- **Lesson**: two tools sharing a category may not share the SAFETY PROPERTY. A stat token beats a content hash: `read` serves windowed views — hashing a 100 MB log for a peek costs a full read.
- **Refs**: `internal/fsobserve/fsobserve.go`、`internal/tools/write/write.go`、`internal/tools/write/write_test.go:TestWrite_ReadThenWrite_Integration`、`packages/fs/fs-observation-policy/src/index.ts:91-114`
