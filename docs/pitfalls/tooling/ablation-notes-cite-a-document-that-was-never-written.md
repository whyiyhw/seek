### 消融笔记里「结论见 X.md」的引用指向一个从未写出的文件——独立验证把叙事当证据，判可返工

- **Saw**: 卡 c_pqagvp 自测全绿、字节读数达标，独立验证仍判「可返工」：`compare-notes.md` 写「结论见 `paired-probe.md`」，而目录里只有 `paired-probe/paired-probe.jsonl`（18 行原始读数）；同一份笔记说 memory 用例「两臂都绿」，但 `eval/ablation/<date>/` 下没有任何该 case 的结果 jsonl 或日志，且全部改动与证据都还是 `??`（`main..HEAD` 零提交）。
- **Why**: 笔记里的叙述与落盘产物是两件事——作者心里读完了 jsonl，却没把「读完的结论」写成被引用的那个文件，也没把两臂的 runner 结果复制进证据目录；未跟踪 = 不在改动集里，收尾随 worktree 一起消失（同 `docs/pitfalls/tooling/untracked-evidence-dir-in-worktree-verdicts-as-rework.md`）。
- **Fix**: 补写 `paired-probe.md`（逐轮 pass 对照 + 结论），两臂各真跑一次 `eval/run.sh <case> <bin>` 并把结果 jsonl 与运行日志复制进 `eval/ablation/<date>/<case>/`，笔记按真实路径引用；证据目录与代码改动同一次 commit（本卡返工第 1 轮）。
- **Lesson**: 测量类的「证据」= 被引用的文件确实存在、且被 git 跟踪；写完笔记先按其中每个路径 `ls` 一遍——引用即承诺。原始读数的解读要么写进同目录的 .md，要么在笔记里直接写结论，别指向一个还没有的文档。
- **Refs**: `eval/ablation/2026-12-09-c_pqagvp/compare-notes.md`、`eval/ablation/2026-12-09-c_pqagvp/paired-probe.md`、卡 c_pqagvp
