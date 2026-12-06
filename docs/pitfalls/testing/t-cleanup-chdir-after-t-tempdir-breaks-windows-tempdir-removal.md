### t.Cleanup(chdir) after t.TempDir() breaks Windows TempDir removal
- **Saw**: Windows CI failed with `testing.go:1369: TempDir RemoveAll cleanup: unlinkat … The process cannot access the file because it is being used by another process.` in `TestCommit_ProjectScope`.
- **Why**: `t.TempDir()` registers its cleanup via `t.Cleanup` (LIFO). When the test registered `t.Cleanup(func() { os.Chdir(cwd) })` *before* calling `t.TempDir()`, the chdir-back ran *last* — after TempDir removal tried (and failed on Windows) to delete a directory CWD was still inside. Unix allows unlinking a directory in use; Windows doesn't.
- **Fix**: call `t.TempDir()` first, register the chdir-back `t.Cleanup` second — so chdir-back runs first (LIFO), restoring CWD before removal. Commit `d20e446`.
- **Lesson**: combining `t.TempDir()` + `os.Chdir()`: the reverse ordering is a latent Windows-only failure. `defer os.Chdir(prev)` is safe (runs before `t.Cleanup` callbacks); `t.Cleanup` is not.
- **Refs**: `internal/tools/skillinstall/skillinstall_test.go:TestCommit_ProjectScope`
