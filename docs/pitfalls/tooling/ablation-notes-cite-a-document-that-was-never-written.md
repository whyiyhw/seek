### 消融笔记里「结论见 X.md」的引用指向一个从未写出的文件——独立验证把叙事当证据，判可返工
- **Saw**: c_pqagvp 自测全绿，验证仍判可返工：`compare-notes.md` 写「结论见 `paired-probe.md`」，目录里只有 `paired-probe/paired-probe.jsonl`；笔记称 memory 用例「两臂都绿」却无结果 jsonl/日志；全部证据仍是 `??`（零提交）。
- **Why**: 作者读完了 jsonl，却没把结论写成被引用的文件、没把 runner 结果拷进证据目录；未跟踪文件随 worktree 消失（同 `docs/pitfalls/tooling/untracked-evidence-dir-in-worktree-verdicts-as-rework.md`）。
- **Fix**: 补写 `paired-probe.md`，两臂真跑 `eval/run.sh <case> <bin>` 并把 jsonl+日志拷进 `eval/ablation/<date>/<case>/`，证据与代码同一 commit。
- **Lesson**: 证据 = 被引用文件存在且被 git 跟踪；写完笔记按每个路径 `ls` 一遍——引用即承诺。
- **Refs**: `eval/ablation/2026-12-09-c_pqagvp/compare-notes.md`、卡 c_pqagvp
