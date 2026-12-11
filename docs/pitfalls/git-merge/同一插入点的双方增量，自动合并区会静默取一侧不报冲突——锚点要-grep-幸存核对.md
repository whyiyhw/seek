### 同一插入点的双方增量，自动合并区会静默取一侧不报冲突——锚点要 grep 幸存核对
- **Saw**: 均零冲突标记。① c_4doebx merge main：main 的 W5 布局重排整块重写 ag-detail 区，本卡的 `<div id="ag-fields">` 在 4 个冲突文件之外消失，同文件远处 JS 增量幸存。② c_ux7lvk：main 重写并挪位 `openSession`，分支独有的 `treeRows.clear()`/`treeResults.clear()` 蒸发。
- **Why**: 三方合并按文本上下文配对，不认函数：一方整块重写/挪位后，另一方增量落在「对方已删」区间，git 采信重写侧；只有挨着双方都保留的行才进冲突块。
- **Fix**: 对本卡结构锚点（新增 id/类名/函数/常量、分支独有副作用行）跑 `grep -c` 核对幸存；被整段删的用 `git diff HEAD -- <file>` 找回逐行搬进新版（21679dfb 补回清理）。
- **Lesson**: `Automatic merge went well` 什么都不保证——验收靠锚点 grep 与 merge 前 `git diff <merge-base>..HEAD -- <file>` 清单。
- **并入**（c_ftnfpp）: 「同名函数被 main 重写时 HEAD 侧的独有副作用行不进冲突块——两侧各删各的就静默丢」。
- **Refs**: `internal/controlplane/webfrontend.html`
