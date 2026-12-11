### 用 `git stash` 换基线跑测试，会被同 checkout 的另一个会话 `reset --hard` 连带清空
- **Saw**: `git stash push -u` → 跑基线 → `git stash pop` 成功、`git status` 有改动；几分钟后改动全没，只剩一个未跟踪新文件。
- **Why**: `git stash pop` 只写回工作区（不进 index）；其他会话期间 commit 四个后 `reset: moving to <旧提交>`（`git reflog`：`6ab6edca…` 后紧跟 reset），`reset --hard` 一并丢弃；`-u` 只保证收进 stash。
- **Fix**: `git reflog` 找 `On main: <msg>`，`git cat-file -t <sha>` 确认后 `git checkout <sha> -- <paths>`；核 `git status`、跑 `go test ./internal/controlplane/` 与四个无头脚本。
- **Lesson**: 共享 checkout 的工作区非私有，stash→基线→还原有被清零的窗口；基线用 `git show <rev>:<path>` 导到临时目录或在 worktree 跑，stash 只适合独占仓。
- **Refs**: `git reflog`（`reset: moving to` 那条）· `webfrontend.html` 的恢复
