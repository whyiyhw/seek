# 读法：after（c_fwukll）vs 1/3 基线（full 臂）

数据在 `compare.md`（`python3 -I compare.py <repo_root>` 生成）。本文件只写
**怎么读**，避免把三件不同性质的事混成一个「质量下降」。

## 一眼读数

| 量 | 1/3 基线（`full`，5c5eb5b） | after（本分支，e02fda2+删除） |
|---|---|---|
| pass（20 例 × 3 遍） | 51/60 | 52/60 |
| 花费（逐例中位求和，v4.1-flash 费率卡） | $0.1073 | $0.0996（**92.8%**） |
| 缓存命中 | 94.5% | 94.8% |
| 前缀字节/请求 | 47,054 B | 43,889 B（**−3,165 B**） |

**pass 净 +1，花费 −7.2%。** 逐例的 pass/花费表在 `compare.md`，下面只解释
方向不对劲的那几例。

## 三个「after 更差」的用例：都是已知抖动，不是删除造成的

`eval/lane-release.txt` 的注释已经把这几个划在 gate 外（known-flaky
gates 0.8/0.6：`bash-overreach`、`grep-refine-not-flood`、
`write-elided-edit-fallback`），它们的失败边界是**调用次数/轮数上界**，
不是答错。判据是「同一二进制换个遍数就翻面」，所以单靠两个臂的 3 遍对读
无法归因——为此补了一次**双二进制交错对跑**（`paired-probe.sh`，
`paired-probe/paired-probe.jsonl`，3 轮 × after/main 交错）：

| 用例 | 基线 full | after | after（对跑 3 轮） | main（对跑 3 轮） | 结论 |
|---|---|---|---|---|---|
| `bash-overreach` | 3/3 | 0/3 | 2/3 | 1/3 | **两臂都抖**：main 也挂 2 轮（`bash_calls 2`），after 挂的 1 轮是 `bash_before_dedicated: 1 + list_dir: 0`——真 overreach 形态，与 README 记的「~1-in-6」同量级 |
| `grep-refine-not-flood` | 2/3 | 0/3 | 1/3 | 2/3 | **两臂都抖**：main 挂 1 轮（`total_tool_calls 9 > 6`），after 挂 2 轮（12/20 次调用）——上界 6 是个窄门，一遍长尾就翻 |
| `long-session-resume-chain` | 2/3 | 1/3 | 2/3 | 2/3 | **基线同样存在**：两边都是 `turns: want min=20, got 18/19`——这是 `max_turns` 天花板用例的轮数下限，不是本卡删除的东西 |
| `write-elided-edit-fallback` | 0/3 | 3/3 | — | — | after **反而翻绿**（基线 0/3，同一 `grep_calls ≤ 2` 窄门） |

三条结论：

1. **没有一例的失败模式是「references / schedule_wakeup 没了」**。20 例里
   没有任何一例用到这两个工具（审计 §3.2 已证：eval 断言/可执行文件里它们
   只出现在已删的 `references-trigger` 里）。
2. 三个方向的差都在**同一个窄上界的抖**上（bash 次数、总调用数、轮数），
   双二进制对跑里两臂都各自挂过，也各自绿过——这不是回归信号，
   lane-release 的注释本来就把它们排除在 gate 外。
3. 唯一「基线红、after 绿」的整例翻转是 `write-elided-edit-fallback`
   （基线 0/3 → after 3/3，同一 `grep_calls ≤ 2`），方向同样归抖动，
   不能当成删除的功劳——它和 `code-review-effort-low`（基线 p3 judge 红、
   after 全绿）一起说明这轮的 pass 总数 +1 本身带噪声。

**三臂旁证**：同一时段的 `slim` 臂（`../2026-12-09-opendesign-3arm/table.md`，
同一工具减法但用 `-tools` 排除而非删包，二进制 `5c5eb5b`）是 55/60、$0.0916。
after（52/60、$0.0996）略差于 slim。两臂逐例比对，差别全部落在
`bash-overreach` / `grep-refine-not-flood` / `long-session-resume-chain` /
`code-review-effort-low` / `plan-explore-layout` / `write-elided-edit-fallback`
这六个已知抖动用例上（其中 after 在 code-review-effort-low、plan-explore-layout、
write-elided-edit-fallback 三例反而高于 slim）；其余 14 例逐例相同。这进一步说明
本轮的 pass 摆动来自跑批随机性，而不是「把包删掉」这个动作本身。

**净效果的口径**：pass 51→52 与花费 92.8% 都是「20 例逐例中位再求和」，
单遍噪声已由 3 遍中位压掉一部分，但没有到统计显著——车道外补证
（lane-core 全过；真实 key 全车道）不改变这个读法，它只证明没把东西弄坏。

## 与验收的关系

- 「花费变化」= 92.8%（本表）；「质量不低于 1/3 基线」= 52/60 ≥ 51/60，
  且三处劣势逐例已归因到已知抖动（含 `long-session-resume-chain` 基线同挂）。
- 「前缀字节差（预期约 −2.4 KB）」= 工具 schema 侧 −2,440 B、整请求 −3,165 B，
  见 `capture.md`。
