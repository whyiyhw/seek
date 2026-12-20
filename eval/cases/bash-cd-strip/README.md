# bash-cd-strip

**Probes**: the bash tool's redundant-`cd` stripping (`internal/tools/bash/stripcd.go`
wired in `Execute`/`formatResult`): a leading `cd <session cwd> && <cmd>` is
dropped before the shell sees it and the result header says
`ran without the redundant `cd` prefix`; a cd to another directory and a
`cd X; cmd` (semicolon) chain are left intact.

**Why**: the strip was added 2026-11-22 from the 40-session baseline (18.6%
of bash calls opened with `cd `, 322 of them into the session's own cwd).
Today only Go unit tests (`stripcd_test.go`, `bash_test.go`) pin the
mapping; this case exercises the REAL binary + real bash tool end to end on
the eval lane, so a regression in wiring (`a.strippedCD` never set, or the
stripper touching a foreign cd) shows up in the trend table.

**Shape**: `runner.sh` — one `seek -yolo -no-save -json` run against
`eval/tools/fake_scripted_endpoint.py` (fake key, $0 API). The scripted
model issues three bash calls, with the workspace as the session cwd:

1. `cd <ws> && echo inside-ok` — the redundant prefix (stripped)
2. `cd <other> && pwd` — a foreign directory (kept)
3. `cd <ws>; echo semi` — `;` control flow (kept)

**Assertions** (`runner_fact` lines, counted by
`runner_assert_failures`):

- `bash_calls` — exactly three `bash` tool_ends.
- `redundant_cd_stripped` — the first result header carries
  `ran without the redundant `cd` prefix`, still echoes the model's original
  `$ cd <ws> && echo inside-ok`, and its output contains `inside-ok`.
- `foreign_cd_kept` — the second result does NOT carry the marker and its
  output contains the `other` path.
- `semicolon_cd_kept` — the third result does NOT carry the marker and
  contains `semi`.

**Status**: `record_only: true` — a fake-key observation case for
`--lane fakekey`; not in `lane-release`.
