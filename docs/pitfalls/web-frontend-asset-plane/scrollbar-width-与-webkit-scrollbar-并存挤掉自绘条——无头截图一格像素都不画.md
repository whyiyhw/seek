### scrollbar-width / scrollbar-color 与 ::-webkit-scrollbar 并存 = 自绘条静默失效，无头截图一格像素都不画
- **Saw**: c_tpeyqk 首轮给 `.md-tbl` 同时写了两组滚动条规则——`scrollbar-width: thin; scrollbar-color: …` 加自绘 `::-webkit-scrollbar{height:8px}` 与 thumb/track。390px 的 13/27 截图里底部只有一条空白带（`bar` 读数 11px = 布局里确实留了滚动条的位置），thumb 颜色一个像素都没有；band 裁图逐行统计全是纯白。
- **Why**: 两条并存时 Chrome 不再走经典条，改按标准属性渲染 overlay（滚动条）——自绘伪元素规则被整条忽略。overlay 条在不滚动时（以及无头 CDP 截图里）根本不画，于是「留了 11px 空白带但没有条」：既没有提示，还白吃 11px 高度。撤掉标准属性后 `bar` 变 8px（正好是自绘的 height），thumb 在布局与像素两侧都出现。
- **Fix**: 二选一。要经典常显条就只写 `::-webkit-scrollbar`（Firefox 不吃自绘、退回系统条，靠渐隐兜底）；要 overlay 就只写标准属性。本卡留自绘条并把承重提示放在右缘 mask 渐隐上（无头可判：读 `getComputedStyle().maskImage`），`internal/controlplane/webfrontend_table_test.go` 加 `overlayTrapRE` 静态断言，`.md-tbl` 规则体里出现 scrollbar-width/color 直接红。
- **Lesson**: 「布局读数证明滚动条存在」（`offsetHeight - clientHeight > 0`）与「滚动条被画出来」是两件事——前者在 overlay 模式下同样为正。判提示在不在要看 computed style / 像素，别只看几何。加 CSS 变体前先在无头里数像素，别按注释里的「自绘 = 常显」想当然。
- **Refs**: `internal/controlplane/webfrontend.html`（.md-tbl 横滚提示块）、`internal/controlplane/webfrontend_table_test.go`、`scripts/web-page-review-headless.mjs`（`mdTableProbe`）
