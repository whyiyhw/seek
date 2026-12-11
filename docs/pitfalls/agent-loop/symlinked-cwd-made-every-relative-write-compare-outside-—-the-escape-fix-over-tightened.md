### Symlinked CWD made every RELATIVE `write` compare "outside" — the escape fix over-tightened
- **Saw**: symlinked CWD (macOS `/tmp`→`/private/tmp`): RELATIVE `write`/`edit` denied "outside the working directory" (print/Ask), absolute OK (c_7hudp6).
- **Why**: `isWithin`: root via `EvalSymlinks` (physical), target via `resolveClosest` + `filepath.Abs` on logical `PWD` (`Abs` never resolves symlinks; `os.Getwd` prefers `PWD`) → `Rel(physicalRoot, logicalTarget)` starts `..`.
- **Fix**: both sides: `Abs` → resolve symlinks (`EvalSymlinks` root, `resolveClosest` target; non-existent OK); `..`/symlink-escape denials hold; `permission.TestIsWithin_RelativePathUnderSymlinkedCWD` (explicit symlink, Linux too); `a191f45`.
- **Lesson**: containment needs BOTH operands through one pipeline, same order (macOS `/tmp`/`/var`/`$TMPDIR` are symlinks).
- **Refs**: `internal/permission/permission.go:isWithin`; cf. "Symlinks inside CWD let `write`/`edit` escape the CWD gate"
