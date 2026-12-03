### Two parallel writers of the SAME content-addressed blob race on a shared `.tmp` filename
- **Saw**: checkpoint's concurrent-snapshot test failed with ~half the expected events; warnings logged "rename ... .tmp ... : no such file or directory".
- **Why**: `storeBlobLocked(sha, content)` used a fixed `<bp>.tmp` then `os.Rename(tmp, bp)`; two goroutines hashing the same blob each Stat-miss, WriteFile(tmp), Rename — the winning rename erases the .tmp path, so the loser's WriteFile succeeds but its rename fails.
- **Fix**: swap fixed-name `<bp>.tmp` for `os.CreateTemp(dir, base+".tmp.*")` so each writer gets its own scratch path, then absorb the "target already exists" race after `Rename` errors by checking `Stat(bp)` and dropping our tmp copy. Commit (M9.1).
- **Lesson**: content-addressed storage forgives losing the race (winner's bytes equal yours) but not sharing a `.tmp` filename — unique tmp name per writer or a per-blob mutex; unique-tmp wins (simpler, lock-free).
- **Refs**: `internal/checkpoint/file.go:storeBlobLocked`, `internal/checkpoint/checkpoint_test.go:TestFile_ConcurrentSnapshots`
