#!/bin/bash
# web-gate-test.sh — scripts/web-gate.sh 的 pin 算术自测（卡 c_scmwbi，2026-12-01）
#
# 为什么需要：2026-12-01 之前，抬 pin 的唯一入口是 --update-baseline ——
# 它在「跑它的那个检出」上重测绝对体积、直接写死成新 pin。同一棵树
# （3711608f）实测四个读数：主检出 32040852B / 本 worktree 32050092B /
# 短路径 /tmp 克隆 32036412B / 式样同 CI 的 /private/tmp 布局 32036452B
# —— 13.6KB 的散布全来自「构建目录绝对路径进产物 + 工具链线」，跟代码
# 体积无关。于是 pin 的实际松紧取决于谁在哪个目录跑的那一次，200KB 预算
# 变成了「200KB 减去本次测量偏了多少」。
#
# 修法：抬 pin 只认 delta（--ratchet <+N|-N>），绝对值重测模式退役
# （调用即 rc=2 + 指引）。本自测钉的就是这段算术与它的拒绝面。
#
# 覆盖面（全部确定性、不跑 go build）：
#   ① +N / -N / 裸 N 三种写法都只位移 delta，注释逐字保留；
#   ② 非法参数（空/非数字/小数/前导零/多负号）rc=2 且 pin 不动；
#   ③ 幅度 ≥10MB rc=2（bash 算术会溢出回绕，写进假 pin 比报错更贵）；
#   ④ 棘轮后 pin ≤0 rc=1 且 pin 不动；
#   ⑤ 基线文件缺失 / 首个非注释行不是干净整数 → rc=1，且**不创建**文件
#      （旧 --update-baseline 对空文件会 print "baseline updated" 却一个字节
#      都没写，静默失败）；
#   ⑥ --update-baseline 退役：rc=2、pin 不动、输出点名 --ratchet；
#   ⑦ 多注释 + 数字 + 尾注释的文件重写后除数字行外逐字节不变；
#   ⑧ frontend-src 硬闸（--check-source，WEB_FRONTEND_DIR + WEB_FRONTEND_SRC_BUDGET 夹具）：
#      达标放行 / 恰踩界放行 / 超 1 字节即红 / static/* 计入合计并可撑破红 / 缺 html fail-closed。
#
# 闸体（built vs pin → 超预算即 rc=1）不在这里跑：那需要真编一份
# linux/amd64 二进制，属合并闸/CI 的活（selftest.sh 的 web-gate 排除臂
# 同口径）。本脚本测的是 pin 自己的算术/拒绝面以及 `--check-source` 前端源硬闸（⑧）。
#
# macOS bash 3.2 兼容。
set -u
cd "$(dirname "$0")/.." || exit 2

GATE=scripts/web-gate.sh
[ -f "$GATE" ] || { echo "web-gate-test: 缺 $GATE" >&2; exit 2; }

fails=0
fail() { echo "web-gate-test: FAIL: $1" >&2; fails=$((fails+1)); }

tmp=$(mktemp -d "${TMPDIR:-/tmp}/web-gate-test.XXXXXX") || exit 2
cleanup() { rm -rf "$tmp"; return 0; }
trap cleanup EXIT

# run <基线文件> [args...] → 只吐 rc，输出落 $tmp/out
run() {
  local f=$1
  shift
  WEB_SIZE_BASELINE="$f" bash "$GATE" "$@" >"$tmp/out" 2>&1
}

# pin <文件> → 首个非注释行
pin() { grep -vE '^[[:space:]]*(#|$)' "$1" | head -1 | tr -d '[:space:]'; }

# ---- ① 三种写法只位移 delta，注释逐字保留 ------------------------------
printf '# head\n1000000\n# tail: keep verbatim\n' >"$tmp/b1"
expect=1000000
for spec in "+12345:+12345" "-2345:-2345" "777:+777"; do
  arg=${spec%%:*}
  want=${spec##*:}
  expect=$(( expect + want ))
  run "$tmp/b1" --ratchet "$arg" || { fail "① --ratchet ${arg} 应 rc=0"; continue; }
  got=$(pin "$tmp/b1")
  [ "$got" = "$expect" ] || fail "① --ratchet ${arg} → pin ${got}，期望 ${expect}"
done
# 三轮之后 pin 应为 1000000+12345-2345+777
[ "$(pin "$tmp/b1")" = "$expect" ] || fail "① 累计 pin $(pin "$tmp/b1")，期望 ${expect}"
# 注释原样（末行是数字）
[ "$(sed -n '1p' "$tmp/b1")" = "# head" ] || fail "① 头注释被改写"
[ "$(sed -n '3p' "$tmp/b1")" = "# tail: keep verbatim" ] || fail "① 尾注释被改写"
[ "$(wc -l <"$tmp/b1" | tr -d ' ')" = "3" ] || fail "① 行数变了（注释被吞或数字行被复制）"

# ---- ② 非法参数：rc=2 且 pin 不动 --------------------------------------
for bad in '' 'abc' '-' '1.5' '0009' '007' '-0042' '+0012' '1e6' ' -5'; do
  before=$(pin "$tmp/b1")
  WEB_SIZE_BASELINE="$tmp/b1" bash "$GATE" --ratchet "$bad" >"$tmp/out" 2>&1
  rc=$?
  [ "$rc" = "2" ] || fail "② --ratchet '$bad' 应 rc=2，实 rc=$rc"
  grep -q -- '--ratchet' "$tmp/out" || fail "② --ratchet '$bad' 报错应点名 --ratchet"
  [ "$(pin "$tmp/b1")" = "$before" ] || fail "② --ratchet '$bad' 动了 pin（$before → $(pin "$tmp/b1")）"
done

# ---- ③ 幅度 ≥10MB 拒绝 ------------------------------------------------
for big in 10485760 999999999999999999999; do
  before=$(pin "$tmp/b1")
  WEB_SIZE_BASELINE="$tmp/b1" bash "$GATE" --ratchet "$big" >"$tmp/out" 2>&1
  rc=$?
  [ "$rc" = "2" ] || fail "③ --ratchet $big 应 rc=2，实 rc=$rc"
  [ "$(pin "$tmp/b1")" = "$before" ] || fail "③ --ratchet $big 动了 pin"
done
# 边界内（10MB-1）仍放行 —— 证明判据是 ≥ 而非 ≥0 的伪规则
printf '1000000\n' >"$tmp/b2"
WEB_SIZE_BASELINE="$tmp/b2" bash "$GATE" --ratchet 10485759 >"$tmp/out" 2>&1
[ $? = "0" ] || fail "③ 10MB-1 应放行（判据是 ≥10MB 才拒）"

# ---- ④ 棘轮后 pin ≤0 拒绝 --------------------------------------------
printf '100\n' >"$tmp/b3"
WEB_SIZE_BASELINE="$tmp/b3" bash "$GATE" --ratchet -100 >"$tmp/out" 2>&1
rc=$?
[ "$rc" = "1" ] || fail "④ 归零棘轮应 rc=1，实 rc=$rc"
[ "$(pin "$tmp/b3")" = "100" ] || fail "④ 归零棘轮动了 pin"
WEB_SIZE_BASELINE="$tmp/b3" bash "$GATE" --ratchet -101 >"$tmp/out" 2>&1
[ $? = "1" ] || fail "④ 负数棘轮应 rc=1"

# ---- ⑤ 坏文件：缺失不创建、非整数拒绝 ---------------------------------
rm -f "$tmp/b-missing"
WEB_SIZE_BASELINE="$tmp/b-missing" bash "$GATE" --ratchet +1 >"$tmp/out" 2>&1
[ $? = "1" ] || fail "⑤ 基線文件缺失应 rc=1"
[ -e "$tmp/b-missing" ] && fail "⑤ 基線文件缺失时不该创建它（--ratchet 只调整已有 pin）"
for badpin in 'nope' '0123' ''; do
  printf '%s\n' "$badpin" >"$tmp/b-bad"
  WEB_SIZE_BASELINE="$tmp/b-bad" bash "$GATE" --ratchet +1 >"$tmp/out" 2>&1
  [ $? = "1" ] || fail "⑤ 坏 pin '$badpin' 应 rc=1"
  [ "$(cat "$tmp/b-bad")" = "$badpin" ] || fail "⑤ 坏 pin '$badpin' 被改写成 '$(cat "$tmp/b-bad")'"
done
# 只有注释 = 没有 pin
printf '# only comments\n' >"$tmp/b-comments"
WEB_SIZE_BASELINE="$tmp/b-comments" bash "$GATE" --ratchet +1 >"$tmp/out" 2>&1
[ $? = "1" ] || fail "⑤ 只有注释的基線文件应 rc=1"
[ "$(cat "$tmp/b-comments")" = "# only comments" ] || fail "⑤ 只有注释的基線文件被改写"

# ---- ⑥ --update-baseline 退役 ----------------------------------------
printf '1000000\n' >"$tmp/b4"
WEB_SIZE_BASELINE="$tmp/b4" bash "$GATE" --update-baseline >"$tmp/out" 2>&1
rc=$?
[ "$rc" = "2" ] || fail "⑥ --update-baseline 应 rc=2（已退役），实 rc=$rc"
grep -q -- '--ratchet' "$tmp/out" || fail "⑥ 退役报错应点名 --ratchet"
[ "$(pin "$tmp/b4")" = "1000000" ] || fail "⑥ --update-baseline 仍改了 pin"

# ---- ⑦ 多注释文件重写后逐字节不变（除数字行） -------------------------
cat >"$tmp/b5" <<'EOF'
# line one
# line two

1000000

# after the number
EOF
cp "$tmp/b5" "$tmp/b5.want"
sed -i.bak 's/^1000000$/1000500/' "$tmp/b5.want" && rm -f "$tmp/b5.want.bak"
WEB_SIZE_BASELINE="$tmp/b5" bash "$GATE" --ratchet +500 >"$tmp/out" 2>&1
[ $? = "0" ] || fail "⑦ 多注释文件棘轮应 rc=0"
diff -u "$tmp/b5.want" "$tmp/b5" >"$tmp/d" 2>&1 || { fail "⑦ 多注释文件重写不符预期"; sed 's/^/    /' "$tmp/d" >&2; }

# ---- ⑧ frontend-src 硬闸（--check-source，WEB_FRONTEND_DIR 夹具） -------
mkdir -p "$tmp/fe/static"
printf '1234567890' >"$tmp/fe/webfrontend.html"       # 10B
printf '12345' >"$tmp/fe/static/markdown.js"          # 5B  => total 15B

# 低于上限 → rc=0，输出点名 frontend-src
WEB_FRONTEND_DIR="$tmp/fe" WEB_FRONTEND_SRC_BUDGET=20 bash "$GATE" --check-source >"$tmp/out" 2>&1
[ $? = "0" ] || fail "⑧ 低于上限应 rc=0（$(cat "$tmp/out")）"
grep -q 'frontend-src: 15B' "$tmp/out" || fail "⑧ 输出应报实测字节 15B，得：$(cat "$tmp/out")"

# 恰踩边界（15 == 15）→ rc=0
WEB_FRONTEND_DIR="$tmp/fe" WEB_FRONTEND_SRC_BUDGET=15 bash "$GATE" --check-source >"$tmp/out" 2>&1
[ $? = "0" ] || fail "⑧ 恰踩边界（15B == 15B）应 rc=0"

# 超 1 字节（15 > 14）→ rc=1，输出点名 frontend source 与 exceeds
WEB_FRONTEND_DIR="$tmp/fe" WEB_FRONTEND_SRC_BUDGET=14 bash "$GATE" --check-source >"$tmp/out" 2>&1
[ $? = "1" ] || fail "⑧ 超 1 字节应 rc=1"
grep -q 'frontend source' "$tmp/out" && grep -q 'exceeds' "$tmp/out" || fail "⑧ 超限报错应点名 frontend source 与 exceeds，得：$(cat "$tmp/out")"

# static/* 新增文件撑破 20B 上限 → rc=1（证明计入了 static/ 全目录，不止 webfrontend.html）
printf '123456' >"$tmp/fe/static/extra.css"           # 10+5+6 = 21B > 20B
WEB_FRONTEND_DIR="$tmp/fe" WEB_FRONTEND_SRC_BUDGET=20 bash "$GATE" --check-source >"$tmp/out" 2>&1
[ $? = "1" ] || fail "⑧ static/* 撑破上限应 rc=1（实得 21B > 20B）"

# 缺 webfrontend.html → fail-closed rc=1
mkdir -p "$tmp/fe-empty"
WEB_FRONTEND_DIR="$tmp/fe-empty" WEB_FRONTEND_SRC_BUDGET=100 bash "$GATE" --check-source >"$tmp/out" 2>&1
[ $? = "1" ] || fail "⑧ 缺 webfrontend.html 应 fail-closed rc=1"

if [ "$fails" -ne 0 ]; then
  echo "web-gate-test: $fails 项失败" >&2
  exit 1
fi
echo "web-gate-test: PASS（±delta 位移 / 非法参数 / 幅度上限 / pin≤0 / 坏文件不创建 / 退役模式 / 注释保真 / frontend-src 硬闸）"
exit 0
