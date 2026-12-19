#!/bin/bash
# eval-provider-test.sh — eval/run.sh provider 车道（c_ffzic2，2026-11-19）
# 的确定性自测。脚本自动进 selftest 发现名单，裸跑即自测。
#
# 为什么存在：批量/无人值守 eval 不得烧计量 DeepSeek key（v8.md §9.1
# 口径：测试默认 OpenCode Go 套餐 DeepSeek，订阅内）。本脚本把「车道真的
# 切过去了」的证明收进受审代码，全部在假端点/假 key 下进行：
#
#   ① 配置读取：SEEK_EVAL_PROVIDER/MODEL/BASE_URL/API_KEY 四旋钮 →
#      默认调用的 argv（-provider/-model/-base-url）与导出的车道环境
#      变量（OPENCODE_API_KEY / OPENAI_API_KEY / OPENCODE_BASE_URL /
#      SEEK_EVAL_PROVIDER_ARGS）。假二进制记录 argv+env 视图逐项断言。
#      人拍缺省（2026-11-20，疑点 A 选 (a)）两条路径都钉死：
#      四旋钮全不设 = opencode 缺省车道（argv 带 -provider opencode、
#      env 侧计量 key 被擦）；SEEK_EVAL_PROVIDER=deepseek = 显式回退
#      计量 key 车道（argv 无 -provider、计量 key 原样可见——回到计量
#      只能显式人工指名，批量/无人值守永不缺省烧计量 key）。
#   ② 请求目标切换 + 计量 key 零引用：真 seek 二进制 × 本地假
#      OpenAI 兼容端点（eval/tools/fake_openai_compat.py 记录每个 POST
#      的 path/auth/model）。compatible、显式 opencode、缺省 opencode
#      （仅设 BASE_URL/API_KEY 旁路旋钮，PROVIDER 不设）三条腿：
#      断言请求打到了假端点的路径、Bearer 是假车道 key、body 里的 model
#      与旋钮一致（opencode 不传 -model 时线上就是 deepseek-v4.1-flash
#      ——车道缺省模型的在线证明，缺省腿同样成立）；计量 key 金丝雀
#      （env 侧 + 临时 SEEK_HOME 的 config 侧各埋一只）在服务端日志
#      零出现；opencode 车道还埋了 config preset 劫持端点，断言被
#      OPENCODE_BASE_URL 导出压过（请求没打到劫持端口）。
#   ③ runner 转发契约：带 runner.sh 的用例收到导出的
#      SEEK_EVAL_PROVIDER_ARGS / 车道凭证 env、且看不到被擦除的
#      DEEPSEEK_API_KEY（mcp-arm-runner 类自建调用转发的一行接线形状）；
#      deepseek 回退腿反证计量 key 只在 deepseek 车道对 runner 可见。
#   ③b 隔离 HOME 的凭据播种：runner 覆写 SEEK_HOME 时用
#      eval/tools/lane-auth-seed.sh 从 run.sh 的沙盒 $SEEK_HOME 播种
#      config.json 与 opencode-auth.json(0600)（opencode 车道且未设
#      OPENCODE_API_KEY 时）——真 HOME 里的 opencode-auth.json 金丝雀
#      不得出现在播种结果里；deepseek 车道不播种 auth。
#   ④ 形状校验：compatible 缺 BASE_URL / 未知 provider → exit 2 带说明。
#
# 全部产物落 mktemp 沙盒与 eval/cases/zprovider-*（z 前缀远离真实用例
# 域），trap 退场清干净；eval/results/ 全程零接触（所有 run.sh 调用都
# 重定向 SEEK_EVAL_RESULTS_DIR）。
#
# macOS bash 3.2 兼容（selftest 通道全仓口径）：无 mapfile / 关联数组。
set -u
cd "$(dirname "$0")/.." || exit 2

fails=0
fail() { echo "eval-provider selftest: FAIL: $1" >&2; fails=$((fails+1)); }

command -v jq >/dev/null 2>&1 || { echo "eval-provider selftest: jq required" >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "eval-provider selftest: python3 required" >&2; exit 2; }
command -v curl >/dev/null 2>&1 || { echo "eval-provider selftest: curl required" >&2; exit 2; }
command -v go >/dev/null 2>&1 || { echo "eval-provider selftest: go required (builds the real binary)" >&2; exit 2; }

CASE1=zprovider-selftest
CASE2=zprovider-runner-selftest
CASE3=zprovider-seed-selftest
tmp=$(mktemp -d "${TMPDIR:-/tmp}/eval-provider-selftest.XXXXXX")
tmp=$(cd "$tmp" && pwd) || exit 2   # 规范化：折叠 // 与 /private/var 符号链接
export SEEK_PROVIDER_TEST_LOG="$tmp/invocations.log"
: > "$SEEK_PROVIDER_TEST_LOG"

server_pid=""
cleanup() {
  # wait 吞掉 bash 的 "Terminated" 作业通报，退出输出保持一行结论。
  if [ -n "$server_pid" ]; then
    kill "$server_pid" 2>/dev/null
    wait "$server_pid" 2>/dev/null
  fi
  rm -rf "eval/cases/$CASE1" "eval/cases/$CASE2" "eval/cases/$CASE3" "$tmp"
  return 0
}
trap cleanup EXIT

results_before=$(find eval/results 2>/dev/null | sort)

# ---- 两个合成用例：界全过（1 turn / 1 agent_end），无 setup/teardown ----
mkdir -p "eval/cases/$CASE1"
printf 'what is the answer?\n' > "eval/cases/$CASE1/prompt.txt"
printf '{"max_turns":3,"min_turns":1,"exact_agent_ends":1}\n' > "eval/cases/$CASE1/expect.json"

# runner 用例：记录 env 契约视图后按转发形状自建调用（mcp-arm-runner
# 的接线同款——${SEEK_EVAL_PROVIDER_ARGS-} 未设/为空都安全）。
mkdir -p "eval/cases/$CASE2"
printf 'what is the answer?\n' > "eval/cases/$CASE2/prompt.txt"
printf '{"max_turns":3,"min_turns":1,"exact_agent_ends":1}\n' > "eval/cases/$CASE2/expect.json"
cat > "eval/cases/$CASE2/runner.sh" <<'RUNNER'
#!/usr/bin/env bash
set -u
{
  echo "=== runner-env"
  echo "rargs:${SEEK_EVAL_PROVIDER_ARGS-"<RUNNER-UNSET>"}"
  echo "renv:DEEPSEEK_API_KEY=${DEEPSEEK_API_KEY-"<RUNNER-UNSET>"}"
  echo "renv:OPENCODE_API_KEY=${OPENCODE_API_KEY-"<RUNNER-UNSET>"}"
} >> "${SEEK_PROVIDER_TEST_LOG:-/dev/null}"
prompt=$(cat "$SEEK_EVAL_PROMPT_FILE")
"$SEEK_EVAL_BINARY" -yolo -no-save -max-turns "$SEEK_EVAL_MAX_TURNS" \
  -json ${SEEK_EVAL_PROVIDER_ARGS-} -p "$prompt"
RUNNER

# 播种用例（③b）：runner 覆写 SEEK_HOME 时用 eval/tools/lane-auth-seed.sh
# 从 run.sh 的沙盒 $SEEK_HOME 播种凭据（config.json + opencode 车道且无
# OPENCODE_API_KEY 时的 opencode-auth.json 0600）。SEED_OUT 指到本次腿的
# 独立目录；结果行只记「有无/权限/内容」，判据在下方断言里。
mkdir -p "eval/cases/$CASE3"
printf 'what is the answer?\n' > "eval/cases/$CASE3/prompt.txt"
printf '{"max_turns":3,"min_turns":1,"exact_agent_ends":1}\n' > "eval/cases/$CASE3/expect.json"
cat > "eval/cases/$CASE3/runner.sh" <<'RUNNER'
#!/usr/bin/env bash
set -u
. "$SEEK_EVAL_REPO_ROOT/eval/tools/lane-auth-seed.sh"
out=${SEED_OUT:?SEED_OUT required}
rm -rf "$out"; mkdir -p "$out"
lane_auth_seed "$out"
{
  echo "=== seed"
  if [ -f "$out/config.json" ]; then
    echo "seed:config=$(cat "$out/config.json")"
  else
    echo "seed:config=<absent>"
  fi
  if [ -f "$out/opencode-auth.json" ]; then
    echo "seed:auth_present=yes"
    echo "seed:auth_mode=$(stat -c '%a' "$out/opencode-auth.json" 2>/dev/null || stat -f '%Lp' "$out/opencode-auth.json" 2>/dev/null || echo unknown)"
    echo "seed:auth_content=$(cat "$out/opencode-auth.json")"
  else
    echo "seed:auth_present=no"
  fi
} >> "${SEEK_PROVIDER_TEST_LOG:-/dev/null}"
cat <<'EOF'
{"type":"text_delta","delta":"seed ok","reasoning":false}
{"type":"turn_end"}
{"type":"agent_end","prompt_tokens":10,"completion_tokens":2,"cache_hit_tokens":0,"session_id":"fake-s2"}
EOF
exit 0
RUNNER

# ---- 假二进制：-version 固定串；其余记录 argv+env 视图，回放固定流 ----
fake="$tmp/fake-seek"
cat > "$fake" <<'OUTER'
#!/bin/bash
# fake seek binary — logs argv + provider-lane env view, fixed stream
set -u
log=${SEEK_PROVIDER_TEST_LOG:-/dev/null}
if [ "${1:-}" = "-version" ]; then
  { echo "=== version"; } >> "$log"
  echo "v9.9.9 · deadbee"
  exit 0
fi
{
  echo "=== invocation"
  echo "argv:$*"
  echo "env:DEEPSEEK_API_KEY=${DEEPSEEK_API_KEY-"<UNSET>"}"
  echo "env:OPENCODE_API_KEY=${OPENCODE_API_KEY-"<UNSET>"}"
  echo "env:OPENAI_API_KEY=${OPENAI_API_KEY-"<UNSET>"}"
  echo "env:OPENCODE_BASE_URL=${OPENCODE_BASE_URL-"<UNSET>"}"
  echo "env:OPENDESIGN_API_KEY=${OPENDESIGN_API_KEY-"<UNSET>"}"
  echo "env:OPENDESIGN_BASE_URL=${OPENDESIGN_BASE_URL-"<UNSET>"}"
  echo "env:SEEK_EVAL_JUDGE_MODEL=${SEEK_EVAL_JUDGE_MODEL-"<UNSET>"}"
  echo "env:SEEK_EVAL_PROVIDER_ARGS=${SEEK_EVAL_PROVIDER_ARGS-"<UNSET>"}"
} >> "$log"
cat <<'EOF'
{"type":"text_delta","delta":"lane answer","reasoning":false}
{"type":"turn_end"}
{"type":"agent_end","prompt_tokens":10,"completion_tokens":2,"cache_hit_tokens":0,"session_id":"fake-s1"}
EOF
exit 0
OUTER
chmod +x "$fake"

# snapshot → 跑一条腿 → 取本腿新增的日志切片（免解析整份累积日志）。
snap() { wc -l < "$SEEK_PROVIDER_TEST_LOG" | tr -d ' '; }
slice() { # slice FROM_LINE — 本腿新增行
  sed -n "$(( $1 + 1 )),\$p" "$SEEK_PROVIDER_TEST_LOG"
}

CANARY=seek-eval-metered-canary

# ---- ① 配置读取（假二进制；四旋钮映射进 argv 与导出 env）--------------
# 腿 A：缺省（四旋钮全不设，人拍 2026-11-20）——argv 带 -provider
#       opencode（不带 -model/-base-url）；凭证未设时不导出（seek 内部
#       解析存储登录）；env 侧计量 key 被擦；ARGS 契约变量非空导出。
s=$(snap)
env -u SEEK_EVAL_PROVIDER -u SEEK_EVAL_MODEL -u SEEK_EVAL_BASE_URL -u SEEK_EVAL_API_KEY \
  DEEPSEEK_API_KEY="$CANARY" SEEK_EVAL_RESULTS_DIR="$tmp/ra" \
  bash eval/run.sh "$CASE1" "$fake" > "$tmp/legA.out" 2> "$tmp/legA.err" \
  || fail "leg A (default) run.sh exited non-zero"
blk=$(slice "$s")
grep -q 'argv:.*-provider opencode' <<<"$blk" || fail "leg A: default lane argv missing '-provider opencode': $blk"
case "$blk" in
  *"-model"*|*"-base-url"*) fail "leg A: unexpected -model/-base-url with knobs unset: $blk" ;;
esac
grep -q 'env:OPENCODE_API_KEY=<UNSET>' <<<"$blk" || fail "leg A: no knob key must not export OPENCODE_API_KEY: $blk"
grep -q 'env:DEEPSEEK_API_KEY=<UNSET>' <<<"$blk" || fail "leg A: metered key not scrubbed on the default lane: $blk"
grep -q 'env:SEEK_EVAL_PROVIDER_ARGS=-provider opencode' <<<"$blk" \
  || fail "leg A: SEEK_EVAL_PROVIDER_ARGS contract var not exported: $blk"

# 腿 A2：显式回退（SEEK_EVAL_PROVIDER=deepseek）——argv 无 -provider
#        （deepseek 是 seek 缺省 provider，historical 形状）；env 侧
#        计量 key 原样可见（deepseek 车道就是计量车道，不擦）；ARGS
#        契约变量为空串（导出但空，runner 的 ${VAR-} 空安全）。
s=$(snap)
SEEK_EVAL_PROVIDER=deepseek \
  DEEPSEEK_API_KEY="$CANARY" SEEK_EVAL_RESULTS_DIR="$tmp/ra2" \
  bash eval/run.sh "$CASE1" "$fake" > "$tmp/legA2.out" 2> "$tmp/legA2.err" \
  || fail "leg A2 (deepseek fallback) run.sh exited non-zero"
blk=$(slice "$s")
case "$blk" in
  *"-provider"*) fail "leg A2: deepseek fallback argv must not carry -provider: $blk" ;;
esac
grep -q "env:DEEPSEEK_API_KEY=$CANARY" <<<"$blk" \
  || fail "leg A2: deepseek lane must leave env DEEPSEEK_API_KEY alone: $blk"
grep -q 'env:SEEK_EVAL_PROVIDER_ARGS=$' <<<"$blk" \
  || fail "leg A2: SEEK_EVAL_PROVIDER_ARGS must be exported empty on deepseek fallback: $blk"

# 腿 B：opencode 车道，仅 provider+key —— argv 只有 -provider opencode；
#       凭证导出为 OPENCODE_API_KEY；计量 key 被擦；ARGS 契约变量导出。
s=$(snap)
SEEK_EVAL_PROVIDER=opencode SEEK_EVAL_API_KEY=fake-lane-key \
  DEEPSEEK_API_KEY="$CANARY" SEEK_EVAL_RESULTS_DIR="$tmp/rb" \
  bash eval/run.sh "$CASE1" "$fake" > "$tmp/legB.out" 2> "$tmp/legB.err" \
  || fail "leg B (opencode) run.sh exited non-zero"
blk=$(slice "$s")
grep -q 'argv:.*-provider opencode' <<<"$blk" || fail "leg B: argv missing '-provider opencode': $blk"
case "$blk" in
  *"-model"*|*"-base-url"*) fail "leg B: unexpected -model/-base-url with knobs unset: $blk" ;;
esac
grep -q 'env:OPENCODE_API_KEY=fake-lane-key' <<<"$blk" || fail "leg B: OPENCODE_API_KEY not exported: $blk"
grep -q 'env:DEEPSEEK_API_KEY=<UNSET>' <<<"$blk" || fail "leg B: metered key not scrubbed: $blk"
grep -q 'env:SEEK_EVAL_PROVIDER_ARGS=-provider opencode' <<<"$blk" \
  || fail "leg B: SEEK_EVAL_PROVIDER_ARGS contract var not exported: $blk"

# 腿 C：opencode + model + base_url —— 三个 flag 全进 argv；
#       OPENCODE_BASE_URL 同步导出（config preset 劫持防线）。
s=$(snap)
SEEK_EVAL_PROVIDER=opencode SEEK_EVAL_MODEL=custom-model \
  SEEK_EVAL_BASE_URL=http://127.0.0.1:1/override/chat/completions \
  SEEK_EVAL_RESULTS_DIR="$tmp/rc" \
  bash eval/run.sh "$CASE1" "$fake" > "$tmp/legC.out" 2> "$tmp/legC.err" \
  || fail "leg C (opencode+knobs) run.sh exited non-zero"
blk=$(slice "$s")
grep -q 'argv:.*-provider opencode -model custom-model -base-url http://127.0.0.1:1/override/chat/completions' <<<"$blk" \
  || fail "leg C: argv not carrying all three provider flags: $blk"
grep -q 'env:OPENCODE_BASE_URL=http://127.0.0.1:1/override/chat/completions' <<<"$blk" \
  || fail "leg C: OPENCODE_BASE_URL not exported: $blk"

# 腿 D：compatible 车道 —— 凭证导出为 OPENAI_API_KEY（不是 OPENCODE）。
s=$(snap)
SEEK_EVAL_PROVIDER=compatible SEEK_EVAL_MODEL=fake-model-x \
  SEEK_EVAL_BASE_URL=http://127.0.0.1:1/compat/chat/completions \
  SEEK_EVAL_API_KEY=fake-compat-key SEEK_EVAL_RESULTS_DIR="$tmp/rd" \
  bash eval/run.sh "$CASE1" "$fake" > "$tmp/legD.out" 2> "$tmp/legD.err" \
  || fail "leg D (compatible) run.sh exited non-zero"
blk=$(slice "$s")
grep -q 'argv:.*-provider compatible -model fake-model-x' <<<"$blk" || fail "leg D: argv wrong: $blk"
grep -q 'env:OPENAI_API_KEY=fake-compat-key' <<<"$blk" || fail "leg D: OPENAI_API_KEY not exported: $blk"
grep -q 'env:OPENCODE_API_KEY=<UNSET>' <<<"$blk" || fail "leg D: wrong lane env var exported: $blk"

# 腿 D2：opendesign 车道（c_bf4q4x，订阅额度兜底车道）—— argv 带
#        -provider opendesign；凭证导出为 OPENDESIGN_API_KEY、端点覆写
#        导出为 OPENDESIGN_BASE_URL（不是 OPENCODE_*）；计量 key 被擦；
#        裁判缺省换成该车道菜单内的 kimi-k2.7-code（kimi-k3.1-pro 不在
#        OpenDesign 菜单）。
s=$(snap)
env -u SEEK_EVAL_JUDGE_MODEL \
  SEEK_EVAL_PROVIDER=opendesign SEEK_EVAL_API_KEY=fake-od-key \
  SEEK_EVAL_BASE_URL=http://127.0.0.1:1/od/chat/completions \
  DEEPSEEK_API_KEY="$CANARY" SEEK_EVAL_RESULTS_DIR="$tmp/rd2" \
  bash eval/run.sh "$CASE1" "$fake" > "$tmp/legD2.out" 2> "$tmp/legD2.err" \
  || fail "leg D2 (opendesign) run.sh exited non-zero"
blk=$(slice "$s")
grep -q 'argv:.*-provider opendesign -base-url http://127.0.0.1:1/od/chat/completions' <<<"$blk" \
  || fail "leg D2: argv wrong: $blk"
grep -q 'env:OPENDESIGN_API_KEY=fake-od-key' <<<"$blk" || fail "leg D2: OPENDESIGN_API_KEY not exported: $blk"
grep -q 'env:OPENDESIGN_BASE_URL=http://127.0.0.1:1/od/chat/completions' <<<"$blk" \
  || fail "leg D2: OPENDESIGN_BASE_URL not exported: $blk"
grep -q 'env:OPENCODE_API_KEY=<UNSET>' <<<"$blk" || fail "leg D2: opencode credential leaked into opendesign lane: $blk"
grep -q 'env:OPENCODE_BASE_URL=<UNSET>' <<<"$blk" || fail "leg D2: opencode endpoint override leaked: $blk"
grep -q 'env:DEEPSEEK_API_KEY=<UNSET>' <<<"$blk" || fail "leg D2: metered key not scrubbed: $blk"
grep -q 'env:SEEK_EVAL_JUDGE_MODEL=kimi-k2.7-code' <<<"$blk" \
  || fail "leg D2: opendesign judge default must be kimi-k2.7-code: $blk"
# 反证：opencode 缺省裁判不受影响。
s=$(snap)
env -u SEEK_EVAL_JUDGE_MODEL SEEK_EVAL_PROVIDER=opencode SEEK_EVAL_RESULTS_DIR="$tmp/rd3" \
  bash eval/run.sh "$CASE1" "$fake" > "$tmp/legD3.out" 2> "$tmp/legD3.err" \
  || fail "leg D3 (opencode judge default) run.sh exited non-zero"
grep -q 'env:SEEK_EVAL_JUDGE_MODEL=kimi-k3.1-pro' <<<"$(slice "$s")" \
  || fail "leg D3: opencode judge default must stay kimi-k3.1-pro"

# ---- ④ 形状校验（exit 2 + 说明；在用例执行前就拒）----------------------
out=$(SEEK_EVAL_PROVIDER=compatible SEEK_EVAL_MODEL=m SEEK_EVAL_RESULTS_DIR="$tmp/re" \
  bash eval/run.sh "$CASE1" "$fake" 2>&1); rc=$?
[ "$rc" -eq 2 ] || fail "shape check: compatible w/o BASE_URL must exit 2, got $rc"
grep -q "SEEK_EVAL_BASE_URL" <<<"$out" || fail "shape check: error must name the missing knob: $out"
out=$(SEEK_EVAL_PROVIDER=nosuch SEEK_EVAL_RESULTS_DIR="$tmp/re" \
  bash eval/run.sh "$CASE1" "$fake" 2>&1); rc=$?
[ "$rc" -eq 2 ] || fail "shape check: unknown provider must exit 2, got $rc"
grep -q "unknown SEEK_EVAL_PROVIDER" <<<"$out" || fail "shape check: error must name the bad provider: $out"

# ---- ③ runner 转发契约（假二进制）--------------------------------------
# 车道开：runner 看到 ARGS 契约变量 + 车道凭证、看不到计量 key；
# 转发后的 argv 带 -provider。
s=$(snap)
SEEK_EVAL_PROVIDER=opencode SEEK_EVAL_API_KEY=fake-lane-key \
  DEEPSEEK_API_KEY="$CANARY" SEEK_EVAL_RESULTS_DIR="$tmp/rh" \
  bash eval/run.sh "$CASE2" "$fake" > "$tmp/legH.out" 2> "$tmp/legH.err" \
  || fail "runner leg (lane on) run.sh exited non-zero"
blk=$(slice "$s")
grep -q 'rargs:-provider opencode' <<<"$blk" || fail "runner leg: SEEK_EVAL_PROVIDER_ARGS not visible to runner: $blk"
grep -q 'renv:OPENCODE_API_KEY=fake-lane-key' <<<"$blk" || fail "runner leg: lane credential not visible to runner: $blk"
grep -q 'renv:DEEPSEEK_API_KEY=<RUNNER-UNSET>' <<<"$blk" || fail "runner leg: metered key visible to runner: $blk"
grep -q 'argv:.*-provider opencode' <<<"$blk" || fail "runner leg: forwarded invocation missing -provider: $blk"
# deepseek 回退腿：ARGS 为空串（run.sh 显式传，非未设）、argv 不带
# -provider、计量 key 对 runner 可见（deepseek 车道不擦——擦除只守
# 订阅/兼容车道，计量车道本身就是它的凭证车道）。
s=$(snap)
SEEK_EVAL_PROVIDER=deepseek DEEPSEEK_API_KEY="$CANARY" \
  SEEK_EVAL_RESULTS_DIR="$tmp/ri" \
  bash eval/run.sh "$CASE2" "$fake" > "$tmp/legI.out" 2> "$tmp/legI.err" \
  || fail "runner leg (deepseek fallback) run.sh exited non-zero"
blk=$(slice "$s")
grep -q 'rargs:$' <<<"$blk" || fail "runner leg (deepseek): SEEK_EVAL_PROVIDER_ARGS should be empty string: $blk"
case "$blk" in
  *"-provider"*) fail "runner leg (deepseek): argv carries -provider: $blk" ;;
esac
grep -q "renv:DEEPSEEK_API_KEY=$CANARY" <<<"$blk" \
  || fail "runner leg (deepseek): metered key must be visible on the metered lane: $blk"

# ---- ③b 隔离 HOME 的凭据播种（lane-auth-seed.sh）------------------------
# 场景：某 runner 覆写了 SEEK_HOME（独立 HOME），凭据必须从 run.sh 的
# 沙盒 $SEEK_HOME 播种过去——绝不从真 HOME 读 ~/.seek/opencode-auth.json
# （Token rule: single-use refresh token）。
seed_home="$tmp/seed-sandbox-home"
mkdir -p "$seed_home" "$tmp/real-home-canary/.seek"
printf '{"providers":{"opendesign":{"api_key":"sandbox-od-key"}}}\n' > "$seed_home/config.json"
printf '{"access_token":"sandbox-st","refresh_token":"sandbox-rt","org_id":"sandbox-org","expires_at":"2099-01-01T00:00:00Z"}\n' > "$seed_home/opencode-auth.json"
chmod 600 "$seed_home/opencode-auth.json"
printf '{"access_token":"REAL-HOME-CANARY","refresh_token":"REAL-HOME-RT","org_id":"real-org"}\n' > "$tmp/real-home-canary/.seek/opencode-auth.json"
printf '{"providers":{"opendesign":{"api_key":"REAL-CONFIG-CANARY"}}}\n' > "$tmp/real-home-canary/.seek/config.json"

# 腿 J：opencode 车道 + 无 OPENCODE_API_KEY → config.json 与 opencode-auth.json
#       都播种自沙盒；0600；真 HOME 金丝雀不得出现。
s=$(snap)
env -u OPENCODE_API_KEY \
  SEEK_HOME="$seed_home" HOME="$tmp/real-home-canary" \
  SEEK_EVAL_PROVIDER=opencode SEEK_EVAL_RESULTS_DIR="$tmp/rj" SEED_OUT="$tmp/seed-j" \
  bash eval/run.sh "$CASE3" "$fake" > "$tmp/legJ.out" 2> "$tmp/legJ.err" \
  || fail "seed leg J (opencode) run.sh exited non-zero"
blk=$(slice "$s")
grep -q 'seed:config={"providers":{"opendesign":{"api_key":"sandbox-od-key"}}}' <<<"$blk" \
  || fail "seed leg J: config.json not seeded from sandbox SEEK_HOME: $blk"
grep -q 'seed:auth_present=yes' <<<"$blk" || fail "seed leg J: opencode-auth.json not seeded: $blk"
grep -q 'seed:auth_mode=600' <<<"$blk" || fail "seed leg J: seeded opencode-auth.json mode != 600: $blk"
grep -q 'sandbox-st' <<<"$blk" || fail "seed leg J: seeded auth is not the sandbox copy: $blk"
grep -q 'REAL-HOME-CANARY' <<<"$blk" && fail "seed leg J: real ~/.seek/opencode-auth.json canary leaked into the seed"
grep -q 'REAL-CONFIG-CANARY' <<<"$blk" && fail "seed leg J: real ~/.seek/config.json canary leaked into the seed"

# 腿 K：同一 opencode 车道但设了 OPENCODE_API_KEY → 不播种 auth 文件（env key
#       永远压过存储登录），config 照常播种。
s=$(snap)
SEEK_HOME="$seed_home" HOME="$tmp/real-home-canary" \
  OPENCODE_API_KEY=env-key-wins \
  SEEK_EVAL_PROVIDER=opencode SEEK_EVAL_RESULTS_DIR="$tmp/rk" SEED_OUT="$tmp/seed-k" \
  bash eval/run.sh "$CASE3" "$fake" > "$tmp/legK.out" 2> "$tmp/legK.err" \
  || fail "seed leg K (opencode + env key) run.sh exited non-zero"
blk=$(slice "$s")
grep -q 'seed:auth_present=no' <<<"$blk" \
  || fail "seed leg K: auth file seeded although OPENCODE_API_KEY is set: $blk"
grep -q 'sandbox-od-key' <<<"$blk" || fail "seed leg K: config.json still expected from sandbox: $blk"

# 腿 L：deepseek 车道 → 不播种 opencode-auth.json（它不是该车道凭证），
#       config 照常播种。
s=$(snap)
SEEK_HOME="$seed_home" HOME="$tmp/real-home-canary" \
  SEEK_EVAL_PROVIDER=deepseek DEEPSEEK_API_KEY="$CANARY" \
  SEEK_EVAL_RESULTS_DIR="$tmp/rl" SEED_OUT="$tmp/seed-l" \
  bash eval/run.sh "$CASE3" "$fake" > "$tmp/legL.out" 2> "$tmp/legL.err" \
  || fail "seed leg L (deepseek) run.sh exited non-zero"
blk=$(slice "$s")
grep -q 'seed:auth_present=no' <<<"$blk" \
  || fail "seed leg L: opencode-auth.json seeded on the deepseek lane: $blk"
grep -q 'sandbox-od-key' <<<"$blk" || fail "seed leg L: config.json not seeded on deepseek lane: $blk"

# 腿 M：沙盒里根本没有 auth 文件（fake-key 车道）→ 安静 no-op，不报错。
seed_empty="$tmp/seed-empty-home"
mkdir -p "$seed_empty"
s=$(snap)
SEEK_HOME="$seed_empty" HOME="$tmp/real-home-canary" \
  SEEK_EVAL_PROVIDER=opencode SEEK_EVAL_RESULTS_DIR="$tmp/rm" SEED_OUT="$tmp/seed-m" \
  bash eval/run.sh "$CASE3" "$fake" > "$tmp/legM.out" 2> "$tmp/legM.err" \
  || fail "seed leg M (no source auth) run.sh exited non-zero"
blk=$(slice "$s")
grep -q 'seed:auth_present=no' <<<"$blk" \
  || fail "seed leg M: auth file appeared although sandbox has none (fake-key lane): $blk"
grep -q 'seed:config=<absent>' <<<"$blk" \
  || fail "seed leg M: config.json appeared although sandbox has none: $blk"

# ---- ② 请求目标切换 + 计量 key 零引用（真二进制 × 假端点）---------------
go build -o "$tmp/seek-real" ./cmd/seek \
  || { echo "eval-provider selftest: go build failed" >&2; exit 2; }

PORT=$((20000 + RANDOM % 20000))
server_log="$tmp/server.log"
: > "$server_log"
PORT="$PORT" LOG="$server_log" python3 eval/tools/fake_openai_compat.py \
  > "$tmp/server.out" 2> "$tmp/server.err" &
server_pid=$!
up=0
for _ in 1 2 3 4 5 6 7 8 9 10; do
  code=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/" || true)
  [ "$code" = "501" ] && { up=1; break; }   # GET 未实现=服务器已在线（GET 不进请求日志）
  sleep 0.3
done
[ "$up" = "1" ] || { echo "eval-provider selftest: fake endpoint did not come up on :$PORT" >&2; cat "$tmp/server.err" >&2; exit 2; }
fake_url="http://127.0.0.1:$PORT/v1/chat/completions"

# 临时 SEEK_HOME：config 侧再埋一只计量 key 金丝雀 + opencode preset
# 劫持端点（端口 9 上，打到即败）——env 侧金丝雀在腿环境里埋。
home_dir="$tmp/seekhome"
mkdir -p "$home_dir"
cat > "$home_dir/config.json" <<'CFG'
{
  "providers": {
    "deepseek": {"api_key": "config-side-metered-canary"},
    "opencode": {"base_url": "http://127.0.0.1:9/preset-hijack/chat/completions"},
    "opendesign": {"base_url": "http://127.0.0.1:9/preset-hijack/chat/completions"}
  }
}
CFG

# 腿 F：compatible 车道全旋钮 —— 请求打到假端点、Bearer 是车道假 key、
#       model 上线、两处金丝雀零泄漏、结果行 PASS 且终答来自假端点。
SEEK_HOME="$home_dir" \
SEEK_EVAL_PROVIDER=compatible \
SEEK_EVAL_BASE_URL="$fake_url" \
SEEK_EVAL_MODEL=fake-model-x \
SEEK_EVAL_API_KEY=fake-lane-key \
DEEPSEEK_API_KEY="$CANARY" \
SEEK_EVAL_RESULTS_DIR="$tmp/rf" \
  bash eval/run.sh "$CASE1" "$tmp/seek-real" > "$tmp/legF.out" 2> "$tmp/legF.err" \
  || fail "leg F (real compatible) run.sh exited non-zero"
row=$(jq -c 'select(.case=="'"$CASE1"'")' "$tmp/rf/"*.jsonl 2>/dev/null | tail -1)
[ "$(jq -r '.pass' <<<"$row")" = "true" ] || fail "leg F: case row not PASS: $row"
jq -e '.final_text | contains("LANE OK")' <<<"$row" > /dev/null \
  || fail "leg F: final_text lacks fake-endpoint answer (stream not consumed): $row"
[ "$(wc -l < "$server_log" | tr -d ' ')" -ge 1 ] || fail "leg F: fake endpoint saw no POST"
f_rec=$(tail -1 "$server_log")
jq -e '.path == "/v1/chat/completions"' <<<"$f_rec" > /dev/null || fail "leg F: request path wrong: $f_rec"
jq -e '.auth == "Bearer fake-lane-key"' <<<"$f_rec" > /dev/null || fail "leg F: auth not the lane key: $f_rec"
jq -e '.model == "fake-model-x"' <<<"$f_rec" > /dev/null || fail "leg F: model knob not on the wire: $f_rec"
grep -q canary "$server_log" && fail "leg F: metered-key canary reached the endpoint"

# 腿 G：opencode 车道不传 -model —— 线上缺省即 deepseek-v4.1-flash；
#        config preset 劫持被 OPENCODE_BASE_URL 导出压过（请求仍到假端点）。
SEEK_HOME="$home_dir" \
SEEK_OPENCODE_CATALOG=0 \
SEEK_EVAL_PROVIDER=opencode \
SEEK_EVAL_BASE_URL="$fake_url" \
SEEK_EVAL_API_KEY=fake-key-2 \
DEEPSEEK_API_KEY="$CANARY" \
SEEK_EVAL_RESULTS_DIR="$tmp/rg" \
  bash eval/run.sh "$CASE1" "$tmp/seek-real" > "$tmp/legG.out" 2> "$tmp/legG.err" \
  || fail "leg G (real opencode) run.sh exited non-zero"
row=$(jq -c 'select(.case=="'"$CASE1"'")' "$tmp/rg/"*.jsonl 2>/dev/null | tail -1)
[ "$(jq -r '.pass' <<<"$row")" = "true" ] || fail "leg G: case row not PASS: $row"
g_rec=$(tail -1 "$server_log")
jq -e '.path == "/v1/chat/completions"' <<<"$g_rec" > /dev/null \
  || fail "leg G: request did not reach the fake endpoint (config preset hijack won?): $g_rec"
jq -e '.auth == "Bearer fake-key-2"' <<<"$g_rec" > /dev/null || fail "leg G: auth not the lane key: $g_rec"
jq -e '.model == "deepseek-v4.1-flash"' <<<"$g_rec" > /dev/null \
  || fail "leg G: opencode lane default model on the wire must be deepseek-v4.1-flash: $g_rec"
grep -q canary "$server_log" && fail "leg G: metered-key canary reached the endpoint"
grep -q "preset-hijack" "$server_log" && fail "leg G: preset hijack endpoint leaked into a request"

# 腿 G2：缺省车道（PROVIDER 不设，人拍缺省=opencode）+ 旁路旋钮指假端点
#        ——证明「四旋钮全不设的缺省车道」在真二进制真调用下同样切走：
#        请求到假端点、Bearer 是车道假 key、线上 model 是车道缺省
#        deepseek-v4.1-flash（无 -model flag）、计量金丝雀零泄漏。
s2=$(grep -c '' "$server_log")
env -u SEEK_EVAL_PROVIDER \
  SEEK_HOME="$home_dir" \
  SEEK_OPENCODE_CATALOG=0 \
  SEEK_EVAL_BASE_URL="$fake_url" \
  SEEK_EVAL_API_KEY=fake-key-3 \
  DEEPSEEK_API_KEY="$CANARY" \
  SEEK_EVAL_RESULTS_DIR="$tmp/rg2" \
  bash eval/run.sh "$CASE1" "$tmp/seek-real" > "$tmp/legG2.out" 2> "$tmp/legG2.err" \
  || fail "leg G2 (real default lane) run.sh exited non-zero"
row=$(jq -c 'select(.case=="'"$CASE1"'")' "$tmp/rg2/"*.jsonl 2>/dev/null | tail -1)
[ "$(jq -r '.pass' <<<"$row")" = "true" ] || fail "leg G2: case row not PASS: $row"
g2_rec=$(tail -1 "$server_log")
jq -e '.path == "/v1/chat/completions"' <<<"$g2_rec" > /dev/null \
  || fail "leg G2: default-lane request did not reach the fake endpoint: $g2_rec"
jq -e '.auth == "Bearer fake-key-3"' <<<"$g2_rec" > /dev/null || fail "leg G2: auth not the lane key: $g2_rec"
jq -e '.model == "deepseek-v4.1-flash"' <<<"$g2_rec" > /dev/null \
  || fail "leg G2: default-lane model on the wire must be deepseek-v4.1-flash: $g2_rec"
tail -n +"$((s2 + 1))" "$server_log" | grep -q canary \
  && fail "leg G2: metered-key canary reached the endpoint"
tail -n +"$((s2 + 1))" "$server_log" | grep -q "preset-hijack" \
  && fail "leg G2: preset hijack endpoint leaked into a request"

# 腿 G3：opendesign 车道不传 -model（c_bf4q4x）—— 线上缺省即
#        deepseek-v4.1-flash（与 opencode 缺省同一 wire id，两条订阅车道
#        的消融行可比）；config preset 劫持被 OPENDESIGN_BASE_URL 导出压过；
#        Bearer 是车道假 key；计量金丝雀零泄漏。
s3=$(grep -c '' "$server_log")
SEEK_HOME="$home_dir" \
SEEK_OPENCODE_CATALOG=0 \
SEEK_EVAL_PROVIDER=opendesign \
SEEK_EVAL_BASE_URL="$fake_url" \
SEEK_EVAL_API_KEY=fake-od-key-2 \
DEEPSEEK_API_KEY="$CANARY" \
SEEK_EVAL_RESULTS_DIR="$tmp/rg3" \
  bash eval/run.sh "$CASE1" "$tmp/seek-real" > "$tmp/legG3.out" 2> "$tmp/legG3.err" \
  || fail "leg G3 (real opendesign) run.sh exited non-zero"
row=$(jq -c 'select(.case=="'"$CASE1"'")' "$tmp/rg3/"*.jsonl 2>/dev/null | tail -1)
[ "$(jq -r '.pass' <<<"$row")" = "true" ] || fail "leg G3: case row not PASS: $row"
g3_rec=$(tail -1 "$server_log")
jq -e '.path == "/v1/chat/completions"' <<<"$g3_rec" > /dev/null \
  || fail "leg G3: opendesign request did not reach the fake endpoint (preset hijack won?): $g3_rec"
jq -e '.auth == "Bearer fake-od-key-2"' <<<"$g3_rec" > /dev/null || fail "leg G3: auth not the lane key: $g3_rec"
jq -e '.model == "deepseek-v4.1-flash"' <<<"$g3_rec" > /dev/null \
  || fail "leg G3: opendesign lane default model on the wire must be deepseek-v4.1-flash: $g3_rec"
tail -n +"$((s3 + 1))" "$server_log" | grep -q canary \
  && fail "leg G3: metered-key canary reached the endpoint"
tail -n +"$((s3 + 1))" "$server_log" | grep -q "preset-hijack" \
  && fail "leg G3: preset hijack endpoint leaked into a request"

# ---- 全程零污染：eval/results/ 清单跑前跑后逐字节相等 --------------------
results_after=$(find eval/results 2>/dev/null | sort)
[ "$results_before" = "$results_after" ] \
  || fail "eval/results inventory changed (provider-lane test must never write trend data)"

if [ "$fails" -eq 0 ]; then
  echo "eval-provider selftest: PASS (default opencode + explicit deepseek-fallback paths + opendesign lane + knob→argv/env mapping + fake-endpoint request-target/credential proofs + runner contract + shape checks)"
  exit 0
fi
echo "eval-provider selftest: FAIL (${fails} assertion(s))" >&2
exit 1
