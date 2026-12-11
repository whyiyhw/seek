### 主题卡晚于别的卡合 main——自动合并干净不算完，后进 main 的裸 hex 会让亮色主题暗底暗字
- **Saw**: c_ni7mzw（token 化）`git merge main` 仅三处文本冲突；附件 `#tray/.chip`、`.ag-badge.st-*`、`#conn/#ctx` 自动合入 c_56yrcj/c_4doebx/c_oyp2qf 的暗色裸 hex——`TestWeb_PageThemeSettings` 即红，否则亮色对比度 ~2:1。
- **Why**: token 化只换当时的 hex，管不住后写的；`AG_STATUS` 两侧皆错：HEAD 在 JS 给 `var(--seek-*)`（丢 c_4doebx 三态），main 让类名带色回 CSS（留 hex）。
- **Fix**: 新进块逐块 token 化（前三块+`.ag-field`），断线条另开 `--seek-warn-bg`；`AG_STATUS` 取 main 结构、色源留注释；判据=裸色检查+两主题无头对比度全绿（`bash scripts/selftest.sh web-theme-manual`）。
- **Lesson**: 全量改写卡验收须「合完 main 再跑」：不变式靠全库扫描，合并只往里加，`git diff --check` 抓不住。
- **Refs**: `internal/controlplane/webfrontend.html`,`internal/controlplane/webfrontend_test.go`,`scripts/web-theme-headless.mjs`
