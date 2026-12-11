### 同一插入点的双方增量，自动合并区会静默取一侧不报冲突——锚点要 grep 幸存核对
- **Saw**: 两例都零冲突标记。① c_4doebx merge main：main 的 W5 布局重排整块重写 ag-detail 区，本卡新增的 `<div id="ag-fields">` 在非冲突区消失（4 个显式冲突文件之外），同文件远处的 JS 增量幸存。② c_ux7lvk：main 重写并挪位 `openSession`，分支同名函数独有的 `treeRows.clear()`/`treeResults.clear()` 连带蒸发。
- **Why**: 三方合并按文本上下文配对，不认函数与语义：一方整块重写或挪位后，另一方的增量挂在「对方已删除」的区间，git 采信重写侧；只有落在双方都保留的行旁才进冲突块。
- **Fix**: 解完显式冲突 ≠ 完工。对本卡的结构性锚点清单（新增 id / 类名 / 函数名 / 常量，及分支函数独有的副作用行）跑 `grep -c` 幸存核对，缺哪个补哪个；被整段删除的函数用 `git diff HEAD -- <file>` 找回来逐行搬进 main 新版（21679dfb 补回 treeRows/treeResults 清理）。
- **Lesson**: 「冲突文件数」只圈显式冲突，`Automatic merge went well` 什么都不保证——验收靠锚点 grep 与 merge 前 `git diff <merge-base>..HEAD -- <file>` 的清单，不靠 git 的自我报告。
- **并入**（c_ftnfpp 合二为一，旧标题仍可 grep）: 「同名函数被 main 重写时 HEAD 侧的独有副作用行不进冲突块——两侧各删各的就静默丢」。
- **Refs**: `internal/controlplane/webfrontend.html`（ag-detail 区、`openSession`）；cards c_4doebx / c_ux7lvk
