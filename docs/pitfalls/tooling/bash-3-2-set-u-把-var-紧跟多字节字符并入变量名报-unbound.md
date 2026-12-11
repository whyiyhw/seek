### bash 3.2 + set -u 把「$var 紧跟多字节字符」并入变量名报 unbound
- **Saw**: ① `errln "$f：首行应为 …"` 在 bash 3.2 崩 `<非 ASCII>: unbound variable`（`f` 已赋值；夹具绿、真数据崩）——c_uxznyn。② `install-serve.sh --dry-run` 的 `echo "…（$rendered）…"` 同崩，EXIT trap 里成功的 `rm` 把退出码改成 0。③ cleanup 报 `TMP<EFBBBF>: unbound variable`（并无 BOM，c_hinacy）。
- **Why**: bash ≤3.2 按字节解析变量名，全角字符首字节并进名字成幽灵变量；trap 退出码规则亦旧。`bash -n` 不报，bash 5 干净。复现 `bash -uc 'TMP=x; echo "$TMP（"'`。
- **Fix**: 变量后紧跟非 ASCII 一律 `${var}`，LC_ALL=C 逐字节扫全仓（ca6f46a8 / `scripts/web-sessions-manual.sh` 的 KEEP 消息）；`trap 'rc=$?; rm -f "${rendered:-}"; exit $rc' EXIT`。
- **Lesson**: 按 macOS bash 3.2 写，非 brew bash；失败分支/cleanup trap 的拼接要负路径自测，静态扫描才可靠。
- **并入**（c_ftnfpp）: 「macOS bash 3.2 under set -u mangles $VAR followed by a multi-byte character」。
- **Refs**: `scripts/pitfalls-count.sh`、`scripts/install-serve.sh`、`scripts/serve-smoke-test.sh`（同读者）、`bash -c 'set -eu; echo "（$r）"'` → exit 1，加 trap → exit 0
