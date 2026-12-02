### 抬体积 pin 的入口若重测绝对值，pin 记的是「哪个目录量的」而不是代码涨了多少

- **Saw**: 2026-12-01 c_scmwbi，同一棵树（main@3711608f）四个读数：主检出 `32040852B`、本 worktree `32050092B`、短路径 `/tmp` 克隆 `32036412B`、CI 式样 `/private/tmp/.../seek` 布局 `32036452B`——13.6KB 散布，代码一字未改。`scripts/web-gate.sh --update-baseline` 就是把这四个数之一写死成新 pin。
- **Why**: `build_size` 不带 `-trimpath`，构建目录绝对路径编进产物（PC 表/行号表）；`--update-baseline` 在**跑它的那个检出**上重测绝对体积并直接落盘。于是 200KB 预算的实际松紧 = `200KB − 本次测量偏了多少`，且偏的方向由「谁在哪跑」决定，事后无从分辨。2026-11-22 c_vxh4ro 的 ±9KB 抖动记录和 2026-12-01 那条 18192B 的 worktree 差都是同一现象，只是当时按「远在预算内、不改判据」放过。
- **Fix**: `--update-baseline` 退役（调用即 `rc=2` 并点名替代品）；新增 `--ratchet <+N|-N>` 只位移 delta，并对前导零（bash 把 `0xxx` 读成八进制）、非整数、`|delta| ≥ 10MB`（算术回绕会写出假 pin）、棘轮后 ≤0、pin 行不干净、文件缺失（不再静默「创建」一个什么都没写的文件）逐项拒绝。`scripts/web-gate-test.sh` 钉七个面（±delta 位移/非法参数/幅度上限/pin≤0/坏文件不创建/退役模式/注释保真），对旧脚本负向必红（32 项失败）。
- **Lesson**: 任何「把测量值写死成基线」的入口，都是在把测量环境的噪声固化进判据。闸门只该接受**相对量**（delta），绝对值重测要么禁用、要么同时记录工具链+构建路径两个旋钮——记不全就是没记。判据的松紧要能由「谁跑」决定，那就不是判据。
- **Refs**: `scripts/web-gate.sh`（`--ratchet` / `--update-baseline` 分支）、`scripts/web-gate-test.sh`、`scripts/web-size-baseline.txt` 2026-12-01 条目；前身条目「web-gate 的 size 基线钉在『哪个工具链量的』上」同源同教训（那条只提了工具链旋钮，漏了构建路径这个更大的）；cards c_scmwbi / c_vxh4ro / c_o3osoh
