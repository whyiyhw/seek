#!/bin/bash
# eval-ablate-test.sh — eval/ablate.sh 与 run.sh env 钩子的确定性自测
# （c_w3vhcm 返工增补①，2026-11-18；provider 缺省翻转同步 c_ffzic2
#  人拍 2026-11-20；脚本自动进 selftest 发现名单，裸跑即自测，无需
#  dispatch 参数）。
#
# 为什么存在：原卡验收①②靠沙盒里临时手跑假二进制，被验证车道权限层
# 拒跑、事后无法机械复跑（主会话判「验证存疑」退返工）。本脚本把同一套
# 验证收进受审代码：用打印固定 JSONL 的假二进制在车道内复验——
#
#   ① 双跑与对照表：假二进制按命令行是否出现 -tools 切换两套固定事件
#      流（full=1 tool_call / bare=2），驱动 eval/ablate.sh 单用例双跑，
#      断言 exit 0、eval/ablation/{full,bare}/ 各落 JSONL、对照表 .md
#      生成且本用例行的 tool_calls 单元格为 1/2 —— F/B 差异证明
#      SEEK_EVAL_EXTRA_ARGS 真的送达了 seek 调用（车道转向没有断链）；
#   ①b 多遍与 TOTAL 口径（c_bf4q4x）：临时 lane 跑六个合成用例（原用例 +
#      五个新用例）两遍——
#      普通用例与转发 SEEK_EVAL_EXTRA_ARGS 的 runner 进 TOTAL；「命中 >
#      prompt」用例与车道无关的 runner 用例出 TOTAL 且在
#      表里点名；行带 ablate_run/ablate_pass 标签；同一 lane 文件里的
#      上一次运行不串进本次表；坏旋钮（遍数 0、lane+用例名）exit 2。行里
#      三个 token 字段走 run.sh billed_tokens：同一 session 的 fresh →
#      -resume 链取末段累计，不同 session / 无 session_id 的调用相加。
#   ①c N 遍统计的数值面（c_bf4q4x 重派轮补）：每遍数字不同的假流跑 3
#      遍，钉死逐 case 中位数（不是首遍/末遍/均值/最大值）、TOTAL = 各
#      case 中位之和、每遍 bare/full 比值与离散度区间、中位比值、两
#      车道各自的命中率。①/①b 的假流每遍同数，这几种错写法在原断言
#      下全部存活（变异实测）。
#   ④ 计费口径对真二进制成立（c_bf4q4x 重派轮补）：真 seek × 本地假
#      端点（usage 恒定）跑 fresh → -resume → -resume。seek 侧断言三个
#      agent_end 的 prompt 是 100/200/300——agent_end 是**会话至今累计**
#      （-resume 时 Tracker.SetBase 回放先前会话的 usage），不是本次
#      调用；eval 侧断言行记末段 300（= 全链真实计费）。①b 的手写流
#      默认了这个语义：重派前「三项对全部 agent_end 求和」的修法在手写
#      流上自洽全绿，真二进制上一条 10 步链却读出 5.5 倍——合成数据
#      编的是自己以为的契约，钉不住契约本身。
#   ② eval/results/ 零污染：find 全量清单（含子目录）跑前跑后逐字节相等；
#   ③ 无环境变量时 run.sh 输出与「改动前」字节一致：改动前版本从 git
#      历史机械提取（eval/run.sh 历史里最新一个不含 SEEK_EVAL_RESULTS_DIR
#      的版本），与当前版本在两个临时沙盒各跑一遍假二进制，stdout+stderr+
#      结果 JSONL 行归一化后 cmp。归一化只动「同一脚本连跑两次也会变」的
#      字段：ran_at、elapsed_s、结果文件名里的日期戳、沙盒 tmp 路径——
#      不动任何行为语义。本测试只守 ablation 钩子（RESULTS_DIR /
#      EXTRA_ARGS）的 no-env 不变量；provider 车道缺省行为（人拍
#      2026-11-20 起四旋钮全不设 = opencode 车道，argv 多 -provider
#      opencode）由 scripts/eval-provider-test.sh 钉死——假二进制只看
#      -tools 不看 -provider，故该 argv 差异不进本对比的输出面。
#
# 假二进制与合成用例只写进 mktemp 沙盒与 eval/cases/<临时名>/，退场时
# 全部清掉（④ 的真二进制、会话与结果行同样只落 mktemp 沙盒——SEEK_HOME
# 指过去，真实 ~/.seek 分毫不动）；本测试落在 eval/ablation/ 的文件按
# mtime 晚于测试起点识别并
# 删除——预先存在的真实消融数据（若有）分毫不动。
#
# golden 的时效性：③ 把「当前 run.sh 无 env 输出 == 最后一个改动前版本
# 的输出」钉成不变量。未来卡片若有意改 run.sh 的无 env 输出，本测试转
# 红——届时随那张卡更新基准（这正是验收②要守的东西）。边界：改的是
# 无 env 的 argv/env 面（如 c_ffzic2 人拍缺省车道翻转：argv 多
# -provider opencode、擦 DEEPSEEK_API_KEY）而假二进制对其不敏感时，
# 本对比仍绿——那类行为变化由 scripts/eval-provider-test.sh 的缺省/
# 回退腿守，本测试只对输出面负责。
#
# macOS bash 3.2 兼容（selftest 通道全仓口径）：无 mapfile / 关联数组；
# ${VAR} 后紧跟非 ASCII 字符一律加花括号；默认值展开一律 :- 形态。
set -u
cd "$(dirname "$0")/.." || exit 2

fails=0
fail() { echo "eval-ablate selftest: FAIL: $1" >&2; fails=$((fails+1)); }

command -v jq >/dev/null 2>&1 || { echo "eval-ablate selftest: jq required" >&2; exit 2; }
command -v git >/dev/null 2>&1 || { echo "eval-ablate selftest: git required" >&2; exit 2; }
# ④ 用真二进制打本地假端点（回环、假 key），三个工具都只为它。
command -v go >/dev/null 2>&1 || { echo "eval-ablate selftest: go required (④ builds the real binary)" >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "eval-ablate selftest: python3 required (④ fake endpoint)" >&2; exit 2; }
command -v curl >/dev/null 2>&1 || { echo "eval-ablate selftest: curl required (④ endpoint readiness)" >&2; exit 2; }
git rev-parse --git-dir >/dev/null 2>&1 || { echo "eval-ablate selftest: not a git repo" >&2; exit 2; }

# z 前缀远离真实用例域；trap 保证异常退出也清场。
CASE=zablate-selftest
CASE_ANOM=zablate-anomaly-selftest
CASE_RUN=zablate-runner-selftest
CASE_AWARE=zablate-aware-selftest
CASE_BILLS=zablate-bills-selftest
CASE_NOSID=zablate-nosid-selftest
CASE_SPREAD=zablate-spread-selftest
CASE_TOK=zablate-token-selftest
LANE=zablate-selftest
tmp=$(mktemp -d "${TMPDIR:-/tmp}/eval-ablate-selftest.XXXXXX")
# 规范化（cd+pwd）：macOS 的 TMPDIR 带尾斜杠 → mktemp 返回串含 //，且
# /var 是 /private/var 的符号链接；而 run.sh 打印的路径都过了一遍
# cd+pwd（物理路径、折叠重复分隔符）。两侧字符串不一致时 sed 归一化
# 静默不命中（首版实测踩中：只归一化了日期、路径裸奔进 diff）。
tmp=$(cd "$tmp" && pwd) || exit 2
marker="$tmp/marker"
: > "$marker"
server_pid=""

cleanup() {
  # ④ 的假端点：异常退出也要收（wait 吞掉 bash 的 "Terminated" 通报）。
  if [ -n "$server_pid" ]; then
    kill "$server_pid" 2>/dev/null
    wait "$server_pid" 2>/dev/null
  fi
  # 顺序载入语义：先按 marker（在 $tmp 里）识别并删本测试新落的
  # ablation 文件，再 rm -rf "$tmp"——反过来 marker 先没了，find 静默
  # 空转（首版实测踩中：残留 eval/ablation/ 未清）。
  if [ -d eval/ablation ] && [ -f "$marker" ]; then
    find eval/ablation -type f -newer "$marker" -exec rm -f {} + 2>/dev/null
  fi
  rm -rf "eval/cases/$CASE" "eval/cases/$CASE_ANOM" "eval/cases/$CASE_RUN" "eval/cases/$CASE_AWARE" \
    "eval/cases/$CASE_BILLS" "eval/cases/$CASE_NOSID" \
    "eval/cases/$CASE_SPREAD" "eval/cases/$CASE_TOK" "eval/lane-$LANE.txt" "$tmp"
  # 空目录撤掉（本测试新建的）；非空 = 有预先存在的数据，留着。
  rmdir eval/ablation/full eval/ablation/bare eval/ablation 2>/dev/null
  return 0
}
trap cleanup EXIT

# ---- 假二进制：-version 应答固定版本串；其余调用按 -tools 切流 ---------
# 版本串决定结果文件名（v9.9.9 · deadbee），全链路确定性。
fake="$tmp/fake-seek"
cat > "$fake" <<'OUTER'
#!/bin/bash
# fake seek binary — prints a fixed JSONL event stream (c_w3vhcm selftest)
set -u
if [ "${1:-}" = "-version" ]; then
  echo "v9.9.9 · deadbee"
  exit 0
fi
tools=0
anomaly=0
spread=0
for a in "$@"; do
  [ "$a" = "-tools" ] && tools=1
  case "$a" in *anomaly-probe*) anomaly=1 ;; esac
  case "$a" in *spread-probe*) spread=1 ;; esac
done
if [ "$anomaly" = 1 ]; then
  # hit > prompt: the accounting-bug shape ablate.sh must exclude
  cat <<'EOF'
{"type":"text_delta","delta":"anomaly","reasoning":false}
{"type":"turn_end"}
{"type":"agent_end","prompt_tokens":100,"completion_tokens":5,"cache_hit_tokens":500,"session_id":"fake-s1"}
EOF
elif [ "$spread" = 1 ]; then
  # Per-pass SPREAD (c_bf4q4x): every other stream above repeats the
  # same numbers on every pass, so the table's median cell cannot tell
  # a median from the first/last/mean/max pass — all five agree. This
  # branch varies with the call ordinal k kept in the file $FAKE_SEQ:
  # pass m = ceil(k/2) under ablate.sh's full/bare interleaving, and
  # the two lanes get different magnitude sequences (and different hit
  # shares) so each pass's bare/full ratio is distinct too.
  #   full  prompt 1000/2000/4000  hit 40%  completion 5%
  #   bare  prompt 3000/1000/4000  hit 25%  completion 5%
  # (unquoted heredoc on purpose: the numbers are interpolated.)
  k=0
  if [ -n "${FAKE_SEQ:-}" ] && [ -f "$FAKE_SEQ" ]; then
    k=$(cat "$FAKE_SEQ" 2>/dev/null)
  fi
  case "$k" in ''|*[!0-9]*) k=0 ;; esac
  k=$((k + 1))
  if [ -n "${FAKE_SEQ:-}" ]; then printf '%s' "$k" > "$FAKE_SEQ"; fi
  m=$(((k + 1) / 2))
  if [ "$tools" = 1 ]; then
    case "$m" in 1) p=3000 ;; 2) p=1000 ;; *) p=4000 ;; esac
    h=$((p / 4))
  else
    case "$m" in 1) p=1000 ;; 2) p=2000 ;; *) p=4000 ;; esac
    h=$((p * 2 / 5))
  fi
  c=$((p / 20))
  # bare 车道照旧多一次 edit：tool_calls 1/2 的车道差异在这里也成立
  extra=""
  if [ "$tools" = 1 ]; then
    extra='{"type":"tool_start","name":"edit","args":"{}"}
{"type":"tool_end","name":"edit","result":"ok"}'
  fi
  cat <<EOF
{"type":"tool_start","name":"read","args":"{}"}
{"type":"tool_end","name":"read","result":"ok"}
${extra}
{"type":"text_delta","delta":"spread probe answer","reasoning":false}
{"type":"turn_end"}
{"type":"agent_end","prompt_tokens":$p,"completion_tokens":$c,"cache_hit_tokens":$h,"session_id":"fake-s1"}
EOF
elif [ "$tools" = 1 ]; then
  cat <<'EOF'
{"type":"tool_start","name":"read","args":"{}"}
{"type":"tool_end","name":"read","result":"ok"}
{"type":"tool_start","name":"edit","args":"{}"}
{"type":"tool_end","name":"edit","result":"ok"}
{"type":"text_delta","delta":"bare lane answer","reasoning":false}
{"type":"turn_end"}
{"type":"agent_end","prompt_tokens":800,"completion_tokens":40,"cache_hit_tokens":300,"session_id":"fake-s1"}
EOF
else
  cat <<'EOF'
{"type":"tool_start","name":"read","args":"{}"}
{"type":"tool_end","name":"read","result":"ok"}
{"type":"text_delta","delta":"full lane answer","reasoning":false}
{"type":"turn_end"}
{"type":"agent_end","prompt_tokens":1000,"completion_tokens":50,"cache_hit_tokens":400,"session_id":"fake-s1"}
EOF
fi
exit 0
OUTER
chmod +x "$fake"

# ---- 合成用例：无 setup/teardown/runner（零副作用），界全过两车道 ------
mkdir -p "eval/cases/$CASE"
printf 'what is the answer?\n' > "eval/cases/$CASE/prompt.txt"
# turns=1 两变体都满足 min；agent_ends=1 满足 exact → 两车道都 PASS，
# run.sh 双跑均 exit 0（FAIL 也本是合法数据，但 PASS 让断言面更窄）。
printf '{"max_turns":3,"min_turns":1,"exact_agent_ends":1}\n' > "eval/cases/$CASE/expect.json"

results_before=$(find eval/results 2>/dev/null | sort)

# ---- 验收①：ablate.sh 双跑 + 对照表 ------------------------------------
# 四个 provider 旋钮同 ③ 一并 -u：ablate 双跑经 run.sh 缺省走 opencode
# 车道（人拍口径），残留旋钮值会把它拐进别的车道甚至形状校验 exit 2。
env -u SEEK_EVAL_PROVIDER -u SEEK_EVAL_MODEL -u SEEK_EVAL_BASE_URL -u SEEK_EVAL_API_KEY \
  -u SEEK_ABLATE_LANE SEEK_ABLATE_PASSES=2 \
  bash eval/ablate.sh "$CASE" "$fake" > "$tmp/ablate.out" 2> "$tmp/ablate.err"
ablate_rc=$?
if [ "$ablate_rc" -ne 0 ]; then
  fail "ablate.sh exited ${ablate_rc} (want 0)"
  sed 's/^/    /' "$tmp/ablate.err" >&2
fi
ls eval/ablation/full/*.jsonl >/dev/null 2>&1 || fail "no full-lane JSONL under eval/ablation/full/"
ls eval/ablation/bare/*.jsonl >/dev/null 2>&1 || fail "no bare-lane JSONL under eval/ablation/bare/"
table_file=$(ls -t eval/ablation/*.md 2>/dev/null | head -1)
if [ -z "$table_file" ]; then
  fail "no comparison table .md under eval/ablation/"
else
  grep -q '^| case |' "$table_file" || fail "table missing header row"
  grep -q '^| TOTAL |' "$table_file" || fail "table missing TOTAL row"
  # 只在本用例行内断言 F/B 单元格——预存的他用例行不背书。
  row=$(grep "| ${CASE} |" "$table_file" || true)
  if [ -z "$row" ]; then
    fail "table missing row for ${CASE}"
  else
    # turns F/B=1/1、tool_calls F/B=1/2：差异单元格证明 -tools 真送达。
    case "$row" in
      *'| 1/1 | 1/2 |'*) ;;
      *) fail "case row F/B cells wrong (want turns 1/1, tool_calls 1/2 — lane steering broken?): $row" ;;
    esac
    case "$row" in
      *'| 1000/800 |'*) ;;
      *) fail "case row prompt-token F/B wrong (want 1000/800): $row" ;;
    esac
    case "$row" in
      *'| 2/2 of 2 |'*) ;;
      *) fail "case row pass cell wrong at 2 passes (want '2/2 of 2'): $row" ;;
    esac
  fi
  grep -q '^- per-pass bare/full cost ratio: p1 .* · p2 ' "$table_file" \
    || fail "table missing the per-pass ratio line for 2 passes"
fi

# ---- 验收①b：多遍 + TOTAL 口径 + 行标签 + 跨次隔离 + 坏旋钮 -------------
mkdir -p "eval/cases/$CASE_ANOM" "eval/cases/$CASE_RUN"
printf 'anomaly-probe\n' > "eval/cases/$CASE_ANOM/prompt.txt"
printf '{"max_turns":3,"min_turns":1,"exact_agent_ends":1}\n' > "eval/cases/$CASE_ANOM/expect.json"
printf 'what is the answer?\n' > "eval/cases/$CASE_RUN/prompt.txt"
printf '{"max_turns":3,"min_turns":1,"exact_agent_ends":1}\n' > "eval/cases/$CASE_RUN/expect.json"
# runner 用例：不转发 SEEK_EVAL_EXTRA_ARGS（多数现有 runner 如此；anchor
# 与两个消融用例的 runner 转发）——
# 两车道同一命令，按构造车道无关。
# 计费口径（run.sh billed_tokens，c_bf4q4x 重派轮实证后改）：agent_end 是
# 「会话至今累计」——seek 在 -resume 时把先前会话的 usage 回放进 tracker
# （internal/cache Tracker.SetBase），链上第 n 个 agent_end 读到的是前 n 次
# 调用之和，不是第 n 次调用的量。所以三种流三种读法：
#   CASE_RUN   同一 session 的 fresh → -resume：两段是递增累计 → 取末。
#              最原始的读法（prompt 取首段 1000、hit 取最大 1300）拼出
#              「命中 > prompt」；把两段相加则是重派前的错修（真实二进制
#              实测后推翻）：同一段历史被记 1+2 次。
#   CASE_BILLS 不同 session 的两次调用 → 各自计费，相加。
#   CASE_NOSID 无 session_id（-no-save）的两次调用 → 相加。
# 三者的 hit 都非零且两段不等，取末 / 相加 / 取首 / 取最大四种聚合
# 在这三个用例上读数两两不同。
cat > "eval/cases/$CASE_RUN/runner.sh" <<'RUNNER'
#!/usr/bin/env bash
cat <<'EOF'
{"type":"turn_end"}
{"type":"agent_end","prompt_tokens":1000,"completion_tokens":10,"cache_hit_tokens":500,"session_id":"fake-r1"}
{"type":"turn_end"}
{"type":"agent_end","prompt_tokens":2000,"completion_tokens":10,"cache_hit_tokens":1300,"session_id":"fake-r1"}
EOF
RUNNER
mkdir -p "eval/cases/$CASE_BILLS" "eval/cases/$CASE_NOSID"
printf 'what is the answer?\n' | tee "eval/cases/$CASE_BILLS/prompt.txt" > "eval/cases/$CASE_NOSID/prompt.txt"
printf '{"max_turns":3,"min_turns":1,"exact_agent_ends":1}\n' | tee "eval/cases/$CASE_BILLS/expect.json" > "eval/cases/$CASE_NOSID/expect.json"
cat > "eval/cases/$CASE_BILLS/runner.sh" <<'RUNNER'
#!/usr/bin/env bash
cat <<'EOF'
{"type":"turn_end"}
{"type":"agent_end","prompt_tokens":1000,"completion_tokens":10,"cache_hit_tokens":500,"session_id":"fake-b1"}
{"type":"turn_end"}
{"type":"agent_end","prompt_tokens":2000,"completion_tokens":10,"cache_hit_tokens":1300,"session_id":"fake-b2"}
EOF
RUNNER
cat > "eval/cases/$CASE_NOSID/runner.sh" <<'RUNNER'
#!/usr/bin/env bash
cat <<'EOF'
{"type":"turn_end"}
{"type":"agent_end","prompt_tokens":1000,"completion_tokens":10,"cache_hit_tokens":500}
{"type":"turn_end"}
{"type":"agent_end","prompt_tokens":2000,"completion_tokens":10,"cache_hit_tokens":1300}
EOF
RUNNER
# 车道感知 runner：转发 SEEK_EVAL_EXTRA_ARGS（anchor-runner.sh 同款）
# → 裸核的 -tools 真送达，F/B 可比，应进 TOTAL。
mkdir -p "eval/cases/$CASE_AWARE"
printf 'what is the answer?\n' > "eval/cases/$CASE_AWARE/prompt.txt"
printf '{"max_turns":3,"min_turns":1,"exact_agent_ends":1}\n' > "eval/cases/$CASE_AWARE/expect.json"
cat > "eval/cases/$CASE_AWARE/runner.sh" <<'RUNNER'
#!/usr/bin/env bash
"$SEEK_EVAL_BINARY" -json ${SEEK_EVAL_EXTRA_ARGS-} -p "$(cat "$SEEK_EVAL_PROMPT_FILE")"
RUNNER
printf '%s\n%s\n%s\n%s\n%s\n%s\n' "$CASE" "$CASE_ANOM" "$CASE_RUN" "$CASE_BILLS" "$CASE_NOSID" "$CASE_AWARE" > "eval/lane-$LANE.txt"

env -u SEEK_EVAL_PROVIDER -u SEEK_EVAL_MODEL -u SEEK_EVAL_BASE_URL -u SEEK_EVAL_API_KEY \
  SEEK_ABLATE_LANE="$LANE" SEEK_ABLATE_PASSES=2 \
  bash eval/ablate.sh '' "$fake" > "$tmp/ablate2.out" 2> "$tmp/ablate2.err"
rc=$?
[ "$rc" -eq 0 ] || { fail "lane ablate exited ${rc} (want 0)"; sed 's/^/    /' "$tmp/ablate2.err" >&2; }
t2=$(ls -t eval/ablation/*.md 2>/dev/null | head -1)
if [ -z "$t2" ] || [ "$t2" = "$table_file" ]; then
  fail "lane ablate wrote no new table"
else
  grep "| ${CASE} |" "$t2" | grep -q '| yes |' || fail "plain case must be in TOTAL: $(grep "| ${CASE} |" "$t2")"
  grep "| ${CASE_ANOM} |" "$t2" | grep -q '| no: hit>prompt |' \
    || fail "hit>prompt case not excluded/named: $(grep "| ${CASE_ANOM} |" "$t2")"
  grep "| ${CASE_RUN} |" "$t2" | grep -q '| no: runner (lane-invariant) |' \
    || fail "runner case not excluded/named: $(grep "| ${CASE_RUN} |" "$t2")"
  grep "| ${CASE_AWARE} |" "$t2" | grep -q '| 1/2 | 1000/800 |.*| yes |' \
    || fail "lane-aware runner must be compared and in TOTAL: $(grep "| ${CASE_AWARE} |" "$t2")"
  # TOTAL = 普通用例 + 车道感知 runner：prompt 2000/1600、2 个可比用例、
  # 每车道 4 条通过行（2 用例 × 2 遍）
  trow=$(grep '^| TOTAL |' "$t2")
  case "$trow" in
    *'| 4/4 | 2/2 | 2/4 | 2000/1600 |'*'| 2 cases |') ;;
    *) fail "TOTAL must cover exactly the comparable cases (want pass 4/4, tool_calls 2/4, prompt 2000/1600, 2 cases): $trow" ;;
  esac
  grep -q "hit>prompt: ${CASE_ANOM}" "$t2" || fail "exclusion line must name the hit>prompt case"
  grep -q "runner (lane-invariant): .*${CASE_RUN}" "$t2" || fail "exclusion line must name the runner case"
  # 行标签：本次 run 在 full 车道文件里 6 用例 × 2 遍 = 12 行，pass ∈ {1,2}
  run=$(sed -n 's/.*· run: \([^ ]*\) ·.*/\1/p' "$t2" | head -1)
  ffile=$(sed -n 's/^- full rows: `\([^`]*\)`.*/\1/p' "$t2")
  n=$(jq -s --arg r "$run" '[.[] | select(.ablate_run == $r)] | length' "$ffile" 2>/dev/null)
  [ "$n" = "12" ] || fail "full lane file must hold 12 rows tagged ablate_run=${run} (got ${n:-none})"
  np=$(jq -s -r --arg r "$run" '[.[] | select(.ablate_run == $r) | .ablate_pass] | unique | map(tostring) | join(",")' "$ffile" 2>/dev/null)
  [ "$np" = "1,2" ] || fail "ablate_pass tags must be 1,2 (got ${np:-none})"
  # 计费口径（run.sh billed_tokens）：[prompt, hit, completion]
  #   同 session 链 → 末段累计 2000/1300/10（相加=3000/1800/20 是重派前
  #   的错修；取首段=1000/500/10 是最原始的 bug）
  #   不同 session / 无 id → 两段相加 3000/1800/20
  billed_of() {
    jq -s -c --arg r "$run" --arg c "$1" \
      '[.[] | select(.ablate_run == $r and .case == $c)][0] | [.prompt_tokens, .cache_hit_tokens, .completion_tokens]' "$ffile" 2>/dev/null
  }
  tok=$(billed_of "$CASE_RUN")
  [ "$tok" = "[2000,1300,10]" ] \
    || fail "same-session chain must bill its FINAL cumulative agent_end once (want [2000,1300,10], got ${tok:-none})"
  tok=$(billed_of "$CASE_BILLS")
  [ "$tok" = "[3000,1800,20]" ] \
    || fail "two distinct sessions are two bills and must add up (want [3000,1800,20], got ${tok:-none})"
  tok=$(billed_of "$CASE_NOSID")
  [ "$tok" = "[3000,1800,20]" ] \
    || fail "two -no-save calls (no session_id) are two bills and must add up (want [3000,1800,20], got ${tok:-none})"
  # 汇总行的数值面（c_bf4q4x 重派轮补）：上面只认行在不在、单元格形状
  # 对不对；比值写成倒数、命中率两车道串数，原断言下都存活（变异实测）。
  # 手算（两可比用例，数同，每遍各两行）：full (1000,400,50) 记
  # $0.0002424、bare (800,300,40) 记 $0.0001998 → 每遍 399.6/484.8 = 82%；
  # 命中率 full 1600/4000、bare 1200/3200。
  grep -q '^- per-pass bare/full cost ratio: p1 82% · p2 82% (range 82% to 82%)$' "$t2" \
    || fail "per-pass ratios wrong (want p1 82% · p2 82%, range 82% to 82%): $(grep '^- per-pass' "$t2")"
  grep -q '^- bare/full cost ratio (median-based): 82% · ' "$t2" \
    || fail "median-based ratio wrong (want 82%): $(grep 'median-based' "$t2")"
  grep -q '^- cache hit rate (all comparable rows): full 40% · bare 37.5%$' "$t2" \
    || fail "cache hit rate wrong (want full 40% · bare 37.5%): $(grep '^- cache hit rate' "$t2")"
  grep -q "^- excluded from TOTAL — runner (lane-invariant): ${CASE_BILLS}, ${CASE_NOSID}, ${CASE_RUN} · hit>prompt: ${CASE_ANOM} · missing lane: none\$" "$t2" \
    || fail "exclusion line must read 'runner … <three runner cases, sorted> · hit>prompt: <anomaly case> · missing lane: none': $(grep '^- excluded from TOTAL' "$t2")"
fi

# 跨次隔离：同一天再跑一遍（1 遍）——lane 文件里已有上一次的行，表只读本次。
env -u SEEK_EVAL_PROVIDER -u SEEK_EVAL_MODEL -u SEEK_EVAL_BASE_URL -u SEEK_EVAL_API_KEY \
  SEEK_ABLATE_LANE="$LANE" SEEK_ABLATE_PASSES=1 \
  bash eval/ablate.sh '' "$fake" > "$tmp/ablate3.out" 2> "$tmp/ablate3.err" \
  || fail "second lane ablate exited non-zero"
t3=$(ls -t eval/ablation/*.md 2>/dev/null | head -1)
grep "| ${CASE} |" "$t3" | grep -q '| pass/pass |' \
  || fail "earlier run's rows leaked into the new table (want single-pass 'pass/pass'): $(grep "| ${CASE} |" "$t3")"

# 坏旋钮：exit 2，且在跑任何用例之前
out=$(SEEK_ABLATE_PASSES=0 bash eval/ablate.sh "$CASE" "$fake" 2>&1); rc=$?
[ "$rc" -eq 2 ] || fail "SEEK_ABLATE_PASSES=0 must exit 2 (got $rc)"
out=$(SEEK_ABLATE_PASSES=x bash eval/ablate.sh "$CASE" "$fake" 2>&1); rc=$?
[ "$rc" -eq 2 ] || fail "SEEK_ABLATE_PASSES=x must exit 2 (got $rc)"
out=$(SEEK_ABLATE_LANE="$LANE" bash eval/ablate.sh "$CASE" "$fake" 2>&1); rc=$?
[ "$rc" -eq 2 ] || fail "SEEK_ABLATE_LANE + case name must exit 2 (got $rc)"

# ---- 验收①c：N 遍统计的数值面（c_bf4q4x 重派轮补）----------------------
# ①/①b 的假流每遍数字相同，表里的「中位数」取首遍/末遍/均值/最大值都是
# 同一个数——变异实测这四种错写法在原断言下全部存活。这里用随调用序号
# 变化的流（假二进制的 spread-probe 分支，序号记在 $FAKE_SEQ）跑 3 遍，
# 把手算值钉死。成本单位 1e-6 USD（未命中 ×0.30 + 命中 ×0.006 + 输出 ×1.20）：
#   遍      1          2          3          → 中位
#   full  1000/400/50  2000/800/100  4000/1600/200   prompt 2000  cost  484.8
#   bare  3000/750/150  1000/250/50   4000/1000/200   prompt 3000  cost  859.5
#         cost 242.4 | 484.8 | 969.6        cost 859.5 | 286.5 | 1146
# 中位 prompt 2000/3000：首遍 1000/3000、末遍 4000/4000、均值 2333.3/2666.7、
# 最大值 4000/4000，四种错法各得不同的数；每遍比值 859.5/242.4、286.5/484.8、
# 1146/969.6 = 355%/59%/118%（两车道量级序列不同，比值才逐遍不同——
# 每遍成本不按遍过滤的话三条全是 135%）；中位比值 859.5/484.8 = 177%；
# 命中率 full 2800/7000 = 40%、bare 2000/8000 = 25%（两车道 hit 占比不同，
# 串了车道就读成另一个数）。
mkdir -p "eval/cases/$CASE_SPREAD"
printf 'spread-probe\n' > "eval/cases/$CASE_SPREAD/prompt.txt"
printf '{"max_turns":3,"min_turns":1,"exact_agent_ends":1}\n' > "eval/cases/$CASE_SPREAD/expect.json"
: > "$tmp/seq"
env -u SEEK_EVAL_PROVIDER -u SEEK_EVAL_MODEL -u SEEK_EVAL_BASE_URL -u SEEK_EVAL_API_KEY \
  -u SEEK_ABLATE_LANE FAKE_SEQ="$tmp/seq" SEEK_ABLATE_PASSES=3 \
  bash eval/ablate.sh "$CASE_SPREAD" "$fake" > "$tmp/ablate4.out" 2> "$tmp/ablate4.err"
rc=$?
[ "$rc" -eq 0 ] || { fail "spread ablate exited ${rc} (want 0)"; sed 's/^/    /' "$tmp/ablate4.err" >&2; }
[ "$(cat "$tmp/seq" 2>/dev/null)" = "6" ] \
  || fail "spread probe must be invoked exactly 6 times (3 passes x 2 lanes; counter reads $(cat "$tmp/seq" 2>/dev/null))"
t4=$(ls -t eval/ablation/*.md 2>/dev/null | head -1)
if [ -z "$t4" ] || [ "$t4" = "$t3" ]; then
  fail "spread ablate wrote no new table"
else
  spread_row=$(grep "| ${CASE_SPREAD} |" "$t4" || true)
  # 单元格 = 各遍中位：pass 3/3 of 3、turns 1/1、tool_calls 1/2、
  # prompt 2000/3000、completion 100/150、cost 0.0005/0.0009（4 位小数）
  case "$spread_row" in
    *'| 3/3 of 3 | 1/1 | 1/2 | 2000/3000 | 100/150 | 0.0005/0.0009 | yes |'*) ;;
    *) fail "spread row must carry per-case MEDIANS over 3 passes (want '3/3 of 3 | 1/1 | 1/2 | 2000/3000 | 100/150 | 0.0005/0.0009 | yes'): $spread_row" ;;
  esac
  trow4=$(grep '^| TOTAL |' "$t4")
  case "$trow4" in
    *'| 3/3 | 1/1 | 1/2 | 2000/3000 | 100/150 | 0.0005/0.0009 | 1 cases |') ;;
    *) fail "spread TOTAL must be sums of per-case MEDIANS (want prompt 2000/3000, 1 case): $trow4" ;;
  esac
  grep -q '^- passes: 3 per lane, interleaved; ' "$t4" \
    || fail "passes line must report 3 interleaved passes: $(grep '^- passes:' "$t4")"
  grep -q '^- bare/full cost ratio (median-based): 177% · pass delta (bare - full, rows): 0$' "$t4" \
    || fail "median-based ratio wrong (want 177%): $(grep 'median-based' "$t4")"
  grep -q '^- per-pass bare/full cost ratio: p1 355% · p2 59% · p3 118% (range 59% to 355%)$' "$t4" \
    || fail "per-pass ratios/dispersion wrong (want p1 355% · p2 59% · p3 118%, range 59% to 355%): $(grep '^- per-pass' "$t4")"
  grep -q '^- cache hit rate (all comparable rows): full 40% · bare 25%$' "$t4" \
    || fail "cache hit rate wrong (want full 40% · bare 25%): $(grep '^- cache hit rate' "$t4")"
  grep -q '^- excluded from TOTAL — runner (lane-invariant): none · hit>prompt: none · missing lane: none$' "$t4" \
    || fail "exclusion line must name nothing and say none three times: $(grep '^- excluded from TOTAL' "$t4")"
  # 行标签：单用例 3 遍 → bare 车道文件里本次 run 3 行，pass 依次 1,2,3
  # （run id 从本次表头取——与 ①b 那次不是同一个 run）
  run4=$(sed -n 's/.*· run: \([^ ]*\) ·.*/\1/p' "$t4" | head -1)
  bfile=$(sed -n 's/^- bare rows: `\([^`]*\)`.*/\1/p' "$t4")
  bp=$(jq -s -r --arg r "$run4" '[.[] | select(.ablate_run == $r) | .ablate_pass] | sort | map(tostring) | join(",")' "$bfile" 2>/dev/null)
  [ "$bp" = "1,2,3" ] || fail "spread run must tag 3 bare rows with ablate_pass 1,2,3 (got ${bp:-none})"
fi
# 偶数遍是合法配置：中位 = 两中间值的平均。同一条流跑 2 遍 → full
# 1000/2000 → 1500（completion 75、cost (242.4+484.8)/2 = 363.6），bare
# 3000/1000 → 2000（completion 100、cost 573）；每遍比值仍是 355%/59%。
: > "$tmp/seq"
env -u SEEK_EVAL_PROVIDER -u SEEK_EVAL_MODEL -u SEEK_EVAL_BASE_URL -u SEEK_EVAL_API_KEY \
  -u SEEK_ABLATE_LANE FAKE_SEQ="$tmp/seq" SEEK_ABLATE_PASSES=2 \
  bash eval/ablate.sh "$CASE_SPREAD" "$fake" > "$tmp/ablate5.out" 2> "$tmp/ablate5.err"
rc=$?
[ "$rc" -eq 0 ] || { fail "2-pass spread ablate exited ${rc} (want 0)"; sed 's/^/    /' "$tmp/ablate5.err" >&2; }
t5=$(ls -t eval/ablation/*.md 2>/dev/null | head -1)
if [ -z "$t5" ] || [ "$t5" = "$t4" ]; then
  fail "2-pass spread ablate wrote no new table"
else
  case "$(grep "| ${CASE_SPREAD} |" "$t5" || true)" in
    *'| 2/2 of 2 | 1/1 | 1/2 | 1500/2000 | 75/100 | 0.0004/0.0006 | yes |'*) ;;
    *) fail "even pass count: median must average the two middle passes (want '2/2 of 2 | 1/1 | 1/2 | 1500/2000 | 75/100 | 0.0004/0.0006 | yes'): $(grep "| ${CASE_SPREAD} |" "$t5")" ;;
  esac
  grep -q '^- per-pass bare/full cost ratio: p1 355% · p2 59% (range 59% to 355%)$' "$t5" \
    || fail "2-pass per-pass ratios wrong (want p1 355% · p2 59%): $(grep '^- per-pass' "$t5")"
fi

# ---- 验收④：计费口径对真二进制成立（c_bf4q4x 重派轮补）------------------
# ①b 的三种流是手写的，默认了「agent_end 的 token 是会话累计」——重派前
# 的求和修法在手写流上自洽且全绿，直到真二进制上跑 resume 链才露馅。
# 这一段钉的是 seek 侧契约 ↔ eval 侧读法这一对：真 seek × 本地假端点
# （回环、假 key；usage 恒为 prompt 100 / completion 5 / cached 40），
# runner 走一次 fresh → -resume → -resume。断言两层——
#   seek 侧：三个 agent_end 的 prompt 依次 100/200/300（会话至今累计，
#            cmd/seek → internal/cache Tracker.SetBase；端点每次实报
#            100，共 3 次请求）；
#   eval 侧：行记 300/120/15 = 末段累计 = 全链真实计费。相加口径读
#            600/240/30，取首段口径读 100/40/5。seek 侧先红时提示的是
#            契约变了（届时重推 billed_tokens），不是 eval 回归。
go build -o "$tmp/seek-real" ./cmd/seek \
  || { echo "eval-ablate selftest: go build failed (④)" >&2; exit 2; }

PORT=$((20000 + RANDOM % 20000))
server_log="$tmp/server.log"
: > "$server_log"
PORT=$PORT LOG=$server_log FAKE_USAGE_PROMPT=100 FAKE_USAGE_COMPLETION=5 FAKE_USAGE_CACHED=40 \
  python3 eval/tools/fake_openai_compat.py > "$tmp/server.out" 2> "$tmp/server.err" &
server_pid=$!
up=0
for _ in 1 2 3 4 5 6 7 8 9 10; do
  code=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/" || true)
  [ "$code" = "501" ] && { up=1; break; }   # GET 未实现 = 服务器已在线（GET 不进请求日志）
  sleep 0.3
done
[ "$up" = 1 ] || { echo "eval-ablate selftest: fake endpoint did not come up on :$PORT (④)" >&2; cat "$tmp/server.err" >&2; exit 2; }
fake_url="http://127.0.0.1:$PORT/v1/chat/completions"

mkdir -p "eval/cases/$CASE_TOK"
printf 'runner drives a fresh → -resume → -resume chain\n' > "eval/cases/$CASE_TOK/prompt.txt"
printf '{"max_turns":3,"min_turns":1,"exact_agent_ends":3,"exact_session_id_distinct":1,"max_session_id_missing":0,"max_nonzero_exits":0}\n' \
  > "eval/cases/$CASE_TOK/expect.json"
cat > "eval/cases/$CASE_TOK/runner.sh" <<'RUNNER'
#!/usr/bin/env bash
# One saved session driven fresh → -resume → -resume (the shape of
# glm-lane-contract / long-session-resume-chain). Each step's agent_end
# prompt_tokens is appended to $ABT_AGENT_ENDS for the seek-side assertion.
set -u
sid=""
n=0
while [ "$n" -lt 3 ]; do
  n=$((n + 1))
  out=$(mktemp)
  if [ -z "$sid" ]; then
    "$SEEK_EVAL_BINARY" -yolo -max-turns "$SEEK_EVAL_MAX_TURNS" -json ${SEEK_EVAL_PROVIDER_ARGS-} \
      -p "question $n" > "$out" 2>/dev/null
  else
    "$SEEK_EVAL_BINARY" -yolo -max-turns "$SEEK_EVAL_MAX_TURNS" -json ${SEEK_EVAL_PROVIDER_ARGS-} \
      -resume "$sid" -p "question $n" > "$out" 2>/dev/null
  fi
  rc=$?
  cat "$out"
  jq -r 'select(.type=="agent_end") | .prompt_tokens' "$out" >> "$ABT_AGENT_ENDS"
  [ -z "$sid" ] && sid=$(jq -rs 'map(select(.type=="agent_end")) | .[0].session_id // empty' "$out")
  rm -f "$out"
  printf '{"type":"runner_fact","invocation":%d,"exit_code":%d}\n' "$n" "$rc"
done
RUNNER
: > "$tmp/agent-ends"
reqs_before=$(wc -l < "$server_log" | tr -d ' ')
env -u SEEK_EVAL_EXTRA_ARGS \
  SEEK_HOME="$tmp/seekhome" \
  SEEK_EVAL_PROVIDER=compatible SEEK_EVAL_BASE_URL="$fake_url" \
  SEEK_EVAL_API_KEY=fake-ablate-key SEEK_EVAL_MODEL=fake-model \
  SEEK_EVAL_JUDGE=0 SEEK_EVAL_RESULTS_DIR="$tmp/tok-results" \
  ABT_AGENT_ENDS="$tmp/agent-ends" \
  bash eval/run.sh "$CASE_TOK" "$tmp/seek-real" > "$tmp/tok.out" 2> "$tmp/tok.err"
rc=$?
[ "$rc" -eq 0 ] || { fail "token-accounting run.sh exited ${rc} (want 0)"; sed -n '$p' "$tmp/tok.out" >&2; sed 's/^/    /' "$tmp/tok.err" | tail -8 >&2; }
reqs_after=$(wc -l < "$server_log" | tr -d ' ')
ends=$(tr '\n' ' ' < "$tmp/agent-ends" | sed 's/ $//')
[ "$ends" = "100 200 300" ] \
  || fail "seek side: agent_end.prompt_tokens along a resumed chain must read the session-to-date cumulative 100/200/300 (got: ${ends:-none}) — an intentional change here means re-deriving eval/run.sh billed_tokens"
[ "$((reqs_after - reqs_before))" = "3" ] \
  || fail "endpoint must have served exactly 3 requests for the 3-link chain (got $((reqs_after - reqs_before)))"
tokrow=$(ls -t "$tmp/tok-results"/*.jsonl 2>/dev/null | head -1)
if [ -z "$tokrow" ]; then
  fail "token-accounting run wrote no result row"
else
  billed=$(jq -c '{p: .prompt_tokens, h: .cache_hit_tokens, c: .completion_tokens, pass, agent_ends: .metrics.agent_ends, sid: .metrics.session_id_distinct}' "$tokrow")
  [ "$billed" = '{"p":300,"h":120,"c":15,"pass":true,"agent_ends":3,"sid":1}' ] \
    || fail "row must bill the chain once: want {p:300,h:120,c:15,pass:true,agent_ends:3,sid:1}, got ${billed} (summing agent_ends would read 600/240/30, reading the first one 100/40/5)"
fi
kill "$server_pid" 2>/dev/null
wait "$server_pid" 2>/dev/null
server_pid=""

# ---- 验收②（前半）：eval/results/ 零新增 --------------------------------
results_after=$(find eval/results 2>/dev/null | sort)
if [ "$results_before" != "$results_after" ]; then
  fail "eval/results inventory changed (ablation rows must never land there)"
  diff <(printf '%s\n' "$results_before") <(printf '%s\n' "$results_after") \
    | sed 's/^/    /' >&2
fi

# ---- 验收②（后半）：无 env 时 run.sh 输出与改动前字节一致 ----------------
# 改动前 = eval/run.sh 历史中最新一个不含 SEEK_EVAL_RESULTS_DIR 的 blob
# （env 钩子由 c_w3vhcm 引入）。找不到说明历史被改写/浅克隆——报错退出，
# 不静默跳过。
pre=""
for c in $(git log --format=%H -- eval/run.sh); do
  if ! git show "$c":eval/run.sh 2>/dev/null | grep -q SEEK_EVAL_RESULTS_DIR; then
    pre=$c
    break
  fi
done
if [ -z "$pre" ]; then
  echo "eval-ablate selftest: cannot locate pre-change run.sh in git history" >&2
  exit 2
fi

mkdir -p "$tmp/old/eval/cases/$CASE" "$tmp/new/eval/cases/$CASE"
git show "$pre":eval/run.sh > "$tmp/old/eval/run.sh"
cp eval/run.sh "$tmp/new/eval/run.sh"
for side in old new; do
  cp "eval/cases/$CASE/prompt.txt" "eval/cases/$CASE/expect.json" "$tmp/$side/eval/cases/$CASE/"
done

# env -u：车道环境里即使残留这些变量也不影响「不设」口径。四个
# provider 旋钮必须一并清（人拍缺省翻转后残留值会把两侧 run.sh 拐进
# 别的车道甚至形状校验 exit 2，污染本测试所守的 ablation 对比面）。
env -u SEEK_EVAL_RESULTS_DIR -u SEEK_EVAL_EXTRA_ARGS \
  -u SEEK_EVAL_PROVIDER -u SEEK_EVAL_MODEL -u SEEK_EVAL_BASE_URL -u SEEK_EVAL_API_KEY \
  bash "$tmp/old/eval/run.sh" "$CASE" "$fake" > "$tmp/old.out" 2> "$tmp/old.err"
old_rc=$?
env -u SEEK_EVAL_RESULTS_DIR -u SEEK_EVAL_EXTRA_ARGS \
  -u SEEK_EVAL_PROVIDER -u SEEK_EVAL_MODEL -u SEEK_EVAL_BASE_URL -u SEEK_EVAL_API_KEY \
  bash "$tmp/new/eval/run.sh" "$CASE" "$fake" > "$tmp/new.out" 2> "$tmp/new.err"
new_rc=$?
[ "$old_rc" -eq 0 ] || fail "pre-change run.sh exited ${old_rc} (want 0)"
[ "$new_rc" -eq 0 ] || fail "current run.sh exited ${new_rc} (want 0)"

# 归一化：沙盒根（old/new 各自归 ROOT）、tmp 公共前缀、ran_at 时间戳、
# 结果文件名日期戳、PASS 行耗时、行内 elapsed_s —— 全部是同一脚本连跑
# 两次也会变的字段；其余字节必须一致。
# 例外：metric vocabulary 的 append-only 扩展。锚点 pre 固定在 c_w3vhcm
# 之前的 blob，任何新增 metric 键都会让结果行多一个字段——那是合法演
# 进，不是行为回归。只剥新键的【默认 0 值】（新键清单 = 锚点之后加入
# vocabulary 的键）：值非 0 时不剥，diff 照样红——守护面不因此弱化。
# 2026-11-21 起清单：runner_assert_failures（E3 plan-e2e，c_c5wwey）；
# 2026-11-21 第二批：references_calls / bash_grep_calls /
# bash_cd_prefix_calls / parallel_turns（40 会话基线，见 eval/README.md
# 指标表与 docs/pitfalls/eval/ 的同名坑条）；2026-11-22 第一批**删除**：
# think_calls（think 工具退役，c_cs4dw6）——锚侧历史 blob 仍带该键，
# 同款规则剥其默认 0 值，删除才不破字节等价。2026-12-19 又加三键：
# empty_response_turns / webfetch_calls / webfetch_blocked（空补全
# 分类 + webfetch SSRF 门指标，lane 自测同批同款）。
norm() {
  sed -E \
    -e "s|$tmp/$1|ROOT|g" \
    -e "s|$tmp|TMP|g" \
    -e 's|20[0-9]{2}-[0-9]{2}-[0-9]{2}T[0-9:]{8}Z|TS|g' \
    -e 's|20[0-9]{2}-[0-9]{2}-[0-9]{2}-v9\.9\.9-deadbee|DATE-v9.9.9-deadbee|g' \
    -e 's|\([0-9]+s,|(Xs,|g' \
    -e 's|elapsed_s":[0-9]+|elapsed_s":E|g' \
    -e 's|,"think_calls":0||g' \
    -e 's|,"runner_assert_failures":0||g' \
    -e 's|,"references_calls":0||g' \
    -e 's|,"bash_grep_calls":0||g' \
    -e 's|,"bash_cd_prefix_calls":0||g' \
    -e 's|,"parallel_turns":0||g' \
    -e 's|,"empty_response_turns":0||g' \
    -e 's|,"webfetch_calls":0||g' \
    -e 's|,"webfetch_blocked":0||g'
}
for side in old new; do
  set -- "$tmp/$side/eval/results/"*.jsonl
  if [ ! -f "$1" ]; then
    fail "$side sandbox wrote no results row"
    : > "$tmp/$side.rows"
  else
    cat "$@" > "$tmp/$side.rows"
  fi
  cat "$tmp/$side.out" "$tmp/$side.err" "$tmp/$side.rows" | norm "$side" > "$tmp/$side.norm"
  # 空产物防御：sed 表达式出错时两侧同样归一化为空，cmp 两个空文件会
  # 假绿（首版实测踩中：缺 | 分隔符 → "unescaped newline" → 双空 →
  # PASS）。非空断言把这条退化路径钉死。
  [ -s "$tmp/$side.norm" ] || fail "$side normalized output is empty (norm/sed broken?)"
done
if ! cmp -s "$tmp/old.norm" "$tmp/new.norm"; then
  fail "no-env run.sh output differs from pre-change ${pre}:"
  diff "$tmp/old.norm" "$tmp/new.norm" | head -10 | sed 's/^/    /' >&2
fi

if [ "$fails" -eq 0 ]; then
  echo "eval-ablate selftest: PASS (N-pass dual-run table + per-case median/per-pass ratio/dispersion/hit-rate numerics + billing rule (same-session chain takes its final cumulative, distinct sessions add up; real-binary proof) + TOTAL excludes runner/hit>prompt + row tags + run isolation + knob checks + eval/results untouched + no-env run.sh byte-identical to ${pre})"
  exit 0
fi
echo "eval-ablate selftest: FAIL (${fails} assertion(s))" >&2
exit 1
