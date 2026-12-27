### A read-only git wrapper is only as read-only as the options and config git will obey
- **Saw**: the ungated `git` tool ran programs, expired the reflog, created refs and printed files outside the project, in plan mode too.
- **Why**: git accepts abbreviated long options, so an exact-match blocklist misses them; `branch`/`tag`/`reflog` read or write depending on arguments; `diff` compares any two files once one lies outside the repo; and git runs programs its config names, while `.git/config` counted as an editable project file.
- **Fix**: `args.go`: match abbreviations, allowlist options where a subcommand can write, force list forms, check diff and remote paths; refuse planted bare repos; gate writes in git directories.
- **Lesson**: a wrapper that skips the permission gate must allowlist what it passes on, and the wrapped program's config is part of its input.
- **Refs**: `internal/tools/git/args.go`, `internal/permission/permission.go:inVCSDir`, `cmd/seek/read_gate_e2e_test.go:TestReadGateE2E_GitToolCannotRunPrograms`
