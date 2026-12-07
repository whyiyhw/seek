### butler 保险提交规则假设写回文件被 gitignore——缺条目时 `git add -A` 把内部笔记扫进分支

- **Saw**: c_ru7rbn 按派单规则 9a 执行 `git add -A && git commit -m "wip: … 收尾前保险"`，`.butler-commit.md` 成了分支 tracked 文件；此前四例同类 wip 同样中招（`39679c03` c_koutux `0be6b61b` c_skczdu `c0233cac` c_dxrjjl `ca9dc39c` c_fpnlir，diff 各一行 `A .butler-commit.md`），对照 `0afd2a22`（c_trrsn7）没事——差别只在当轮是否 `git add` 写回文件。
- **Why**: butler `internal/drive/prompt.go` streamcutRule 注释假设「已被 .gitignore 挡住」，对 seek 当时（只有 `.butler/`）不成立；写回文件是调度器交接件（`worktreeChanges` 豁免），不是卡的产物。
- **Fix**: seek `.gitignore` 现已两行都在（c_pozbmd 落 `.butler-commit.md`、f7141b8d 落 `.butler-verify.md`），`git add -A` 从此与假设一致；误提交 wip 用 `git reset --soft` + `git rm --cached .butler-commit.md` 撤；备选 butler 文案改「未 ignored 先 `git rm --cached`」要覆盖所有被管仓 ignore 形态，不取。
- **Lesson**: 「已被 .gitignore 挡住」是被管仓的属性——注入 `git add -A` 前先确认该仓具备其依赖的前提；缺口表现是内部笔记静默进公开仓，`git status` 不会喊。
- **Refs**: `internal/drive/merge.go`、`.gitignore:65` / `:73-74`
