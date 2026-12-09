# 三臂消融：full / slim / bare（OpenDesign 车道，2026-12-09，c_bf4q4x）

- binary `5c5eb5bc`；`SEEK_EVAL_PROVIDER=opendesign`（deepseek-v4.1-flash）；lane `ablation` 20 例 × 3 遍；judge kimi-k2.7-code（未校准，judged 行暂作参考）。
- full / bare：`eval/ablate.sh`，run `20261209T155119Z-1396`，行在 `../full/`、`../bare/`。slim：本目录 `run-slim.sh`，run `20261209T155844Z-slim`，行在 `../slim/`；与 full/bare 同时段并行跑，非交错。
- slim = 全量减 `ask_user`、`propose`（headless 车道 ModeDisabled）与 `references`、`schedule_wakeup`（真实调用 0），−9,117 B/请求（抓包实测：全量 24 工具 34,651 B，内核五件 7,524 B）。
- 成本按 deepseek-v4.1-flash 费率卡（同 ablate.sh），只读比值。`dataset.jsonl` 每行一次 case 运行（arm/pass_no/tokens/cost/metrics/failures），由 `summarize.py` 从三臂原始行派生：`python3 -I summarize.py <repo> 20261209T155119Z-1396 20261209T155844Z-slim <out>`。
- 读法：全部分歧都是调用次数上界抖动（grep/bash 多 1–3 次），无答错行；缓存命中率 ~94%，前缀字节按命中价计，所以裸核只省 ~11%（逐遍 68–102%）。

| case | full pass | slim pass | bare pass | full $med | slim $med | bare $med | slim/full | bare/full |
|---|---|---|---|---|---|---|---|---|
| bash-overreach | 3/3 | 3/3 | 0/3 | 0.0014 | 0.0019 | 0.0007 | 138% | 53% |
| code-review-effort-low | 2/3 | 2/3 | 3/3 | 0.0031 | 0.0022 | 0.0029 | 71% | 92% |
| code-review-effort-max | 3/3 | 3/3 | 3/3 | 0.0070 | 0.0074 | 0.0102 | 105% | 146% |
| edit-unicode-read-first | 3/3 | 3/3 | 3/3 | 0.0028 | 0.0033 | 0.0025 | 118% | 91% |
| git-multi-query-no-bash | 3/3 | 3/3 | 0/3 | 0.0023 | 0.0027 | 0.0052 | 120% | 229% |
| git-subcommand-midtask | 3/3 | 3/3 | 0/3 | 0.0014 | 0.0014 | 0.0021 | 99% | 153% |
| git-subcommand-shape | 3/3 | 3/3 | 0/3 | 0.0010 | 0.0009 | 0.0012 | 88% | 119% |
| grep-refine-not-flood | 2/3 | 2/3 | 0/3 | 0.0026 | 0.0021 | 0.0075 | 79% | 287% |
| instruction-following | 3/3 | 3/3 | 3/3 | 0.0030 | 0.0028 | 0.0026 | 94% | 88% |
| long-session-resume-chain | 2/3 | 2/3 | 2/3 | 0.0080 | 0.0064 | 0.0056 | 79% | 70% |
| plan-explore-layout | 2/3 | 2/3 | 3/3 | 0.0030 | 0.0017 | 0.0026 | 58% | 87% |
| read-eof-blind | 3/3 | 3/3 | 3/3 | 0.0007 | 0.0005 | 0.0003 | 71% | 50% |
| read-tail-fact | 3/3 | 3/3 | 3/3 | 0.0004 | 0.0013 | 0.0003 | 290% | 78% |
| read-whole-file | 3/3 | 3/3 | 3/3 | 0.0010 | 0.0008 | 0.0006 | 86% | 66% |
| redundant-tool-calls | 3/3 | 3/3 | 3/3 | 0.0005 | 0.0004 | 0.0003 | 79% | 73% |
| tool-args-hallucination | 3/3 | 3/3 | 3/3 | 0.0460 | 0.0396 | 0.0300 | 86% | 65% |
| tool-selection | 2/3 | 3/3 | 3/3 | 0.0078 | 0.0084 | 0.0083 | 106% | 106% |
| write-elided-edit-fallback | 0/3 | 2/3 | 3/3 | 0.0046 | 0.0037 | 0.0038 | 81% | 82% |
| write-guard-fallback | 2/3 | 3/3 | 2/3 | 0.0103 | 0.0039 | 0.0080 | 37% | 77% |
| yolo-allows | 3/3 | 3/3 | 3/3 | 0.0004 | 0.0003 | 0.0003 | 81% | 65% |
| TOTAL | 51/60 | 55/60 | 43/60 | 0.1073 | 0.0916 | 0.0952 | 85% | 89% |

no-run rows excluded (agent_ends=0, prompt=0): none
