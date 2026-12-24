#!/bin/bash
# projectmd-scope-mutation-test.sh — 变异验证：project-md 作用域的 E2E 是不是
# 真抓得住旧行为（裸跑即自测；自动进 selftest 发现名单）。
#
# 为什么存在：cmd/seek/projectmd_e2e_test.go 的三条用例当初是**手工**验的——
# 把 internal/projectmd/projectmd.go 与 cmd/seek/main.go 退回旧版本、跑一遍
# 看红、再恢复。手步骤不可复现、进不了车道，所以「这条用例会不会抓到真实
# 退化」这件事只被验过一次。本脚本把那一遍固定成两臂：
#
#   A 旧臂：HEAD 的提交树，只把**生产文件**（projectmd.go、main.go）换成
#     修复提交的父提交版本 → 跑 TestProjectMDE2E → 必须红，且必须是这两条：
#       TestProjectMDE2E_HomeFileNeverReachesThePrompt
#       TestProjectMDE2E_SiblingRepoFileStaysOut
#     而对照组 TestProjectMDE2E_RepoRootFileWins 必须**绿**——它两臂都绿
#     （「repo 根的文件该进来」旧行为本来就对），否则说明夹具坏了，红不可信。
#   B 新臂：同一棵树、文件不动 → 同一命令 → 必须绿。
#
# 修复提交不写死 hash：按 pitfall trailer 自定位（git log --grep）——写死
# hash 会在历史重写或 rebase 后静默指向错的东西。自定位配两道护栏：认到的
# 提交必须真改过 projectmd.go（否则 --grep 指向了别的提交），且其父提交必须
# 在本地（浅克隆 → exit 3 跳过，不是红）。
#
# 隔离：所有构建与运行都在 mktemp 出的临时树里，工作树**零改动**（不 stash、
# 不 checkout、不写仓库内任何文件）。临时目录 EXIT/INT/TERM 时删除。
#
# 离线：只用已预热的 Go module cache，不取网络。
#
# 用法：bash scripts/projectmd-scope-mutation-test.sh   （退出码 = 判定）
#   0 = 判定成立；1 = 判定不成立（用例没抓住旧行为 / 夹具漂了）；
#   3 = 跳过（浅克隆，父提交不在本地：git fetch --deepen=1 后可测）
# 环境：SEEK_MUTATION_KEEP=1  保留临时树并打印路径（调试用）

set -u

die() { echo "mutation: $*" >&2; exit 1; }

root=$(cd "$(dirname "$0")/.." 2>/dev/null && pwd) || die "定位仓库根失败"
cd "$root" || die "cd $root 失败"

fix=$(git log --grep='Pitfall: 上溯深度不是作用域' -1 --format=%H 2>/dev/null)
if [ -z "${fix}" ]; then
  echo "mutation: 找不到修复提交（git log --grep='Pitfall: 上溯深度不是作用域'）——提交信息里没写这条 trailer？"
  exit 1
fi
base=$(git rev-parse -q --verify "${fix}^" 2>/dev/null)
if [ -z "${base}" ]; then
  # 浅克隆（CI 的 fetch-depth 1、或刚 clone 完的历史断口）：父提交不在本地，
  # 「旧臂」无从构造。这是结构性不可测，不是发现退化——按仓内 exit 3 = 跳过
  # 的口径退出，别让车道把它读成红。
  echo "skip: ${fix} 的父提交不在本地仓库（浅克隆？）——变异对照组无从构造（git fetch --deepen=1 后可测）" >&2
  exit 3
fi

# trailer 自定位的护栏：认到的提交必须是「真改过这两个生产文件」的那一个。
# 历史重写、或将来有人复用同一个 trailer 文案时，--grep 会指向错提交，
# 而错提交只会让旧臂悄悄变成「另一对代码」——绿仍会绿，结论却失去意义。
if ! git show --name-only --format= "${fix}" | grep -qxF 'internal/projectmd/projectmd.go'; then
  echo "mutation: ${fix}（trailer 命中）没有改动 internal/projectmd/projectmd.go——自定位失效，请检查 trailer 或改写查找条件" >&2
  exit 1
fi

# 旧臂退回的文件：
#   prod — 修复改动过的生产文件（这两份退回父提交版本，就是「旧行为」）。
#   unit — internal/projectmd 的单元测试文件；它引用新标识（gitMarker /
#          Skipped），不退回的话旧臂那棵树连 `go build ./...` 都不成形。
#          cmd/seek 侧只跑 package main 的测试，用 HEAD 版——「新测试 × 旧
#          生产代码」正是本脚本要的对照。
prod_files="internal/projectmd/projectmd.go cmd/seek/main.go"
unit_files="internal/projectmd/projectmd_test.go"

tmp=$(mktemp -d "${TMPDIR:-/tmp}/seek-mutation.XXXXXX") || die "mktemp 失败"
cleanup() { [ "${SEEK_MUTATION_KEEP:-}" = "1" ] || rm -rf "${tmp}"; }
trap cleanup EXIT INT TERM

extract() { # extract <rev> <dir>
  mkdir -p "$2" || die "mkdir $2"
  git archive "$1" | tar -x -C "$2" || die "git archive $1 失败"
}

restore_from() { # restore_from <rev> <dir> <file…>
  local rev=$1 dir=$2 f
  shift 2
  for f in "$@"; do
    git show "${rev}:${f}" > "${dir}/${f}" || die "git show ${rev}:${f} 失败"
  done
}

run_arm() { # run_arm <dir> <log>  → echo 退出码
  ( cd "$1" && go test -count=1 -v -run '^TestProjectMDE2E' ./cmd/seek ) > "$2" 2>&1
  echo $?
}

old_tree="${tmp}/old"
new_tree="${tmp}/new"

extract HEAD "${old_tree}" && restore_from "${base}" "${old_tree}" ${prod_files} ${unit_files}
extract HEAD "${new_tree}"

old_code=$(run_arm "${old_tree}" "${tmp}/old.log")
new_code=$(run_arm "${new_tree}" "${tmp}/new.log")

fails=0

# —— A 旧臂：必须红在那两条上，对照组必须绿 ——
if [ "${old_code}" -eq 0 ]; then
  echo "FAIL 旧臂意外全绿：退回到 $(git log -1 --format=%h "${base}") 的生产代码后，E2E 仍通过——用例没有覆盖旧行为" >&2
  tail -n 15 "${tmp}/old.log" >&2
  fails=$((fails + 1))
else
  for want in TestProjectMDE2E_HomeFileNeverReachesThePrompt TestProjectMDE2E_SiblingRepoFileStaysOut; do
    if grep -q -- "--- FAIL: ${want}" "${tmp}/old.log"; then
      echo "ok  旧臂红：${want}"
    else
      echo "FAIL 旧臂没有红在 ${want}（夹具漂了，或该用例没覆盖旧行为）" >&2
      fails=$((fails + 1))
    fi
  done
  if grep -q -- "--- PASS: TestProjectMDE2E_RepoRootFileWins" "${tmp}/old.log"; then
    echo "ok  旧臂对照组绿：TestProjectMDE2E_RepoRootFileWins"
  else
    echo "FAIL 旧臂对照组也红了——「repo 根的 AGENTS.md 该进 prompt」旧行为本就正确，红说明夹具坏了，上两条红不可信" >&2
    tail -n 15 "${tmp}/old.log" >&2
    fails=$((fails + 1))
  fi
fi

# —— B 新臂：必须全绿 ——
if [ "${new_code}" -eq 0 ]; then
  echo "ok  新臂绿：HEAD 的代码 + 同一组用例"
else
  echo "FAIL 新臂红了：用例对当前代码不成立" >&2
  grep -E -- "--- (FAIL|PASS)" "${tmp}/new.log" >&2 || tail -n 20 "${tmp}/new.log" >&2
  fails=$((fails + 1))
fi

if [ "${fails}" -ne 0 ]; then
  echo "mutation: ${fails} 项不成立" >&2
  echo "（临时树：${tmp}，用 SEEK_MUTATION_KEEP=1 重跑可保留）" >&2
  exit 1
fi

echo "mutation: OK（旧臂红在 2 条 + 对照组绿，新臂绿）"
[ "${SEEK_MUTATION_KEEP:-}" = "1" ] && echo "kept: ${tmp}"
exit 0
