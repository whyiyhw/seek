### web-gate 的 size 基线钉在「哪个工具链量的」上——±1.8MB 的 skew，棘轮要按 delta 加不要按绝对值重测
- **Saw**: c_x2au4t：本机 go1.27.3 超基线 +440KB，未改动 main 也 +426KB；`GOTOOLCHAIN=go1.25.8`（CI）同树低 1.37MB。c_7lsngm：同 commit 在 `/tmp/sz` 与长路径目录各构建，零差异差 17KB；跨目录对照出过 13163B/17806B（真值 13195B）。
- **Why**: 基线是某次编译的绝对值——Go 小版本差 MB 级，且包绝对路径编进产物（行号表/类型元数据），路径长度差不对称地混进差值；基线不记工具链与路径。
- **Fix**: 棘轮按 delta 加，基线注释记口径；跨目录参照统一 `-trimpath`（`GOTOOLCHAIN=go1.25.8 GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false`），`web-gate.sh` 同树同路径不改。c_o3osoh：`toolchain go1.25.8` 行三关皆死（`GOTOOLCHAIN=auto` 只升不降、go1.26+ 行 ≤ go 指令非法、依赖 charm.land/glamour/v2 声明 `go 1.25.8`），故全仓 1.27.3、重铸基线 31,205,746B——toolchain 行是下限不是钉子。
- **Lesson**: delta 只在同 flags + 同工具链 + 同路径形状时可比；跑 gate 先对齐 CI 工具链，不同线只按 delta 说话，跨目录用 `-trimpath`。
- **Refs**: `scripts/web-size-baseline.txt`、`scripts/web-gate.sh` `build_size`（无 `-trimpath`）、`.github/workflows/ci.yml`、`docs/prd/feature-web-frontend.md` §13.3
