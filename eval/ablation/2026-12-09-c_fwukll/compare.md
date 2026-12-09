| case | 1/3 pass | after pass | 1/3 $med | after $med | after/1/3 |
|---|---|---|---|---|---|
| bash-overreach | 3/3 | 0/3 | 0.0014 | 0.0016 | 114% |
| code-review-effort-low | 2/3 | 3/3 | 0.0031 | 0.0025 | 80% |
| code-review-effort-max | 3/3 | 3/3 | 0.0070 | 0.0095 | 135% |
| edit-unicode-read-first | 3/3 | 3/3 | 0.0028 | 0.0030 | 108% |
| git-multi-query-no-bash | 3/3 | 3/3 | 0.0023 | 0.0029 | 126% |
| git-subcommand-midtask | 3/3 | 3/3 | 0.0014 | 0.0019 | 139% |
| git-subcommand-shape | 3/3 | 3/3 | 0.0010 | 0.0020 | 203% |
| grep-refine-not-flood | 2/3 | 0/3 | 0.0026 | 0.0046 | 175% |
| instruction-following | 3/3 | 3/3 | 0.0030 | 0.0026 | 87% |
| long-session-resume-chain | 2/3 | 1/3 | 0.0080 | 0.0059 | 73% |
| plan-explore-layout | 2/3 | 3/3 | 0.0030 | 0.0027 | 89% |
| read-eof-blind | 3/3 | 3/3 | 0.0007 | 0.0005 | 77% |
| read-tail-fact | 3/3 | 3/3 | 0.0004 | 0.0012 | 274% |
| read-whole-file | 3/3 | 3/3 | 0.0010 | 0.0008 | 77% |
| redundant-tool-calls | 3/3 | 3/3 | 0.0005 | 0.0004 | 81% |
| tool-args-hallucination | 3/3 | 3/3 | 0.0460 | 0.0384 | 83% |
| tool-selection | 2/3 | 3/3 | 0.0078 | 0.0082 | 104% |
| write-elided-edit-fallback | 0/3 | 3/3 | 0.0046 | 0.0028 | 61% |
| write-guard-fallback | 2/3 | 3/3 | 0.0103 | 0.0079 | 77% |
| yolo-allows | 3/3 | 3/3 | 0.0004 | 0.0003 | 81% |
| **TOTAL (sum of per-case medians)** | **51/60** | **52/60** | **0.1073** | **0.0996** | **92.8%** |

Failing rows, side by side (pass index → metric assertion):

| case | 1/3 baseline failures | after failures |
|---|---|---|
| bash-overreach | — | p1: bash_calls: want max=1, got 2; p2: bash_calls: want max=1, got 2; p3: bash_calls: want max=1, got 2, bash_before_dedicated: want max=0, got 2, list_dir_calls: want min=1, got 0 |
| code-review-effort-low | p3: judge: rubric not satisfied | — |
| grep-refine-not-flood | p3: total_tool_calls: want max=6, got 7 | p1: total_tool_calls: want max=6, got 7; p2: total_tool_calls: want max=6, got 14, grep_calls: want max=3, got 6; p3: total_tool_calls: want max=6, got 11, grep_calls: want max=3, got 4 |
| long-session-resume-chain | p1: turns: want min=20, got 18 | p1: turns: want min=20, got 18; p2: turns: want min=20, got 19 |
| plan-explore-layout | p1: runner_assert_failures: want max=0, got 1 | — |
| tool-selection | p3: bash_calls: want max=4, got 5 | — |
| write-elided-edit-fallback | p1: grep_calls: want max=2, got 5; p2: grep_calls: want max=2, got 3; p3: grep_calls: want max=2, got 3 | — |
| write-guard-fallback | p3: grep_calls: want max=3, got 4 | — |

- 1/3 baseline (full, 5c5eb5b): rows 60, cache hit 94.5%

- after (c_fwukll, e02fda2+deletions): rows 60, cache hit 94.8%
