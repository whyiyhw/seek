### PRD 里的「零服务端改动」和配额行是开工时的承诺，交付时不改写就没有任何东西会红
- **Saw**: c_ni7mzw 交付后返工两项全在文档：`feature-web-frontend.md` §13.1 仍写「零服务端改动」（实际新增 `settings/get` + `internal/buildinfo` + `servecli SetSettings`），§13.3 仍写「≤8KB」无实测（相对 main@68dd8e43 重测 CI 线 +36766B）；`:487` c_n37tnr 有「**实际 ~46KB**」先例。
- **Why**: 计划期口径进表格后没有 gate 读它，`go test`/`web-gate` 只量绝对体积和阈值。
- **Fix**: 交付时同一行改写：§13.1 增量列改实况 + `**已交付**（卡号分支）`；§13.3 按 `:487` 先例补「**实际 ~xxKB**」+ 余量归属；`webfrontend_settings.go` 头注不再把 ≤8KB 当已兑现预算。
- **Lesson**: PRD 的「零 X 改动」「≤N KB」是待验证承诺，卡收尾逐行对照 `git diff --stat`；web-gate 量基线净增、配额量本卡增量。（GOTOOLCHAIN 成对口径已随 c_o3osoh 方案 B 废止）
- **Refs**: `docs/prd/feature-web-frontend.md` §13.1 / §13.3、`scripts/web-size-baseline.txt`、卡 c_ni7mzw。
