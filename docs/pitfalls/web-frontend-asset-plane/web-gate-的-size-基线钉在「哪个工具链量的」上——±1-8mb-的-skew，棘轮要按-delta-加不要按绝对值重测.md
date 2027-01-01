### web-gate 的 size 基线钉在「哪个工具链量的」上——±1.8MB skew，棘轮按 delta 加不要重测绝对值
- **Saw**: ① 本机 go1.27.3 超基线 +440KB，未改 main 也超；`GOTOOLCHAIN=go1.25.8`（CI）同树低 1.37MB；同 commit 在 `/tmp/sz` 与长路径目录构建差 17KB。② 纯吸收 main 也涨 delta：本卡零新码 +26664B。③ 页面只加两行 CSS（+364B），gate 报 `built` +4120B，吃穿余量。
- **Why**: ①基线是某次编译的绝对值：Go 小版本差 MB 级，包绝对路径编进产物；基线不记工具链与路径。②合并带入的重构（`session.go→title.go`）改变跨包内联/链接形状，与新代码边相遇；31MB 二进制上几 KB 链接器抖动是常态。③`go:embed` 把页面塞进一个数据段，链接器按 4KB 页对齐：同路径实测 +20B → 不变，+30B → +4072B。
- **Fix**: 棘轮按 delta 加、基线注释记口径；跨目录参照统一 `-trimpath`，`web-gate.sh` 同树同路径不改。`toolchain go1.25.8` 行三关皆死（`GOTOOLCHAIN=auto` 只升不降、go1.26+ 行 ≤ go 指令非法、glamour/v2 声明 `go 1.25.8`），故全仓 1.27.3、重铸基线 31,205,746B。每次吸收 main 后重测；抬 pin 只认自己的实测 delta。
- **Lesson**: delta 只在同 flags+工具链+路径形状+树没动过时可比：跑 gate 先对齐 CI 工具链，跨目录用 `-trimpath`，吸收 main 后交付前重跑。估余量要真跑 gate（页面 diff 不是增量）；余量个位数 KB 时任何页面改动都当「可能直接超 budget」排期。（并入 c_ewisjj）
- **Refs**: `scripts/web-size-baseline.txt`（c_x2au4t / c_6xktw4 / c_7lsngm 条）、`scripts/web-gate.sh` `build_size`（无 `-trimpath`）、`.github/workflows/ci.yml`、`docs/prd/feature-web-frontend.md` §13.3、跨目录口径 `GOTOOLCHAIN=go1.25.8 GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false`
