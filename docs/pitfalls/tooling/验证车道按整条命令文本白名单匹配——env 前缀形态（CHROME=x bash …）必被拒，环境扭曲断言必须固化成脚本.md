### 验证车道按整条命令文本白名单匹配——env 前缀形态（CHROME=x bash …）必被拒，环境扭曲断言必须固化成脚本
- **Saw**: ① 卡面验收「CHROME 指向不存在路径 + stdin </dev/null 时 rc=3」无法在车道表达：`CHROME=/nonexistent/chrome bash scripts/web-md-manual.sh` 被 don't-ask mode 拒（不在 `bash scripts/selftest.sh:*` 名单内）；上一轮提交自称「沙盒实跑 rc=3」，无从复核。② 两张卡把 `bash scripts/web-gate.sh` 写成 `{车道可跑：…}`：c_lbys7d 实跑被 don't-ask 拒；c_25d2ey 保留「须主会话或人补跑」。
- **Why**: 白名单（c_ck6djl B 方案）是封闭集合、按整条命令文本匹配：只认 `go test ./...`/`go vet ./...`/`bash -n`/`node --check`/git 只读/selftest 入口，`bash scripts/<脚本>` 不在（trip 即红是闸职责，c_i2cyb7）；env 前缀赋值即改变命令文本，`ENV=x bash …` 全落名单外——设计如此（放行通配＝车道自扩权）。web-gate 另有判据问题：绝对字节数对 pin，随工具链（1.25.8→1.27.3 +1.8MB）与构建目录（+21KB、±9KB）漂移。
- **Fix**: ①新增 `scripts/web-manual-nontty-test.sh`（发现制自动进名单）：对两个 manual 脚本各跑 `CHROME=/nonexistent/nope bash <脚本> </dev/null`，断言 rc=3、stderr 点名缺失路径、/tmp 与端口清理；入口恒为 `bash scripts/selftest.sh web-manual-nontty-test`。②c_5qrafk 选 B：web-gate 保留排除，卡面写 `{not-in-lane：合并闸+测量线}`、合并后动作=看三闸补证，`selftest.sh` 头注释补「卡面车道声明口径」。
- **Lesson**: 验收命令不在白名单即标 not-in-lane 并预填合并后动作（c_gk6cb2）；「env 扭曲下的行为」类验收必须固化成走固定入口的脚本——自称不构成证据。
- **并入**（c_ewisjj 同根合并）: 「卡面「车道可跑」声明与验证白名单口径错配——web-gate 在 selftest 排除表内，只能标 not-in-lane」。
- **Refs**: `scripts/selftest.sh` 头注释+web-gate 排除臂、`scripts/web-size-baseline.txt`、`.github/workflows/ci.yml` web-gate、c_gqo32q 返工验证原文、cards c_5qrafk/c_lbys7d/c_25d2ey/c_vxh4ro/c_gk6cb2
