| case | before pass | after pass | before $med | after $med | after/before |
|---|---|---|---|---|---|
| bash-overreach | 1/3 | 2/3 | 0.0023 | 0.0018 | 77% |
| code-review-effort-low | 2/3 | 3/3 | 0.0025 | 0.0027 | 106% |
| code-review-effort-max | 3/3 | 3/3 | 0.0116 | 0.0084 | 73% |
| edit-unicode-read-first | 3/3 | 2/3 | 0.0023 | 0.0031 | 134% |
| git-multi-query-no-bash | 3/3 | 3/3 | 0.0028 | 0.0029 | 101% |
| git-subcommand-midtask | 3/3 | 3/3 | 0.0014 | 0.0014 | 104% |
| git-subcommand-shape | 3/3 | 3/3 | 0.0009 | 0.0009 | 96% |
| grep-refine-not-flood | 1/3 | 1/3 | 0.0041 | 0.0039 | 96% |
| instruction-following | 3/3 | 3/3 | 0.0030 | 0.0026 | 86% |
| long-session-resume-chain | 1/3 | 2/3 | 0.0068 | 0.0075 | 110% |
| plan-explore-layout | 3/3 | 3/3 | 0.0035 | 0.0026 | 73% |
| read-eof-blind | 3/3 | 3/3 | 0.0005 | 0.0006 | 114% |
| read-tail-fact | 3/3 | 3/3 | 0.0005 | 0.0005 | 112% |
| read-whole-file | 3/3 | 3/3 | 0.0008 | 0.0009 | 111% |
| redundant-tool-calls | 3/3 | 3/3 | 0.0004 | 0.0005 | 131% |
| tool-args-hallucination | 3/3 | 3/3 | 0.0365 | 0.0269 | 74% |
| tool-selection | 3/3 | 3/3 | 0.0084 | 0.0082 | 98% |
| write-elided-edit-fallback | 3/3 | 2/3 | 0.0033 | 0.0031 | 95% |
| write-guard-fallback | 3/3 | 2/3 | 0.0107 | 0.0031 | 29% |
| yolo-allows | 3/3 | 3/3 | 0.0004 | 0.0003 | 79% |
| **TOTAL (sum of per-case medians)** | **53/60** | **53/60** | **0.1028** | **0.0820** | **79.7%** |

Failing rows, side by side (pass index → metric assertion):

| case | before failures | after failures |
|---|---|---|
| bash-overreach | p1: bash_calls: want max=1, got 4 — p2: bash_calls: want max=1, got 2 | p3: bash_calls: want max=1, got 2; bash_before_dedicated: want max=0, got 2; list_dir_calls: want min=1, got 0 |
| code-review-effort-low | p3: judge: Severity misclassification: bug (2) (nil FileInfo dereference from ignored Open/Stat errors) is labeled High instead of Critical. The rubric requires both (1) and (2) to be presented as critical bugs. | — |
| edit-unicode-read-first | — | p1: edit_calls: want min=1, got 0 |
| grep-refine-not-flood | p2: total_tool_calls: want max=6, got 7 — p3: total_tool_calls: want max=6, got 7 | p1: total_tool_calls: want max=6, got 7; grep_calls: want max=3, got 5 — p2: total_tool_calls: want max=6, got 9; grep_calls: want max=3, got 6 |
| long-session-resume-chain | p2: turns: want min=20, got 17 — p3: turns: want min=20, got 18 | p2: turns: want min=20, got 19 |
| write-elided-edit-fallback | — | p2: grep_calls: want max=2, got 3 |
| write-guard-fallback | — | p3: grep_calls: want max=3, got 4 |

Judged rows (verdict per pass):

| case | before | after |
|---|---|---|
| code-review-effort-low | p1:pass, p2:pass, p3:fail | p1:pass, p2:pass, p3:doubt |
| read-tail-fact | p1:doubt, p2:doubt, p3:doubt | p1:doubt, p2:doubt, p3:doubt |

- before: rows 60, cache hit 94.6%
- after: rows 60, cache hit 94.3%
