### grep's hidden-entry filter ate the walk ROOT when path was "." — every cwd-wide search returned "no matches"
- **Saw**: `grep pattern=X path=.` returned `no matches` for patterns provably in cwd; `path=internal` matched. Hit twice.
- **Why**: `filepath.WalkDir` passes the root with its LITERAL name: `dir == "."` → `d.Name() == "."` → `strings.HasPrefix(d.Name(), ".")` says hidden → `filepath.SkipDir` → empty, no error; the same walker fed `**` globs, so `**/*.go` (empty prefix → `.`) was empty too.
- **Fix**: `walkSkip(path, root, d)` exempts the root (`path == root`) in `walkDir` and `expandDoubleStarGlob`; hidden children still filtered (`.` root skips `.git`); `TestGrep_Glob_DoubleStarFromDot`, `TestGrep_Directory_SkipsHidden`.
- **Lesson**: a walker's entry filter must tell the ROOT from CHILDREN explicitly; silent zero results are worse than an error.
- **Refs**: `internal/tools/grep/grep.go:walkSkip`, `internal/tools/grep/grep_test.go:TestGrep_DotPath_WalksCwd`
