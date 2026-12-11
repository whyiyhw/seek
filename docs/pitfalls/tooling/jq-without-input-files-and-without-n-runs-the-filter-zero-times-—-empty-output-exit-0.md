### jq without input files and without -n runs the filter zero times — empty output, exit 0
- **Saw**: ① `table=$(jq -r --slurpfile a f1 --slurpfile b f2 '<program>')` 返回 EMPTY、exit 0，只发出表头（`eval/ablate.sh`）。② `metrics=$(jq -c --argjson m "$metrics" '$m + {…}')` 静默清空 `metrics`，两步后才报 `jq: invalid JSON text passed to --argjson`（`eval/run.sh`，c_lbtdqw）。③ judge-calibrate 逐行报 `Cannot index number with string "origin"`，summary 变空、退出码被命令替换吞掉。④ 自测（c_ckla3l）「每行 `jq -e .`」漏掉一行挤两对象 `{"a":1}{"b":2}`。
- **Why**: jq 逐值跑 filter，换行只是空白；无输入文件无 `-n` 则读空 stdin → 跑 0 次；无 `-s` 即逐值，`.origin` 落在 number 上炸；一行两值合法，只有撕裂才炸。
- **Fix**: 只吃 `--slurpfile`/`--argjson` 的一律 `-n`（`jq -n -r`、`jq -cn`），加 `[[ -z "$table" ]] && exit 2`；全集统计以 `-s` 起笔；JSONL 三查：`wc -l` 对账、无空行、`jq -s 'length'` == 行数（`scripts/eval-rounds-test.sh` 的 `rows_intact`）。
- **Lesson**: `-n`/`-s` 是形态声明，逐行（`-c`）与聚合混用首症是逐值 type 错误。指纹：`$var=$(jq …)` 变空、下游 `--argjson <name> ""` 喊 invalid JSON ⇒ 查上游。jq 漏挤行、行数漏分裂，缺一即假绿（session、eval、transcript 皆然）。
- **并入**（c_ftnfpp）: 「聚合 JSONL 的 jq 一律 -s——少 -s 时逐值报 Cannot index number」、「jq 流式解析把一行里多个 JSON 值照单全收，JSONL 完整性断言只靠 jq 校验必漏检挤行交错」。
- **Refs**: `eval/tools/judge-calibrate.sh`、`eval/README.md` §C3；同族 `eval/runner-sh-的-stdout-就是指标流——jq-裸调用把布尔线漏进流里.md`
