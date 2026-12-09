#!/bin/bash
# eval-norun-floor-test.sh — eval/run.sh 的「无运行」下限自测（裸跑即自测）。
#
# 为什么存在：多数用例的 expect.json 只有上界（max_*），run.sh 直接调用
# seek 却一个 agent_end 都没拿到时（启动即退——如 -tools 点了未挂载的
# 工具名；或首轮前 provider/额度失败），所有上界都满足 → 记成 0 token 的
# PASS，把消融成本比静默拉低（2026-12-09 OpenDesign 车道瘦身臂冒烟实撞）。
#
#   ① 直调路径 + 只有上界 + 假二进制出「无 agent_end」流 → FAIL，且
#      failures 点名 "agent_ends: no run"；
#   ② 同一用例、好流 → PASS（下限不误伤正常运行）；
#   ③ runner 用例、只有上界、流里无 agent_end → PASS（runner 豁免：
#      serve-web-stream / plan-e2e 这类合法地不产 agent_end，自绑界）。
#
# macOS bash 3.2 兼容：无 mapfile / 关联数组。
set -u
cd "$(dirname "$0")/.." || exit 2

fails=0
fail() { echo "eval-norun-floor selftest: FAIL: $1" >&2; fails=$((fails+1)); }

command -v jq >/dev/null 2>&1 || { echo "eval-norun-floor selftest: jq required" >&2; exit 2; }

tmp=$(mktemp -d "${TMPDIR:-/tmp}/eval-norun-selftest.XXXXXX")
tmp=$(cd "$tmp" && pwd) || exit 2
trap 'rm -rf "$tmp"' EXIT

sb="$tmp/sandbox"
mkdir -p "$sb/eval/cases/zdirect" "$sb/eval/cases/zrunner"
cp eval/run.sh "$sb/eval/run.sh"
for c in zdirect zrunner; do
  printf 'what is the answer?\n' > "$sb/eval/cases/$c/prompt.txt"
  printf '{"max_turns":3,"max_read_calls":3}\n' > "$sb/eval/cases/$c/expect.json"
done
# runner 只把假二进制的流原样转出（MODE 决定有无 agent_end）。
cat > "$sb/eval/cases/zrunner/runner.sh" <<'EOF'
"$SEEK_EVAL_BINARY" -p x
EOF

fake="$tmp/fake-seek"
cat > "$fake" <<'OUTER'
#!/bin/bash
if [ "${1:-}" = "-version" ]; then echo "v9.9.9 · norunbeef"; exit 0; fi
if [ "$MODE" = good ]; then
  cat <<'EOF'
{"type":"text_delta","delta":"42","reasoning":false}
{"type":"turn_end"}
{"type":"agent_end","prompt_tokens":900,"completion_tokens":40,"cache_hit_tokens":300}
EOF
else
  echo "-tools: unknown tool(s): agent" >&2
  exit 2
fi
OUTER
chmod +x "$fake"

run_case() { # run_case CASE MODE -> prints the row
  local res="$tmp/res-$1-$2"
  mkdir -p "$res"
  MODE=$2 SEEK_EVAL_JUDGE=0 SEEK_EVAL_PROVIDER=deepseek SEEK_EVAL_RESULTS_DIR="$res" \
    bash "$sb/eval/run.sh" "$1" "$fake" >/dev/null 2>"$tmp/stderr-$1-$2"
  cat "$res"/*.jsonl 2>/dev/null | tail -1
}

row=$(run_case zdirect norun)
[ "$(jq -r '.pass' <<<"$row")" = "false" ] || fail "① direct no-run must FAIL, got row: $row"
jq -e '.failures | any(test("agent_ends: no run"))' <<<"$row" >/dev/null \
  || fail "① failures must name 'agent_ends: no run', got: $(jq -c '.failures' <<<"$row")"

row=$(run_case zdirect good)
[ "$(jq -r '.pass' <<<"$row")" = "true" ] || fail "② direct good run must PASS, got: $(jq -c '.failures' <<<"$row")"

row=$(run_case zrunner norun)
[ "$(jq -r '.pass' <<<"$row")" = "true" ] || fail "③ runner case without agent_end must stay exempt, got: $(jq -c '.failures' <<<"$row")"

if [ "$fails" -ne 0 ]; then
  echo "eval-norun-floor selftest: $fails failure(s)" >&2
  exit 1
fi
echo "eval-norun-floor selftest: PASS (direct no-run → named FAIL; direct good → PASS; runner exempt)"
