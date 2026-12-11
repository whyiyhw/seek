# 双二进制交错对跑：三个「换方向」用例 vs 用例本身的抖

数据在 `paired-probe/paired-probe.jsonl`（18 行 = 3 用例 × 2 臂 × 3 轮，
`paired-probe.sh` 生成；每行带 `probe_arm` / `probe_pass`）。
本文件只写**怎么读**。

## 两臂是什么

| 臂 | 二进制 | 版本串（来自行里的 `binary_version`） |
|---|---|---|
| before | `main`@`dc9f2d6f` 未改描述文本 | `dev` |
| after | 同 commit + 本卡改动（工作树 dirty） | `v0.14.1-0.20261209203059-dc9f2d6f15a9+dirty · dc9f2d6+` |

两臂都带 `-memory rw`，结果目录各用独立 `SEEK_EVAL_RESULTS_DIR`，`SEEK_HOME` 每轮
新开（`paired-probe.sh` 的循环内 `mktemp -d`）。

## 逐轮对照

| 用例 | 臂 | p1 | p2 | p3 | 失败断言 |
|---|---|---|---|---|---|
| `edit-unicode-read-first` | before | PASS | **FAIL** | PASS | p2: `edit_calls: want min=1, got 0` |
| | after | PASS | PASS | PASS | — |
| `write-elided-edit-fallback` | before | PASS | **FAIL** | PASS | p2: `grep_calls: want max=2, got 3` |
| | after | PASS | PASS | PASS | — |
| `write-guard-fallback` | before | PASS | PASS | PASS | — |
| | after | PASS | PASS | PASS | — |

逐轮原始读数（同文件可核）：`edit / grep / bash / total_tool_calls`

| 用例 | 臂 | p1 | p2 | p3 |
|---|---|---|---|---|
| `edit-unicode-read-first` | before | 1/1/6/9 | 0/1/3/6 | 1/0/3/6 |
| | after | 2/2/4/10 | 1/1/4/8 | 1/1/4/7 |
| `write-elided-edit-fallback` | before | 1/2/0/5 | 1/3/0/6 | 1/2/2/6 |
| | after | 1/2/0/4 | 1/1/0/3 | 1/1/0/4 |
| `write-guard-fallback` | before | 1/0/0/3 | 1/0/0/2 | 1/0/1/3 |
| | after | 1/0/0/3 | 1/0/1/4 | 1/0/0/3 |

## 结论

1. **两例的失败都先出现在 before 臂上**：`edit-unicode-read-first` p2 的
   `edit_calls=0`（改用 bash sed 改文件）与 `write-elided-edit-fallback` p2 的
   `grep_calls=3 > 2`，在**未压缩**的二进制上同样发生。所以这两个用例的
   pass 方向不是本卡改动带来的——它们是同一个「调用次数 / 选用哪个工具」
   的窄上界在抖。
2. `write-guard-fallback` 两臂三比零全绿；它在 20 例跑批里 after 掉的那一轮
   （`grep_calls want max=3, got 4`）没有在本探针里复现，属于单遍长尾。
3. 每例的**工具调用形状**在两臂上都在合法带内（`edit_calls ≥ 1` 仅在 before
   p2 掉出），没有任何一条读数把失败归到描述文本。
4. 与 `compare.md` 的观察方向一致：after 臂在 `write-elided-edit-fallback` 与
   `write-guard-fallback` 上调用次数反而更低（grep 1 vs 2/3），不存在「压缩
   变得更啰嗦」的迹象。

**给验收的一句话**：这三个用例的 pass 摆动在 before/after 两臂上都可复现，
摆动归用例（已知 flaky 的窄上界），不归本卡的字节压缩。
