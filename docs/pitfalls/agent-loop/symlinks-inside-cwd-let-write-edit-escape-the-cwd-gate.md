### Symlinks inside CWD let `write`/`edit` escape the CWD gate
- **Saw**: a symlink `<cwd>/escape → /tmp/other` accepts writes via `Check(KindWrite, Path: "<cwd>/escape/x")` even in `ModeDeny`, landing the file at `/tmp/other/x` — outside the directory the policy is supposed to protect.
- **Why**: `permission.isWithin` compares path strings (filepath.Abs + filepath.Rel) without resolving symlinks via `filepath.EvalSymlinks`, so the policy sees "starts with cwd → allow" while the subsequent `os.WriteFile` follows the symlink outside.
- **Fix**: NOT fixed — pinned by `permission.TestIsWithin_SymlinkInsideCWDPointingOutsideIsAllowed` and `write.TestWrite_SymlinkInsideCWDLetsContentEscape`: seek's threat model is a single-user local tool (bash can already write outside cwd), and symlinked vendor/build/cache dirs are legitimate workflows EvalSymlinks would break.
- **Lesson**: path-based access control sees a different graph than the filesystem layer walks — a CVE for a hardened multi-tenant tool, a documented limitation for seek; pin the current behaviour so any tightening is deliberate.
- **Refs**: `internal/permission/permission.go:isWithin`、docs/book/chapter-05.md
