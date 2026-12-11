### t.Cleanup(chdir) after t.TempDir() breaks Windows TempDir removal
- **Saw**: Windows CI: `testing.go:1369: TempDir RemoveAll cleanup: unlinkat … The process cannot access the file because it is being used by another process.`
- **Why**: `t.TempDir()` registers its cleanup via `t.Cleanup` (LIFO); `t.Cleanup(func() { os.Chdir(cwd) })` registered *before* `t.TempDir()` runs *last*, after removal of the dir CWD is still in. Unix unlinks an in-use dir; Windows refuses.
- **Fix**: `t.TempDir()` first, chdir-back `t.Cleanup` second — LIFO restores CWD before removal (`d20e446`).
- **Lesson**: `t.TempDir()` + `os.Chdir()` in reverse order is a latent Windows-only failure; `defer os.Chdir(prev)` is safe (runs before `t.Cleanup` callbacks).
- **Refs**: `internal/tools/skillinstall/skillinstall_test.go:TestCommit_ProjectScope`; `cmd/seek/acp_inject_test.go:injectBackend` (2026-12: helper registered chdir-back before the test's FIRST `t.TempDir()`, which registers the root's one RemoveAll)
