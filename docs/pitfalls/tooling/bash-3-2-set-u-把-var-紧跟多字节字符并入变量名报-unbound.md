### bash 3.2 + set -u 把「$var 紧跟多字节字符」并入变量名报 unbound
- **Saw**: ① `errln "$f：首行应为 …"` 在 bash 3.2 崩 `<非 ASCII>: unbound variable`（`f` 已赋值；夹具全绿、真数据即崩）——c_uxznyn 计数脚本。② `install-serve.sh --dry-run` 的 `echo "…（$rendered）…"` 同样崩，且 EXIT trap 里成功的 `rm` 把退出码改成 0。③ 手工脚本 cleanup 报 `TMP<EFBBBF>: unbound variable`（文件里根本没有 BOM，c_hinacy）。
- **Why**: bash ≤3.2 按字节解析变量名，全角字符首字节并进名字，查到未赋值的幽灵变量；trap 的退出码规则同样早于现代 bash。`bash -n` 全不报，bash 5 下干净。复现：`bash -uc 'TMP=x; echo "$TMP（"'`。
- **Fix**: 变量后紧跟非 ASCII 一律 `${var}`，并用 LC_ALL=C 逐字节扫描全仓收口（ca6f46a8 / `scripts/web-sessions-manual.sh` 的 KEEP 消息）；EXIT trap 保住退出码：`trap 'rc=$?; rm -f "${rendered:-}"; exit $rc' EXIT`。
- **Lesson**: 仓内脚本按 macOS bash 3.2 写，不按你测试用的 brew bash；只在失败分支 / cleanup trap 才跑到的拼接要有负路径自测，静态扫描是唯一可靠收口。
- **并入**（c_ftnfpp 按段归 tooling，旧标题仍可 grep）: 「macOS bash 3.2 under set -u mangles $VAR followed by a multi-byte character」。
- **Refs**: `scripts/pitfalls-count.sh`、`scripts/install-serve.sh`、`scripts/web-sessions-manual.sh`、`scripts/serve-smoke-test.sh`（同一 bash-3.2 读者）、`bash -c 'set -eu; echo "（$r）"'` → exit 1，加 trap → exit 0
