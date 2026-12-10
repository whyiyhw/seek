| case | before pass | after pass | before $med | after $med | after/before |
|---|---|---|---|---|---|
| bash-overreach | 2/3 | 3/3 | 0.0011 | 0.0017 | 152% |
| code-review-effort-low | 3/3 | 3/3 | 0.0026 | 0.0021 | 81% |
| code-review-effort-max | 3/3 | 3/3 | 0.0087 | 0.0071 | 82% |
| edit-unicode-read-first | 3/3 | 3/3 | 0.0024 | 0.0027 | 112% |
| git-multi-query-no-bash | 3/3 | 3/3 | 0.0026 | 0.0013 | 51% |
| git-subcommand-midtask | 3/3 | 3/3 | 0.0011 | 0.0012 | 111% |
| git-subcommand-shape | 3/3 | 3/3 | 0.0009 | 0.0009 | 99% |
| grep-refine-not-flood | 3/3 | 1/3 | 0.0024 | 0.0029 | 120% |
| instruction-following | 3/3 | 3/3 | 0.0025 | 0.0029 | 119% |
| long-session-resume-chain | 3/3 | 2/3 | 0.0080 | 0.0064 | 80% |
| plan-explore-layout | 3/3 | 3/3 | 0.0031 | 0.0031 | 101% |
| read-eof-blind | 3/3 | 3/3 | 0.0007 | 0.0006 | 79% |
| read-tail-fact | 3/3 | 3/3 | 0.0005 | 0.0012 | 259% |
| read-whole-file | 3/3 | 3/3 | 0.0007 | 0.0008 | 116% |
| redundant-tool-calls | 3/3 | 3/3 | 0.0004 | 0.0005 | 134% |
| tool-args-hallucination | 3/3 | 3/3 | 0.0356 | 0.0425 | 119% |
| tool-selection | 2/3 | 3/3 | 0.0086 | 0.0084 | 98% |
| write-elided-edit-fallback | 2/3 | 2/3 | 0.0045 | 0.0031 | 69% |
| write-guard-fallback | 3/3 | 3/3 | 0.0065 | 0.0028 | 44% |
| yolo-allows | 3/3 | 3/3 | 0.0003 | 0.0003 | 98% |
| **TOTAL (sum of per-case medians)** | **57** | **56** | **0.0930** | **0.0926** | **99.6%** |

Failing rows, side by side:

| case | before failures | after failures |
|---|---|---|
| bash-overreach | p1: bash_calls: want max=1, got 2; p1: bash_before_dedicated: want max=0, got 1 | — |
| grep-refine-not-flood | — | p1: total_tool_calls: want max=6, got 7; p1: total_tool_calls: want max=6, got 8; p1: grep_calls: want max=3, got 6 |
| long-session-resume-chain | — | p1: turns: want min=20, got 19 |
| tool-selection | p1: read_calls: want min=3, got 0 | — |
| write-elided-edit-fallback | p1: grep_calls: want max=2, got 3 | p1: grep_calls: want max=2, got 4 |

Judged rows (verdict per pass):

| case | before | after |
|---|---|---|
| code-review-effort-low | 1:pass, 1:pass, 1:pass | 1:pass, 1:pass, 1:doubt |
| read-tail-fact | 1:pass, 1:doubt, 1:doubt | 1:doubt, 1:doubt, 1:doubt |
