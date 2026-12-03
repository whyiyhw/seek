### 抬体积 pin 的入口若重测绝对值，pin 记的是「哪个目录量的」而不是代码涨了多少
- **Saw**: 2026-12-01 c_scmwbi，同一棵树（main@3711608f）四读数：主检出 `32040852B`、本 worktree `32050092B`、短路径 `/tmp` 克隆 `32036412B`、CI 式样 `/private/tmp/.../seek` 布局 `32036452B`——13.6KB 散布，代码未改；`scripts/web-gate.sh --update-baseline` 把任一写死成 pin。
- **Why**: `build_size` 不带 `-trimpath`，构建目录绝对路径编进产物；`--update-baseline` 在跑它的检出上重测落盘，200KB 预算的松紧 = `200KB − 本次测量偏了多少`，偏的方向由「谁在哪跑」决定。2026-11-22 c_vxh4ro 的 ±9KB 抖动与 2026-12-01 那条 18192B 的 worktree 差是同一现象。
- **Fix**: `--update-baseline` 退役（`rc=2` 并点名替代品）；`--ratchet <+N|-N>` 只位移 delta，拒绝前导零（`0xxx` 被读成八进制）、非整数、`|delta| ≥ 10MB`、棘轮后 ≤0、pin 行不干净、文件缺失；`scripts/web-gate-test.sh` 钉七面，旧脚本负向必红（32 项失败）。
- **Lesson**: 写死测量值 = 把环境噪声固化进判据；只收相对量（delta），绝对值重测要么禁用、要么连同工具链+构建路径一起记。
- **Refs**: `scripts/web-gate.sh`（`--ratchet` / `--update-baseline`）、`scripts/web-size-baseline.txt` 条目；前身「size 基线钉在工具链上」条目同源，漏了构建路径；cards c_scmwbi / c_vxh4ro / c_o3osoh
