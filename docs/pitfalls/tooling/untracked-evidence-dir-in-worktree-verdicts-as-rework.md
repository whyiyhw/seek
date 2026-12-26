### worktree 里未跟踪的实测证据目录，验证侧判「可返工」——证据随收尾销毁
- **Saw**: ① c_xhbqae 自测与实证全过、四项验收皆过，唯一疑点是 `git status` 的 `?? .butler-evidence-c_xhbqae/` → 返工。② c_pqagvp 自测全绿仍判返工：`compare-notes.md` 写「结论见 `paired-probe.md`」，目录里只有 `paired-probe.jsonl`；称 memory 用例「两臂都绿」却无结果文件；证据全是 `??`。
- **Why**: 验证侧读的是分支，不是磁盘：未跟踪的证据不在改动集里，worktree 收尾时随目录消失。②没把结论写成被引用的文件，也没拷 runner 结果——验证把叙事当证据就判返工。
- **Fix**: ①整目录 commit（5abb095b）。②补写 `paired-probe.md`，两臂真跑 `eval/run.sh <case> <bin>`，jsonl+日志拷进 `eval/ablation/<date>/<case>/`，与代码同一 commit。
- **Lesson**: 证据 = 被引用文件存在且被 git 跟踪；跑完就 commit，写完笔记按每个路径 `ls` 一遍——引用即承诺。落点统一为 `docs/evidence/<card>/`。
- **并入**（c_ewisjj 同根合并）: 「消融笔记里「结论见 X.md」的引用指向一个从未写出的文件——独立验证把叙事当证据，判可返工」。
- **Refs**: `docs/evidence/c_xhbqae/`、`eval/ablation/2026-12-09-c_pqagvp/compare-notes.md`；卡 c_xhbqae / c_pqagvp
