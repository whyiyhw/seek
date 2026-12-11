### Worktree-isolated subagent edited the MAIN tree (isolation silently bypassed)
- **Saw**: autopilot e2e — a subagent spawned with `isolation:"worktree"` to append to `README.md`; the report named the worktree, but the line landed in the main repo's `README.md`.
- **Why**: `read`/`edit`/`write` resolved relative paths with `filepath.Clean(a.Path)` against the PROCESS cwd, never `policy.CWD()`; `buildSubagentRunner` reused the parent's tool instances (embedding the PARENT policy), so the child's worktree CWD was never consulted (`bash`/`git` looked isolated only because they pin `cmd.Dir`).
- **Fix**: `permission.Policy.Resolve(path)` in read/edit/write; `buildSubagentRunner` rebuilds the policy-bearing tools with `job.Policy`.
- **Lesson**: a child policy's CWD is inert unless the child's TOOLS are constructed with it — file tools must resolve against `policy.CWD()`; registries must not reuse parent tool instances.
- **Refs**: `internal/permission/permission.go:Resolve`, `internal/tools/{read,edit,write}`, `cmd/seek/main.go:buildSubagentRunner`, `internal/tools/write/write_test.go:TestWrite_RelativePath_AnchoredToPolicyCWD`
