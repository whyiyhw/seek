### 合并闸声明是机器本地文件——`git rm --cached` 退役会连主检出工作区一起删，此后只剩一行 skip 日志
- **Saw**: 2026-11-23 合入 c_t7vdgs（`a6d5c4d8`；其 `29f4d443` = `git rm --cached .butler/merge-gates.json` + `.gitignore` 加 `.butler/`）后主检出声明消失，7 次合并只打「跳过仓库闸」、只跑 go test；同期 web-gate 在 main 已红 +205529B。
- **Why**: `--cached` 只保住本分支工作区副本，合进主检出时 git 按树删文件；唯一信号是 butler `mergegates.go` 的 lenient-skip（只 Printf）。
- **Fix**（c_ru7rbn）：① 抬 baseline 落绿 main（`2cd8075e`）；② detached worktree 三闸绿后才写主检出 `.butler/merge-gates.json`（cmd 与 ci.yml `run:` 逐字一致），`butler ledger append` 留痕。反序（先声明后 bump）~70 秒拦死在飞卡。
- **Lesson**: 先查谁删的（`git log --all -S 'merge-gates.json'`）；先 main 绿再落声明。验「闸已消费」看合并账「仓库闸 N 条绿」，别看 skip 行缺席。
- **Refs**: butler `internal/drive/mergegates.go`、`.github/workflows/ci.yml`、`scripts/web-size-baseline.txt`、c_vxh4ro
