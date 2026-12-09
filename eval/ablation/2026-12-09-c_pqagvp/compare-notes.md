# 读法：after（本卡压缩）vs before（同 commit 未改）

数据在 `compare.md`（`python3 -I compare.py <repo_root>` 生成）。本文件只写
**怎么读**，避免把两件不同性质的事混成一个「质量下降」。

## 一眼读数

| 量 | before（`dc9f2d6f`） | after（+本卡） |
|---|---|---|
| pass（20 例 × 3 遍） | 53/60 | 53/60 |
| 花费（逐例中位求和，v4.1-flash 费率卡） | $0.1028 | $0.0820（**79.7%**） |
| 缓存命中 | 94.6% | 94.3% |
| 两包前缀字节/请求（审计口径） | 10,162 B | 6,671 B（**65.6%**） |
| 两包前缀字节/请求（线上口径） | 8,536 B | 5,819 B（**68.2%**） |

**pass 持平（53/60 vs 53/60），花费 −20.3%。** 逐例 pass/花费表在 `compare.md`；
下面只解释换了方向的那几例。

## 换了方向的用例：全部是同一个窄上界在抖

| 用例 | before | after | 判据 |
|---|---|---|---|
| `bash-overreach` | 1/3 | 2/3 | `bash_calls ≤ 1`（已知 flaky，gate 0.8 / 5 轮） |
| `edit-unicode-read-first` | 3/3 | 2/3 | `edit_calls ≥ 1`——after 的 p1 用 `bash sed` 改文件而不是 `edit` 工具 |
| `write-elided-edit-fallback` | 3/3 | 2/3 | `grep_calls ≤ 2`（已知 flaky，gate 0.6） |
| `write-guard-fallback` | 3/3 | 2/3 | `grep_calls ≤ 3`——p3 多打了一次 grep |
| `code-review-effort-low` | 2/3 | 3/3 | judge（p3 before=红、after=doubt） |
| `grep-refine-not-flood` | 1/3 | 1/3 | `total_tool_calls ≤ 6`（已知 flaky，gate 0.6） |
| `long-session-resume-chain` | 1/3 | 2/3 | `turns ≥ 20`（`max_turns` 天花板用例，record-only） |

**没有一例的失败模式与本卡改的那两包有关**：`memory_*` 与 `skill_*` 在这一
20 例里根本没有出现（`eval/lane-ablation.txt` 的用例集与这两包零交集，审计
§3.2 已证）。失败全是「调用次数 / 轮数上界」的形状抖动，`bash-overreach`、
`grep-refine-not-flood`、`write-elided-edit-fallback` 三个本来就是 lane-release
注释里点名的已知 flaky；`edit-unicode-read-first` / `write-guard-fallback`
的失败是单遍长尾（多一次调用）。为此补了**双二进制交错对跑**
（`paired-probe.sh`），见下。

## 双二进制对跑（分离「改动导致」与「用例本身抖」）

`paired-probe.sh` 把 `edit-unicode-read-first` / `write-elided-edit-fallback` /
`write-guard-fallback` 三个换了方向的用例在 **before 与 after 两个二进制**上
交错各跑 3 轮，结论见 `paired-probe.md`。

## 质量侧：memory 相关用例

本卡同时补了 `eval/cases/memory-tool-calls/`（fake-key、零 API 花费、确定性）：
脚本化模型在 `-memory rw` 下**各调一次** `memory_remember` / `memory_recall`，
断言两件的返回文本与参数形状。它在 before（未压缩）与 after（压缩后）两个
二进制上**都绿**（`runner_assert_failures 0`），证明压缩没有动参数面——
「涉及 memory 的 case 不退化」这一项因此有机械读数，而不是靠这 20 例的
（本来就不涉及 memory 的）pass 数。

**落盘证据**（两臂同一条命令 `eval/run.sh memory-tool-calls <bin>`，各自独立
`SEEK_EVAL_RESULTS_DIR` / `SEEK_HOME`；before 二进制由 `git archive dc9f2d6f`
+ `go build ./cmd/seek` 现出，after 是本分支 HEAD 的构建）：

| 臂 | 结果行（机器读数） | 运行日志 |
|---|---|---|
| before | [`memory-tool-calls/before-memory-tool-calls.jsonl`](memory-tool-calls/before-memory-tool-calls.jsonl) | [`before-run.log`](memory-tool-calls/before-run.log) |
| after | [`memory-tool-calls/after-memory-tool-calls.jsonl`](memory-tool-calls/after-memory-tool-calls.jsonl) | [`after-run.log`](memory-tool-calls/after-run.log) |

两行都是 `"pass":true` 且 `metrics.runner_assert_failures: 0`、`nonzero_exits: 0`，
`total_tool_calls: 2`（remember + recall 各一次，逐字读数见上行文件）。
两臂用例同为 `record_only`（plumbing pin，不参与 20 例的 pass 门），所以该项
读的是「断言零失败」，不是 pass 计数。

**反向对照（断言不是空转）**：把同一份 case 拷到 `/tmp` 后把 `runner.sh` 里的
`-memory rw` 改成 `-memory ro`（挂载集只剩 `memory_recall`），跑本分支二进制：

```bash
cp -r eval/cases/memory-tool-calls /tmp/negcase/ && sed -i '' 's/-memory rw/-memory ro/' /tmp/negcase/memory-tool-calls/runner.sh
SEEK_EVAL_BINARY=<本分支二进制> SEEK_EVAL_REPO_ROOT="$PWD" \
SEEK_EVAL_PROMPT_FILE="$PWD/eval/cases/memory-tool-calls/prompt.txt" SEEK_EVAL_MAX_TURNS=6 \
  bash /tmp/negcase/memory-tool-calls/runner.sh 2>/dev/null | jq -c 'select(.type=="runner_fact")'
```

读数见 [`memory-tool-calls/negative-control-memory-ro.runner-facts.jsonl`](memory-tool-calls/negative-control-memory-ro.runner-facts.jsonl)：
`remember_result_text` 与 `recall_result_body` 双双 `failed: true`（`unknown tool:
memory_remember` / `memory is not available in this session`），`memory_case` 汇总
failed。即断言确实跟着挂载面走，两臂的绿不是空过。

## 与 1/3 基线（c_fwukll）的关系

本卡的 before 臂不是 c_fwukll 的 `after` 臂：本卡基线是 `main` 同 commit
（`dc9f2d6f`，已含 c_fwukll 的删除）**未改描述文本**的二进制，目的是把
「本卡这一刀」单独量出来。跨卡比较（c_fwukll 的 after 52/60 vs 本卡 before
53/60）不可读——两次跑批的 pass 摆动本来就在 ±2 例。
