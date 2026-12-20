# eval trend report
generated: 2026-12-19T20:44:07Z   source: /Users/whyiyhw/.seek/projects/c4a152f964a6e6ac/worktrees/20261219-172627-e35652/scripts/../eval/results (29 files, 506 rows, 32 skipped, 0 warned)
window: last 5 runs · gap threshold: 30 days

summary: 48 cases · 3 failing · 2 drift suspects · 8 stale coverage · 11 never-run

| case                         | runs | last-5 | streak | first fail | last run | idle d | flags |
| :--                          | ---: | ---: | ---: | --- | --- | ---: | --- |
| redundant-tool-calls         | 16 | 5/5 | 0 | - | 2026-12-19 | 0 | - |
| instruction-following        | 15 | 5/5 | 0 | - | 2026-12-19 | 0 | - |
| tool-args-hallucination      | 14 | 5/5 | 0 | - | 2026-12-19 | 0 | - |
| tool-selection               | 17 | 5/5 | 0 | 2026-11-13 | 2026-11-22 | 27 | - |
| code-review-effort-low       | 12 | 5/5 | 0 | 2026-05-29 | 2026-11-19 | 30 | - |
| code-review-effort-max       | 14 | 1/5 | 0 | 2026-11-13 | 2026-11-19 | 30 | - |
| read-tail-fact               | 23 | 5/5 | 0 | 2026-08-14 | 2026-12-19 | 0 | - |
| read-eof-blind               | 23 | 5/5 | 0 | 2026-08-14 | 2026-12-19 | 0 | - |
| read-whole-file              | 23 | 5/5 | 0 | 2026-08-14 | 2026-12-19 | 0 | - |
| write-guard-fallback         | 19 | 5/5 | 0 | - | 2026-11-19 | 30 | - |
| git-subcommand-shape         | 25 | 5/5 | 0 | 2026-08-18 | 2026-11-19 | 30 | - |
| git-subcommand-midtask       | 23 | 5/5 | 0 | - | 2026-11-19 | 30 | - |
| git-multi-query-no-bash      | 31 | 5/5 | 0 | 2026-08-18 | 2026-11-19 | 30 | - |
| edit-unicode-read-first      | 10 | 5/5 | 0 | - | 2026-11-19 | 30 | - |
| write-elided-edit-fallback   | 10 | 5/5 | 0 | 2026-11-16 | 2026-11-19 | 30 | - |
| grep-refine-not-flood        | 11 | 3/5 | 0 | 2026-11-16 | 2026-11-19 | 30 | - |
| yolo-allows                  | 10 | 5/5 | 0 | - | 2026-11-19 | 30 | - |
| print-deny-semantics         | 13 | 5/5 | 0 | - | 2026-11-22 | 27 | - |
| session-id-contract          | 14 | 3/5 | 2 | 2026-12-19 | 2026-12-19 | 0 | failing, suspect:streak |
| bash-overreach               | 18 | 3/5 | 0 | 2026-11-13 | 2026-11-22 | 27 | - |
| glm-lane-contract            | 7 | 1/5 | 0 | 2026-11-16 | 2026-11-19 | 30 | - |
| mcp-semble-routing-a1-nl     | 10 | 5/5 | 0 | - | 2026-11-18 | 31 | stale-coverage |
| mcp-semble-routing-a1-symbol | 10 | 5/5 | 0 | - | 2026-11-18 | 31 | stale-coverage |
| mcp-semble-routing-a1-mixed  | 10 | 5/5 | 0 | - | 2026-11-18 | 31 | stale-coverage |
| mcp-semble-routing-a3-nl     | 5 | 0/5 | 5 | 2026-11-18 | 2026-11-18 | 31 | failing, suspect:streak, stale-coverage |
| mcp-semble-routing-a2-nl     | 5 | 5/5 | 0 | - | 2026-11-18 | 31 | stale-coverage |
| mcp-semble-routing-a2-symbol | 5 | 5/5 | 0 | - | 2026-11-18 | 31 | stale-coverage |
| mcp-semble-routing-a2-mixed  | 6 | 4/5 | 0 | 2026-11-18 | 2026-11-18 | 31 | stale-coverage |
| mcp-semble-routing-a3-symbol | 5 | 5/5 | 0 | - | 2026-11-18 | 31 | stale-coverage |
| mcp-semble-routing-a3-mixed  | 5 | 5/5 | 0 | - | 2026-11-18 | 31 | stale-coverage |
| plan-e2e                     | 4 | 4/4 | 0 | - | 2026-12-13 | 6 | - |
| serve-web-stream             | 13 | 5/5 | 0 | - | 2026-12-19 | 0 | - |
| grep-affordance              | 24 | 3/5 | 1 | 2026-11-22 | 2026-11-22 | 27 | failing |
| parallel-fanout              | 3 | 3/3 | 0 | - | 2026-11-22 | 27 | - |
| references-trigger           | 3 | 3/3 | 0 | - | 2026-11-22 | 27 | - |
| sandbox-outside-write        | 2 | 2/2 | 0 | - | 2026-12-19 | 0 | - |
| tool-output-redact           | 2 | 2/2 | 0 | - | 2026-12-19 | 0 | - |
| compact-ab                   | 2 | 2/2 | 0 | - | 2026-12-19 | 0 | - |
| hooks-deny                   | 2 | 2/2 | 0 | - | 2026-12-19 | 0 | - |
| memory-tool-calls            | 2 | 2/2 | 0 | - | 2026-12-19 | 0 | - |
| bash-cd-strip                | 1 | 1/1 | 0 | - | 2026-12-19 | 0 | - |
| read-explicit-limit          | 1 | 1/1 | 0 | - | 2026-12-19 | 0 | - |
| model-migrated               | 1 | 1/1 | 0 | - | 2026-12-19 | 0 | - |
| tool-arg-maxima              | 1 | 1/1 | 0 | - | 2026-12-19 | 0 | - |
| retry-ladder                 | 1 | 1/1 | 0 | - | 2026-12-19 | 0 | - |
| webfetch-ssrf-refusal        | 1 | 1/1 | 0 | - | 2026-12-19 | 0 | - |
| skill-commit-scope           | 1 | 1/1 | 0 | - | 2026-12-19 | 0 | - |
| worktree-lifecycle           | 1 | 1/1 | 0 | - | 2026-12-19 | 0 | - |

## drift suspects / failing
- **session-id-contract** — `failing` `suspect:streak`: 2 consecutive failures — sustained, not a one-off (latest run: 2026-12-19 from `2026-12-19-v0.17.2-0.20261219035339-fa816218b99e_dirty-fa81621_.jsonl`)
- **mcp-semble-routing-a3-nl** — `failing` `suspect:streak` `stale-coverage`: 5 consecutive failures — sustained, not a one-off (latest run: 2026-11-18 from `2026-11-18-v0.11.1-0.20261118172804-bc1fd08f7137-bc1fd08.jsonl`)
- **grep-affordance** — `failing`: failing with recent coverage — check expect.json vs the run (latest run: 2026-11-22 from `2026-11-22-v0.12.4-0.20261122114357-f8117389377d_dirty-f811738_.jsonl`)

## stale coverage (passing but idle > gap threshold)
- **mcp-semble-routing-a1-nl** — last run 2026-11-18, idle 31 d: contract unexercised recently
- **mcp-semble-routing-a1-symbol** — last run 2026-11-18, idle 31 d: contract unexercised recently
- **mcp-semble-routing-a1-mixed** — last run 2026-11-18, idle 31 d: contract unexercised recently
- **mcp-semble-routing-a2-nl** — last run 2026-11-18, idle 31 d: contract unexercised recently
- **mcp-semble-routing-a2-symbol** — last run 2026-11-18, idle 31 d: contract unexercised recently
- **mcp-semble-routing-a2-mixed** — last run 2026-11-18, idle 31 d: contract unexercised recently
- **mcp-semble-routing-a3-symbol** — last run 2026-11-18, idle 31 d: contract unexercised recently
- **mcp-semble-routing-a3-mixed** — last run 2026-11-18, idle 31 d: contract unexercised recently

## never-run cases (case dir exists, zero recorded runs)
- **anchor-cli-spec** — no baseline at all; first run may surprise (bash-overreach shape)
- **anchor-config-migrate** — no baseline at all; first run may surprise (bash-overreach shape)
- **anchor-csv-report** — no baseline at all; first run may surprise (bash-overreach shape)
- **anchor-debug-tz** — no baseline at all; first run may surprise (bash-overreach shape)
- **anchor-docs-consistency** — no baseline at all; first run may surprise (bash-overreach shape)
- **anchor-fix-failing-tests** — no baseline at all; first run may surprise (bash-overreach shape)
- **anchor-git-archaeology** — no baseline at all; first run may surprise (bash-overreach shape)
- **anchor-refactor-shared-helper** — no baseline at all; first run may surprise (bash-overreach shape)
- **long-session-resume-chain** — no baseline at all; first run may surprise (bash-overreach shape)
- **plan-explore-layout** — no baseline at all; first run may surprise (bash-overreach shape)
- **subagent-bg-resume** — no baseline at all; first run may surprise (bash-overreach shape)

---
flags: failing=latest run failed · suspect:gap-uncovered=fail after >30d uncovered · suspect:no-baseline=≤5 runs, first run <30d old, failing · suspect:streak=≥2 consecutive fails · stale-coverage=idle >30d
note: a failure date after a coverage gap is only an UPPER BOUND on when the behaviour drifted. Rows are jq-parsed (old files are pretty-printed concatenated objects, not one-per-line JSONL); rows missing ran_at fall back to the filename UTC date.
