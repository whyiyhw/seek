### A permission Kind for a tool that never calls Check is dead code with a green test
- **Saw**: `permission.KindGit` had a constant plus allow arms in `planAnalyzeGate` and `prefGate`, and a git test asserted "plan mode allows KindGit" — yet nothing in production ever built an `Action{Kind: KindGit}`.
- **Why**: the git tool holds no `*permission.Policy`; its safety is the package-level subcommand whitelist. The Kind documented an intent the tool never wired, and the test called `Check` directly, so it proved the switch arm, not the tool.
- **Fix**: removed the Kind and both arms (Go switch arms don't fall through, so no other Kind changes); replaced the test with one that pins the real mechanism (the git package imports no `internal/permission`); slim card S4.
- **Lesson**: a Kind exists only if a tool calls `Check` with it — grep for a producer (`Action{Kind: X}`) before trusting a Kind's arms. A test that calls the gate directly for a tool proves the gate, not that the tool uses it.
- **Refs**: `internal/tools/git/git.go` package doc; `TestNoPolicyGate_PlanModeAvailability`; `docs/notes-tools-slim-2026-12.md` §7 ②.
