### butler 保险提交规则假设写回文件被 gitignore——缺条目时 `git add -A` 把内部笔记扫进分支
- **Saw**: c_ru7rbn 按派单规则 9a `git add -A && git commit -m "wip: … 收尾前保险"`，`.butler-commit.md` 成了 tracked 文件；此前四例同样中招（`39679c03` `0be6b61b` `c0233cac` `ca9dc39c`），差别只在当轮是否已写回文件。
- **Why**: butler `internal/drive/prompt.go` streamcutRule 假设写回文件「已被 .gitignore 挡住」，对当时只 ignore `.butler/` 的 seek 不成立；写回文件是调度器交接件，不是卡的产物。
- **Fix**: seek `.gitignore` 补齐 `.butler-commit.md`（c_pozbmd）与 `.butler-verify.md`（f7141b8d）；误提交用 `git reset --soft` + `git rm --cached .butler-commit.md` 撤。
- **Lesson**: 「已被 .gitignore 挡住」是被管仓的属性——注入 `git add -A` 前先确认该仓具备前提；内部笔记静默进仓时 `git status` 不会喊。
- **Refs**: butler `internal/drive/merge.go`、`.gitignore`
