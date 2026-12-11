### worktree 里未跟踪的实测证据目录，验证侧判「可返工」——证据随收尾销毁
- **Saw**: ① c_xhbqae 改动、自测、gate/kill-switch 实证全过，独立验证四项皆过，唯一疑点 `git status` 的 `?? .butler-evidence-c_xhbqae/`（evidence 行、fake-seek、bytecheck 未入 git）→ 返工第 1 轮。② c_pqagvp 自测全绿仍判可返工：`compare-notes.md` 写「结论见 `paired-probe.md`」，目录里只有 `paired-probe/paired-probe.jsonl`；笔记称 memory 用例「两臂都绿」却无结果 jsonl/日志；全部证据仍是 `??`（零提交）。
- **Why**: `.butler-evidence-<card>/` 这类 worktree 实测产物只有 commit 进分支才可复核——证据在 git 里，不在磁盘上；未跟踪文件不在改动集里，worktree 收尾时随目录消失。②另有一层：作者读完了 jsonl，却没把结论写成被引用的文件、没把 runner 结果拷进证据目录——验证把叙事当证据就判返工。
- **Fix**: ①整目录 `git add` + commit（5abb095b），之后 `git status --porcelain` 为空。②补写 `paired-probe.md`，两臂真跑 `eval/run.sh <case> <bin>` 并把 jsonl+日志拷进 `eval/ablation/<date>/<case>/`，证据与代码同一 commit。
- **Lesson**: 证据 = 被引用文件存在且被 git 跟踪；跑完实测就 commit 证据目录，别留成 `??`，写完笔记按每个路径 `ls` 一遍——引用即承诺。验证侧读的是分支状态，不是工作目录。落点统一为 `docs/evidence/<card>/`（2026-11-26 归位，引用一律写新路径）。
- **并入**（c_ewisjj 同根合并）: 「消融笔记里「结论见 X.md」的引用指向一个从未写出的文件——独立验证把叙事当证据，判可返工」。
- **Refs**: `docs/evidence/c_xhbqae/`、`eval/ablation/2026-12-09-c_pqagvp/compare-notes.md`；卡 c_xhbqae / c_pqagvp
