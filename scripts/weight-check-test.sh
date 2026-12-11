#!/bin/bash
# weight-check-test.sh — `scripts/weight.sh --check <area>` 合并闸形态自测（c_lfqdk3）。
#
# 为什么：weight.sh 裸跑是只报不红的体重秤，docs/pitfalls 超预算只打一行
# SLIM 建议、exit 0；c_fwukll / c_pqagvp 就这样把它推过预算线没人发现。
# --check 复用同一套 doc_size / budget_of（测量与预算都单一真源），超即 rc=1。
#
# 全部在 mktemp 沙盒夹具里跑（WEIGHT_ROOT / WEIGHT_BUDGET / WEIGHT_OUT），
# 不碰真 docs。覆盖：达标 rc=0 / 恰踩界 rc=0 / 超 1 字节 rc=1 且打出超额 /
# absorbed/ 不计重 / 预算键缺失、预算行畸形、预算文件缺失、区域为空 → rc=2
# 且有明确信息 / --check 零副作用（不写 out/）/ 裸跑仍只报不红（rc=0 + SLIM）。
# macOS bash 3.2 兼容。
set -u
W="$(cd "$(dirname "$0")" && pwd)/weight.sh"
SB=$(mktemp -d) || exit 2
trap 'rm -rf "$SB"' EXIT
fails=0
fail() { echo "weight-check-test: FAIL: $1" >&2; fails=$((fails+1)); }
bytes() { mkdir -p "$(dirname "$2")"; head -c "$1" /dev/zero | tr '\0' x > "$2"; }
budget() { printf '{\n  "_note": "fixture",\n  "docs/pitfalls": {"budget_bytes": %s, "why": "fixture"}\n}\n' "$1" > "$SB/budget.json"; }
run() { out=$(WEIGHT_ROOT="$SB/root" WEIGHT_BUDGET="$SB/budget.json" WEIGHT_OUT="$SB/out" bash "$W" "$@" 2>&1); rc=$?; }
expect() { # <leg> <want-rc> <want-substring>
  [ "$rc" -eq "$2" ] || fail "$1: rc=$rc want $2 (out: $out)"
  case "$out" in *"$3"*) ;; *) fail "$1: output lacks [$3] (out: $out)" ;; esac
}

# 夹具：live 200B（README 80 + 分区条目 120），absorbed/ 5000B（不得计入）
bytes 80 "$SB/root/docs/pitfalls/README.md"
bytes 120 "$SB/root/docs/pitfalls/go/entry.md"
bytes 5000 "$SB/root/docs/pitfalls/absorbed/old.md"

budget 300; run --check docs/pitfalls
expect "within" 0 "within budget (actual 200B / budget 300B, headroom 100B)"
budget 200; run --check docs/pitfalls
expect "exact-boundary" 0 "within budget (actual 200B / budget 200B"
budget 199; run --check docs/pitfalls
expect "over-by-1" 1 "OVER budget by 1B (actual 200B / budget 199B)"
budget 150; run --check docs/pitfalls
expect "over" 1 "OVER budget by 50B"
# absorbed/ 的 5000B 若被计入，上面 within/boundary 两腿必红；此处再直接钉读数
budget 6000; run --check docs/pitfalls
expect "absorbed-excluded" 0 "actual 200B"

printf '{\n  "docs/book": {"budget_bytes": 10}\n}\n' > "$SB/budget.json"; run --check docs/pitfalls
expect "key-missing" 2 "no parseable \"docs/pitfalls\""
printf '{\n  "docs/pitfalls": {"budget_bytes": "533500"}\n}\n' > "$SB/budget.json"; run --check docs/pitfalls
expect "malformed-quoted" 2 "key missing or malformed"
printf 'not json at all {{{\n' > "$SB/budget.json"; run --check docs/pitfalls
expect "malformed-garbage" 2 "key missing or malformed"
rm -f "$SB/budget.json"; run --check docs/pitfalls
expect "budget-file-missing" 2 "budget file not found"
budget 300; run --check
expect "no-area" 2 "usage:"
mv "$SB/root/docs/pitfalls" "$SB/root/docs/renamed"; run --check docs/pitfalls
expect "area-empty" 2 "measured 0 bytes"
mv "$SB/root/docs/renamed" "$SB/root/docs/pitfalls"

[ -e "$SB/out" ] && fail "side-effect: --check created $SB/out"

# 裸跑仍是只报不红：超预算 rc=0 + SLIM 建议（且照常写趋势行）
budget 150; run
expect "report-only" 0 "SLIM 建议: docs/pitfalls 超预算 50B"

if [ "$fails" -gt 0 ]; then
  echo "weight-check-test: $fails failure(s)" >&2
  exit 1
fi
echo "weight-check-test: all legs passed"
