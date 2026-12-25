### 符号链接的 skill 槽位被静默丢弃——IsDir() 报的是链接自己的模式
- **Saw**: 指向 `~/.agents/skills/` 的符号链接 `ls` 看得见，`seek skill list` 与 ACP `availableCommands` 都没有，`LoadStats.Errors` 也空。复现：同一目录 `ln -s` 进 `$SEEK_HOME/skills` → 0 条，`cp -RL` → 1 条。
- **Why**: `loadFromDir` 用 `DirEntry.IsDir()`，它报链接自身模式（`ModeSymlink`，永不为目录）→ 落进 `.md` 后缀分支后被 `continue`，无一处记警告；警告只打启动 stderr，ACP 客户端看不到。
- **Fix**: 遇 `fs.ModeSymlink` 先 `os.Stat` 跟随再判；悬空链接记 warning；`seek skill list` 回显 `LoadStats.Errors` 到 stderr（stdout 仍机读）。同处反向 bug：大小写不敏感盘上 `SKILL.md`/`skill.md` 同一 inode，原「both present」警告每台 Mac 每 skill 刷一遍 → `os.SameFile` 同则静默。
- **Lesson**: `IsDir()`/`Mode()` 前先问「这是链接吗」；「找不到」须区分「不存在」与「被跳过」，否则唯一诊断途径是读源码。
- **Refs**: `internal/skill/loader.go` `loadFromDir` `loadPackage` `sameFile`, `internal/skillcli/query.go` `cmdSkillList`, 现场 `~/.seek/skills/douyin-interact-bridge-skill` → `~/.agents/skills/`, 卡 c_conoes
