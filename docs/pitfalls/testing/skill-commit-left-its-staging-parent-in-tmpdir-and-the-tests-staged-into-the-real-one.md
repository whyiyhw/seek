### skill_commit left its staging parent in $TMPDIR — and the skill install tests staged into the real one
- **Saw**: 3717 `seek-skill-staging-*` dirs in `$TMPDIR` (oldest 12 days), 14 per `go test ./...` (2026-11-28, c_7wyr6t).
- **Why**: `Commit` renames `<parent>/pkg`, leaving `<parent>`; `skillmgr.Install` defers `RemoveAll(filepath.Dir(StagingDir))`, `skill_commit` didn't. `skillinstall_test.go` pinned `SEEK_HOME` not `TMPDIR`, so `MkdirTemp("")` hit the real temp.
- **Fix**: `skill_commit` drops the parent only on `Commit` success. `pinStagingTmp` pins `TMPDIR` plus Windows `%TMP%`/`%TEMP%` (windows-latest hit the shared runner temp) and asserts `os.SameFile` (c_hjsn2x); `TestCommit_UserScope`/`_ProjectScope` assert `os.TempDir()` empty, `_Denied`/`_NameMismatch` it survives; `TestCommit_StagingParentRemovedOnlyOnSuccess`.
- **Lesson**: `os.MkdirTemp("")` owns global `TMPDIR` as `paths.Home()` owns `SEEK_HOME` — prove where bytes land; a second caller inherits the first's `defer`s.
- **Refs**: `internal/skillmgr/skillmgr.go` (`Stage`), `internal/tools/skillinstall`, sibling `a-test-that-builds-a-project-asset-store-writes-into-the-real-seek-home…`
