### 合并闸声明是机器本地文件——`git rm --cached` 退役会连主检出工作区一起删，此后只剩一行 skip 日志
- **Saw**: 2026-11-23 合入 c_t7vdgs（`a6d5c4d8`，其 `29f4d443` = `git rm --cached .butler/merge-gates.json` + `.gitignore` 加 `.butler/`）后主检出声明消失，此后 7 次合并只打「跳过仓库闸」、只剩 go test；同期 web-gate 在干净 main 已红 +205529B。
- **Why**: `--cached` 只保住该分支工作区的副本；合并进主检出时 git 按树删除文件。唯一信号是 butler `mergegates.go` 的 lenient-skip（只 Printf 不失败），静默退回「只有 go test」。
- **Fix**（c_ru7rbn）：先绿后开——① 干净检出抬 baseline 落绿 main（`2cd8075e`）；② detached worktree 上三闸绿**后**才写主检出的 `.butler/merge-gates.json`（cmd 与 ci.yml `run:` 逐字一致），`butler ledger append` 留痕。反序踩过：先声明后 bump 的 ~70 秒拦死在飞卡。
- **Lesson**: 恢复前先查谁删的：`git log --all -S 'merge-gates.json' -- .butler/merge-gates.json`；写回落主检出磁盘、先 main 绿再落声明、cmd 取 ci.yml 核对（见 `ci-job-列表不是合并闸列表`）。验「闸已消费」别看 skip 行缺席——执行器路径合并两行皆无，判据用合并账「仓库闸 N 条绿」段。
- **Refs**: `.butler/merge-gates.json`（机器本地）、butler `internal/drive/mergegates.go`、`.github/workflows/ci.yml`、`scripts/web-size-baseline.txt`、cards c_ru7rbn / c_t7vdgs / c_vxh4ro
