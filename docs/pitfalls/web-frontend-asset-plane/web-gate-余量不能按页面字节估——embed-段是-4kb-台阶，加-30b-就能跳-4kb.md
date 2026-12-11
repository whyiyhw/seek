### web-gate 余量按「页面字节」估会错：embed 段是 ~4KB 台阶，+30B 就能跳 +4KB

- **Saw**: 页面只加两行 CSS（`webfrontend.html` 276978→277342B，净 +364B），`bash scripts/web-gate.sh` 却报 `built 32024673B → 32028793B`（+4120B），吃穿只剩 3964B 的 pin 余量。
- **Why**: `go:embed` 把页面塞进一个数据段，链接器按 4KB 页对齐落段，页面字节跨过边界就多一页。同路径对照（stash 往返）：页面 +20B → 构建体不变；+30B → 32028745B（+4072B）；+200B / +1000B / +3000B 都在 32028753–32028817B。
- **Fix**: 抬 pin 只认自己的实测 delta（31823837 → 31827957，注释记非 `-trimpath` 与 `-trimpath` 两次读数）；预算 204800B 仍挂在 pin 上。
- **Lesson**: 估 web-gate 余量要改完真跑一次 gate，不能拿页面 diff 当增量；余量只剩个位数 KB 时，任何页面改动都当作「可能直接超 budget」来排期。
- **Refs**: `scripts/web-gate.sh` `build_size`、`scripts/web-size-baseline.txt`（2026-11-28 c_lf2qrc 条）。
