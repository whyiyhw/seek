### "Read-only" is not "in scope" — grep and list_dir read any path while read was confined
- **Saw**: for a path outside the project, `read` was refused (`seek -p`) or asked about (ACP); `grep` and `list_dir` just returned it.
- **Why**: the gate is opt-in per tool: one without a `*permission.Policy` sits outside it, and the rule for taking one said "can mutate the filesystem or shell". `ReadOnly()` only means "safe to run in parallel".
- **Fix**: both constructors take the policy (nil denies). One `Check` on the search root, before any stat; files a symlink takes elsewhere are skipped and counted, never prompted for. Sub-agents get instances built on their own policy.
- **Lesson**: a tool that takes a path needs the policy, mutating or not. Test access through the real registry: a tool's own tests cannot see missing wiring. Gate a glob at its literal base AND at each match, since links lead anywhere.
- **Refs**: `internal/permission/permission.go` (`CheckReadTree`), `internal/tools/grep/gate_test.go`, `internal/tools/listdir/gate_test.go`, `cmd/seek/read_gate_e2e_test.go`, `cmd/seek/subagent_read_gate_test.go`
