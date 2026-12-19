<!-- pitfalls-absorbed: original-section: filesystem -->
### [已吸收] Check-then-write is a blind-overwrite guard with a hole in it
- **Saw**: (design-time) v1 was `observer.Check(path)` then `os.WriteFile` — passes single-threaded tests, still clobbers anything created in between (the user's editor, a build, a `git checkout`).
- **Why**: the check answers a question about the past. dsh returns an INTENT (`createIfAbsent` / `replaceIfVersion`, `packages/fs/fs-observation-policy/src/index.ts:65-71`) resolved under a per-target lock, published via `link()` — no window.
- **Fix**: `fsobserve.Plan` returns a `Decision` (guarded? exists? token?); `write.writeGuarded` re-establishes it at the syscall — absent target → `O_CREATE|O_EXCL` (EEXIST = race winner, refused); present target → open without `O_CREATE`, stat the **fd** not the path, compare the token, then truncate+write.
- **Lesson**: a guard run before the operation guards a snapshot — make the property the syscall's precondition (`O_EXCL`, CAS, fd-scoped check); the disabled path needs its own branch.
- **Refs**: `internal/fsobserve/fsobserve.go:Plan`, `internal/tools/write/write.go:writeGuarded`, `internal/tools/write/write_test.go:TestWriteGuarded_ExclusiveCreateRefusesRaceWinner`
- **已吸收**: 同根合并进 `write-blind-overwrite-guard-three-layers-missing-racy-keyed-on-content-state.md`（2026-12-19；本条为该根因下的一个症状，细节保留在此） → `docs/pitfalls/filesystem/write-blind-overwrite-guard-three-layers-missing-racy-keyed-on-content-state.md`
