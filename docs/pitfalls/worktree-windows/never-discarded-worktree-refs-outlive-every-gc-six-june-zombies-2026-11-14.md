### never-discarded worktree refs outlive every GC (six June zombies, 2026-11-14)
- **Saw**: `seek worktree gc` (and startup GC) never touched six `seek/wt/*` worktrees from 2026-06-01; `--older-than` covered only them — `refs/seek/worktrees/<id>` + branch + directory lingered five months until manual cleanup.
- **Why**: GC listed only `refs/seek/discarded/*` (the marker from `exit_worktree(if_dirty=discard)`); a session dying before exit leaves no marker — unmarked orphans stay invisible.
- **Fix**: `Manager.PruneOrphans` — age-based fallback over `refs/seek/worktrees/` (the ID embeds the creation timestamp), collecting past `--orphan-after` (default 7d) when not active in this process, `merge-base --is-ancestor <ref> HEAD` proves no unmerged commits, and `git worktree remove` WITHOUT `--force` succeeds.
- **Lesson**: a marker-keyed GC collects only sessions that lived long enough to write one; every create→teardown crash path needs an orthogonal age axis with fail-safe guards.
- **Refs**: `internal/worktree/worktree.go:PruneOrphans`, `internal/worktreecli/worktreecli.go:cmdGC`, `cmd/seek/main.go` startup
