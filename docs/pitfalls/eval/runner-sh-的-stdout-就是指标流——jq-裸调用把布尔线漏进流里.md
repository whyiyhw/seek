### runner.sh 的 stdout 就是指标流——jq 裸调用把布尔线漏进流里
- **Saw**: ① E4 首跑全红：`agent_ends: got 0`、几十条 `jq: error: Cannot index boolean with string "type"`，out_file 第 23 行一条裸 `true`。② `--lane anchor` 8 例里唯 anchor-debug-tz 的 metrics 空、冒 `jq: invalid JSON text passed to --argjson`。
- **Why**: run.sh 整体捕获 runner 的 stdout 并 `jq -s` 整流，一条非 JSON 行让整次解析失败。①两处 `if jq -rs 'any(…)' "$f"; then` 把 true/false 漏进流，且无 `-e` 时 false 也 exit 0——此前断言假绿；② anchor-runner.sh 调 `check.sh` 没重定向，`diff -u` 输出并进 stdout。
- **Fix**: 断言型 jq 一律 `jq -ers … >/dev/null 2>&1`（c_vollxv）；anchor-runner 的 check 调用加 `>/dev/null`，失败细节走 failed fact。伴生：runner 发的 `check` 串须与 run.sh 指标名逐字相等（`bg_started` vs `bg_started_events` 读作 0）；run.sh 把 binary 参数规范化为绝对路径（runner cd 进 scratch 后 `./seek` 127）。
- **Lesson**: stdout 即指标流 ⇒ runner 每条子命令的 stdout 要么静默要么显式重定向；jq 条件判断 `-e` 与 `>/dev/null` 成对。指标全零或「7 例好 1 例坏」时，先查 out_file 里有无非 JSON 行。
- **Refs**: `eval/cases/subagent-bg-resume/runner.sh`、`eval/tools/anchor-runner.sh`、`eval/run.sh`、`scripts/eval-e4-case-test.sh`
