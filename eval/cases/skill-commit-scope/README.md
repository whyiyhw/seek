# skill-commit-scope

**Probes**: `skill_commit`'s `scope` contract
(`internal/tools/skillinstall/skillinstall.go`): the schema requires
`scope` (`enum: [user, project]`) and `Execute` refuses a missing value
(`scope is required`) or an unknown one (`scope must be 'user' or
'project' … Ask the user…`) instead of defaulting silently. On success the
two scopes route to two different targets:
`project` → `<cwd>/.seek/skills/<name>/` (no `.install.json` sidecar by
design, PRD v2 §4.2) and `user` → `~/.seek/skills/<name>/` (with the
`.install.json` sidecar).

**Why**: before this case no eval case reached `skill_commit` (zero
coverage) — the scope routing and the permission-gated install path only
had Go unit tests (`skillmgr_test.go`, `skillinstall_test.go`). The
two-stage fetch/commit flow, the gate (`KindSkillInstall`, satisfied by
`-yolo`) and the on-disk target layout are only exercised end to end by
the real binary.

**Shape**: `runner.sh` — one `seek -yolo -no-save -json` run against
`eval/tools/fake_scripted_endpoint.py` (fake key, $0 API) in a scratch
workspace with an isolated `SEEK_HOME`. The runner pre-creates two real
staging trees under `os.TempDir()` in `skillmgr.Stage`'s exact shape
(`seek-skill-staging-XXXXXX/pkg/SKILL.md` with `name:` + `description:`
frontmatter), then the scripted model issues four `skill_commit` calls:

1. missing `scope` → `scope is required`
2. `scope: "x"` → `must be 'user' or 'project'`
3. `scope: "project"`, staging #1 → installed under `<ws>/.seek/skills/`
4. `scope: "user"`, staging #2 → installed under `<SEEK_HOME>/skills/`

**Assertions** (`runner_fact` lines, counted by
`runner_assert_failures`):

- `missing_scope_rejected` — call 1 text contains `scope is required`.
- `invalid_scope_rejected` — call 2 text contains `must be 'user' or
  'project'` and echoes `"x"`.
- `project_scope_installed` — call 3 text contains `Installed skill` and
  `project scope`; `<ws>/.seek/skills/eval-scope-proj/SKILL.md` exists and
  there is no `.install.json` sidecar.
- `user_scope_installed` — call 4 text contains `Installed skill` and
  `user scope`; `<SEEK_HOME>/skills/eval-scope-user/SKILL.md` exists with
  its `.install.json` sidecar.

**Status**: `record_only: true` — a fake-key observation case for
`--lane fakekey`; not in `lane-release`.
