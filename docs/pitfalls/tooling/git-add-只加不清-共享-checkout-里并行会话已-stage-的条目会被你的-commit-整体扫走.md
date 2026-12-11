### git add 只加不清：共享 checkout 里并行会话已 stage 的条目会被你的 commit 整体扫走
- **Saw**: 共享主检出上两会话互扫：c_ckla3l `git add <本卡三文件>` 后 commit 进 15 个文件——c_3j2ovf 已 stage 的 12 个（含 5 个未跟踪新文件）一并入册（drive/c_ckla3l 的 87a9c5af，soft reset 逐路径重做为 248bb8cd，剩 3 个）；c_3j2ovf 这头 `git add` 后 `git commit` 得 `no changes added to commit`（对方 reset 重写了 index），`git commit --only` 才落地（`80921d65`）。开工时 `git status` 已列约 20 个没碰过的路径。
- **Why**: `git add` 向现有 index 增量追加、不清空，commit 消费整个 index 而非刚 add 的路径；共享 checkout 的 index 是共享可变状态，「我只 add 了这三个」≠「commit 只会有这三个」。cwd 默认即共享主检出，当时规则层未提 worktree（`grep -c worktree AGENTS.md` = 0）。
- **Fix**: `git reset --soft HEAD~1` 退回（index 原样保留）；12 个外来路径 `git reset HEAD --` 退 stage、只留本卡 3 个重新提交，再原样 re-add 还原并行会话的 index。事前：动笔先 `git status` + `git worktree list`，见别人路径即 `enter_worktree`；改到一半用 `git commit --only <路径...>`，commit 前 `git diff --cached --stat` 对账，超出即停。
- **Lesson**: 知道是共享检出却没开 worktree＝双向互扫；`git status` 里没碰过的文件 =「有人在写」的警报；每步 git 写操作前对 index 对账，混进外来路径先摘干净再 commit。`enter_worktree`/`exit_worktree`、`~/.paseo/worktrees/*/drive-c-*` 都在。
- **并入**（c_ewisjj 同根合并）: 「共享主检出上动手前不问「有别人在写吗」——你的 commit 会扫走他们的 stage，他们的会扫走你的」。
- **Refs**: 同族 `docs/pitfalls/tooling/git-stash-then-a-concurrent-reset-hard-in-the-same-checkout-wipes-the-restored-work.md`；c_3j2ovf / c_ckla3l
