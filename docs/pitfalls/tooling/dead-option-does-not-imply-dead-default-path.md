### `deadcode` 判死一个 option 入口，不等于它背后走默认分支的实现也死
- **Saw**: 减法卡按「`WithInlineTableLinks` 全仓零调用 → 连坐删 `ansi/table_links.go`（234 行）」执行后，同一段 markdown（表格内含链接）的脚注式链接列表（`[1]: docs` + href 行）整段消失，链接退回单元格内——该列表由 `ctx.options.InlineTableLinks == false` 这个**默认值**一直走着的代码渲染。
- **Why**: `deadcode` 的根是 main 包，报的是「没有路径到达这个函数」。setter 没有调用方只意味着**没人能拨这个开关**；默认值那一档的分支照样可达，只是入口是零值而非某个函数。
- **Fix**: 只删 option 本身与 `Options.InlineTableLinks` 字段；`table_links.go` 与 `elements.go` 里的 `isFooterLinks := isInsideTable(node)` 原地保留（默认档位写进代码），并补 `internal/glamour/table_links_test.go` 钉住表格脚注列表仍渲染。
- **Lesson**: 删「死 option」前先看它赋值的字段有没有**零值语义**：删 setter 是删开关，删字段/分支是删默认行为。判据是行为测试，不是 `deadcode` 的输出——本刀用一处 golden 输出对照（渲染同一 fixture 前后 diff）抓住了它。
- **Refs**: `internal/glamour/ansi/table_links.go`、`internal/glamour/ansi/elements.go:224`、`internal/glamour/table_links_test.go`、`internal/glamour/README.md` 的收缩记录行、c_l3xhi3
