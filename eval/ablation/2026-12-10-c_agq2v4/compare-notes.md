# c_agq2v4：before（main `0b78ef06`）vs after（本分支）—— 怎么读

数据：`compare.md`（`python3 -I compare.py <repo_root>` 生成，读本目录
`{before,after}/` 两车道 JSONL）；双二进制对跑在 `paired-probe/paired-probe.jsonl`
（`paired-probe.sh`）。

- 车道：`SEEK_EVAL_PROVIDER=opendesign`（deepseek-v4.1-flash），`eval/lane-ablation.txt`
  20 例 × 3 遍，两臂**交错**跑（p1-before → p1-after → p2-before → …），同一份
  `eval/run.sh`；**全量注册表**（不带 `-tools`），所以差量就是本卡的挂载面。
- before 二进制 = main `0b78ef06`（`/tmp/arm-before`），after = 本分支
  `b3c5a1e4`（`/tmp/arm-after`）。judge 随车道（kimi-k2.7-code，未校准，只作参考）。

## 一眼读数

| 量 | before（main） | after（本卡） |
|---|---|---|
| pass（20 例 × 3 遍，直接计数） | **57/60** | **56/60** |
| 通过行数（4 个受对跑校正的用例按 7 轮计，其余 3 轮） | **68/76** | **69/76** |
| 花费（逐例中位求和，v4.1-flash 费率卡） | $0.0930 | $0.0926（**99.6%**） |
| 缓存命中率（全部行） | 95.7% | 93.9% |
| `plan-explore-layout` | 3/3 | 3/3（花费 101%） |
| 请求体 / 工具数组 / 提示块字节（`capture.json`，本地假端点抓包） | 39,851 / 28,587 / 6,445 B | 31,039 / 21,525 / 4,700 B |

**直接计数的 −1 行不是本卡的效果**：见下一节的对跑。`plan-explore-layout`
两臂都 3/3（验收 ③ 明确要求的那一项不退化）。

## −1 行的来源：四个换方向的用例全是「调用次数上界」抖

| 用例 | before | after | 判据 | 该用例碰 ask_user/propose 吗 |
|---|---|---|---|---|
| `grep-refine-not-flood` | 3/3 | 1/3 | `total_tool_calls ≤ 6`、`grep_calls ≤ 3`（lane-release 点名已知 flaky） | 否 |
| `long-session-resume-chain` | 3/3 | 2/3 | `turns ≥ 20`（`max_turns` 天花板，record-only） | 否 |
| `bash-overreach` | 2/3 | 3/3 | `bash_calls ≤ 1`（已知 flaky，gate 0.8） | 否 |
| `tool-selection` | 2/3 | 3/3 | `read_calls ≥ 3` / `bash_calls ≤ 4` | 否 |

四个用例在两臂**都**有翻红记录，方向还互有胜负（两个 after 好、两个 before 好）。
20 例里 ask_user/propose 一次都没被调用过（两臂 `total_tool_calls` 里没有这两
个名字；这条车道的模型按 2026-12-09 三臂消融的实测就是这样）——所以这几个上界
的抖动跟被摘掉的两个工具无因果关系。

## 双二进制交错对跑（把「抖动」从「改动」里分出来）

`paired-probe.sh` 把这四个用例在 before / after 两个二进制上**交错各跑 4 轮**
（共 32 次）：

| 用例 | before | after |
|---|---|---|
| `bash-overreach` | 3/4（p1 红：`bash_calls=2`） | 3/4（p4 红：`bash_calls=2`） |
| `grep-refine-not-flood` | 2/4（p1/p2 红：`total_tool_calls` 9、10） | 2/4（p1/p3 红：8、8） |
| `long-session-resume-chain` | 3/4（p4 红：`turns=18`） | 4/4 |
| `tool-selection` | 3/4（p3 红：`bash_calls=5`） | 4/4 |
| **合计** | **11/16** | **13/16** |

即：同样的判据、同样的车道，before 在 4 轮里也丢 5 行，after 丢 3 行——3 遍的
臂里那 −1 行落在用例自身的抖动带里。把受对跑校正的四个用例按 7 轮（3 遍臂 +
4 轮对跑）合并计：before `bash 5/7 · grep 5/7 · long 6/7 · tool 5/7`，after
`bash 6/7 · grep 3/7 · long 6/7 · tool 7/7`；连同其余 16 例（各 3 轮）合计
**before 68/76、after 69/76**——通过行数不降。

## 成本侧：为什么不是更大的省幅

本卡动的是**前缀字节**（每请求都付），而这条车道的缓存命中率已经在 90% 上下：
抓包里省下的 8,812 B/请求里，工具数组占 7,062 B、系统提示的工具块占 1,745 B，
按命中价计几乎不体现在美元上。所以「花费 99.6%」是**预期**，不是没生效——
生效的是字节（`capture.md`）与那一次必然白付的 `unknown tool` 回合。

## 旁的读数（不参与判定）

- judge 未校准（kimi-k2.7-code，跨族）：`code-review-effort-low` after 的 p3 判
  `doubt`（before 三轮皆 `pass`），`read-tail-fact` 两臂各有一到两轮 `doubt`。
  lane-ablation 的 judged 用例本就 `record_only`。
- `write-guard-fallback` 花费 44%、`git-multi-query-no-bash` 51%：都是单遍长尾
  （多/少一次 grep 或 bash 的价差），与本卡无关。
