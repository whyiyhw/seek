### 验证车道按整条命令文本白名单匹配——env 前缀形态（CHROME=x bash …）必被拒，环境扭曲断言必须固化成脚本
- **Saw**: ① 验收「CHROME 指向不存在路径 + stdin </dev/null 时 rc=3」在车道跑不了：`CHROME=/nonexistent/chrome bash scripts/web-md-manual.sh` 不在 `bash scripts/selftest.sh:*` 名单内，被拒；上一轮只能「自称实跑 rc=3」。② 两张卡把 `bash scripts/web-gate.sh` 标成「车道可跑」，实跑被拒。
- **Why**: 白名单按整条命令文本匹配，只认 `go test ./...`/`go vet ./...`/`bash -n`/`node --check`/git 只读/selftest 入口；`ENV=x bash …` 改了文本就落名单外，放行通配＝车道自扩权。web-gate 另受 size 基线随工具链/目录漂移之累（见 web-gate size 条）。
- **Fix**: ①新增 `scripts/web-manual-nontty-test.sh`（自动进名单），在脚本内扭曲 env，断言 rc=3、stderr 点名缺失路径、/tmp 与端口清理；入口恒为 `bash scripts/selftest.sh web-manual-nontty-test`。②web-gate 保留排除，卡面写 `{not-in-lane：合并闸+测量线}`，合并后看三闸补证。
- **Lesson**: 验收命令不在白名单即标 not-in-lane 并预填合并后动作（c_gk6cb2）；「env 扭曲下的行为」类验收必须固化成走固定入口的脚本——自称不构成证据。
- **并入**（c_ewisjj 同根合并）: 「卡面「车道可跑」声明与验证白名单口径错配——web-gate 在 selftest 排除表内，只能标 not-in-lane」。
- **Refs**: `scripts/selftest.sh` 头注释+web-gate 排除臂、`scripts/web-size-baseline.txt`、`.github/workflows/ci.yml` checks、c_gqo32q 返工验证原文、cards c_5qrafk/c_lbys7d/c_25d2ey/c_vxh4ro/c_gk6cb2
