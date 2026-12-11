### runner.sh 的 stdout 就是指标流——jq 裸调用把布尔线漏进流里
- **Saw**: ① E4 首跑全红：`agent_ends: got 0`、几十条 `jq: error: Cannot index boolean with string "type"`，out_file 第 23 行一条裸 `true`；② `--lane anchor` 8 例唯 anchor-debug-tz metrics 空、冒 `jq: invalid JSON text passed to --argjson`。
- **Why**: run.sh 把 runner stdout 整体 `jq -s`，一条非 JSON 行即整次失败。① 两处 `if jq -rs 'any(…)' "$f"; then` 漏出 true/false（无 `-e` 时 false 也 exit 0）；② anchor-runner.sh 调 `check.sh` 未重定向，`diff -u` 混进 stdout。
- **Fix**: 断言型 jq 一律 `jq -ers … >/dev/null 2>&1`（c_vollxv）；anchor-runner 调 check 加 `>/dev/null`。伴生：runner 发的 `check` 串须与 run.sh 指标名逐字相等；run.sh 把 binary 参数转绝对路径（runner cd 进 scratch 后 `./seek` 127）。
- **Lesson**: 子命令 stdout 须静默或重定向；指标全零或「7 例好 1 例坏」先查非 JSON 行。
- **Refs**: `eval/cases/subagent-bg-resume/runner.sh`、`eval/tools/anchor-runner.sh`、`eval/run.sh`、`scripts/eval-e4-case-test.sh`
