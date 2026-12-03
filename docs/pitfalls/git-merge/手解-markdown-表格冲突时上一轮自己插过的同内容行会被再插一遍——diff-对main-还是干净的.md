### 手解 markdown 表格冲突时，上一轮自己插过的同内容行会被再插一遍——diff 对 main 还是干净的
- **Saw**: 同一分支两轮 merge main，第二轮 `docs/guide-config.md` 又冲突在同一张键表；解完 `diff <(git show main:该文件) 该文件` **零差异**，但表里 `remote_guard` 出现了 **两次**。
- **Why**: 第一轮双方各加一行同内容表格行，我取 ours 的表、只补 main 那行的第三列（`写口`），插在 `agents` 之后（非 main 位置）；第二轮 theirs 又带那行，取它就叠成两行。`diff 对 main` 看不见：两行**内容**相同，只差 duplicate 一维。
- **Fix**: 解完不用 `diff` 判干净，用 `grep -c '<行首锚点>'` 数行数（表格行按首个 `| \`key\` |` 数）。ccb433b2 删掉上一轮遗留的重复行。
- **Lesson**: 「解冲突 → 与 main 做 diff」只验证**内容一致**，验证不了**重数**——手解过的文件后续 merge 只能按锚点计数，表格行尤其危险：重复行在 review 里一眼扫过去像格式噪声。
- **Refs**: `docs/guide-config.md` §2 键表；`docs/pitfalls/git-merge/同一插入点的双方增量，自动合并区会静默取一侧不报冲突——锚点要-grep-幸存核对.md`（同族：讲「丢」vs 讲「重」）
