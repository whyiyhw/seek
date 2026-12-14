### `(nil, nil)` "nothing yet" taxes every caller — one miss is a SIGSEGV
- **Saw**: `seek memory list/show/search/archive` SIGSEGV'd wherever no memory existed — a fresh install's first `cd` IS that dir.
- **Why**: `LoadReadOnly` returns `(nil, nil)` "no project on disk, not an error"; verbs checked only `err`, then hit `p.Entries()`.
- **Fix**: each verb maps `p == nil` to a "nothing" line; `freshhome_e2e_test.go` pins the whole shape.
- **Lesson**: absent-vs-broken in one constructor taxes every caller; the forgettable branch fires on the first-run path.
- **Refs**: `internal/memorycli/memorycli.go:loadReadOnlyProject`、`internal/memory/project.go:LoadReadOnly`、`internal/worktreecli/worktreecli.go:cmdList`、`cmd/seek/freshhome_e2e_test.go`
