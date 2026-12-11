### bash 3.2 + set -u 把「$var 紧跟多字节字符」并入变量名报 unbound
- **Saw**: ① `errln "$f：首行应为 …"` 在 bash 3.2 崩：`f�: unbound variable`（`f` 已赋值；夹具全绿、真数据即崩，崩在错误分支，c_uxznyn 计数脚本）。② `install-serve.sh --dry-run` 在 `echo "…（$rendered）…"` 报 `rendered�: unbound variable`，`set -euo pipefail` 下却 exit 0：EXIT trap 里成功的 `rm` 覆盖了展开错误的退出码，trap 又因 `local` 变量出了作用域在 `"$rendered"` 上再死。
- **Why**: bash ≤3.2（macOS `/bin/bash`）按字节解析变量名，全角字符首字节（如 `：` 的 0xEF）并进名字，查到未赋值的 `f\xef`；trap 的退出码规则同样早于现代 bash。`bash -n` 全不报，bash 5 下干净。
- **Fix**: 变量后紧跟非 ASCII 一律 `${var}`，并用 LC_ALL=C 逐字节扫描全仓收口（ca6f46a8）；EXIT trap 保住退出码：`trap 'rc=$?; rm -f "${rendered:-}"; exit $rc' EXIT`（`:-` 兜 local 出作用域）。
- **Lesson**: 仓内脚本按 macOS bash 3.2 写，不按你测试用的 brew bash；只在失败分支/cleanup trap 才跑到的拼接要有负路径自测，静态扫描是唯一可靠收口；不会失败的 trap 命令不得设置退出码。
- **Refs**: `scripts/pitfalls-count.sh`（errln 调用点）、`scripts/install-serve.sh`、`bash -c 'set -eu; echo "（$rendered）"'` → exit 1，加 trap → exit 0
