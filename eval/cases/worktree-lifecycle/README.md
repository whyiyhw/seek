# worktree-lifecycle

**Probes**: `enter_worktree` / `exit_worktree` (`internal/tools/enterworktree`,
`internal/tools/exitworktree`, `internal/worktree.Manager`) end to end
through the real binary: create a worktree in a scratch git repo, verify
the on-disk directory + auto branch, clean it up, and verify the removal
(list + `refs/seek/worktrees/<id>` pin).

**Why**: before this case no eval case reached the two worktree tools (zero
coverage). Go unit tests cover `Manager` with a fake git runner and the tool
wrappers in isolation; the registration gate (`wtMgr != nil` +
`InRepo`), the wire-format `[worktree: created …]` / `[worktree: cleaned]`
strings, and the ref cleanup only fire through the real binary in a real
repo.

**Shape**: `runner.sh` — one `seek -yolo -no-save -json` run in a scratch
git repo (one seed commit) against a tiny inline OpenAI-compatible
endpoint. The endpoint sends the same SSE/tool_call shape as
`eval/tools/fake_scripted_endpoint.py`, but step 2's `path` is read from
step 1's actual tool result (the worktree path is generated per run, so
static `SCRIPT` args cannot name it):

1. `enter_worktree {}` → `[worktree: created path=<p> branch=<b> base=<sha>]`
2. `bash {command: "test -d '<p>' && echo WT-EXISTS"}` → proves the dir
   exists on disk while alive
3. `exit_worktree {path: <p>}` → `[worktree: cleaned]`
4. `bash {command: "git worktree list"}` → the path is gone

**Assertions** (`runner_fact` lines, counted by
`runner_assert_failures`):

- `worktree_created_line` — result carries `[worktree: created path=`.
- `worktree_dir_parsed` — a `path=` token could be parsed from it.
- `worktree_path_exists` — the `test -d` bash call echoed `WT-EXISTS`.
- `worktree_branch_seek_wt` — auto branch is `seek/wt/<id>` with `<id>`
  equal to the path's basename.
- `worktree_cleaned` — exit result is `[worktree: cleaned]`.
- `worktree_removed_from_list` — `git worktree list` no longer names the
  path.
- `worktree_ref_cleaned` — `refs/seek/worktrees/<id>` is gone.

**Status**: `record_only: true` — a fake-key observation case for
`--lane fakekey`; not in `lane-release`.
