<!-- pitfalls-absorbed: original-section: ci-gates -->
### [已吸收] Hand-maintained counts drift silently — generate the block, then make the drift a red light
- **Saw**: this file carried three hand-written derivations of itself (live total, per-section table, four-bucket rollup); measured 2026-11-20 the table summed 264 vs 268 real, the Total row 255, the rollup 34/35/43/143.
- **Why**: a derived number is a second source of truth kept in step only by the last editor; partial updates are worse than none — contradictory numbers, neither detectably wrong.
- **Fix**: `scripts/pitfalls-count.sh` regenerates the header block between two HTML-comment markers from the body (`--write`) and diffs back (`--check`), so drift is a non-zero exit naming the section; wired into `ci.yml` doc-budgets + `scripts/selftest.sh`; marker matching is whole-line/single-occurrence (a prose mention once duplicated the block).
- **Lesson**: any number summarising a file must be computed from it where the edit happens; the same number written twice in one file is a scheduled contradiction, not redundancy.
- **Refs**: `.github/workflows/ci.yml`, `docs/pitfalls.md` §Status
- **已吸收**: 标题主语（`docs/pitfalls.md` 头部的手写计数 → `--write` 生成块）已随 `ca6f46a8`「pitfalls-count computes live from the directory, --check validates format」整链退役——一条目一文件后计数直接从目录现算，`--write`、入库计数与头部生成块均已删除，本条 Fix 的「重新生成头部块再 diff」已无对象可跑。现行口径见 `docs/pitfalls/README.md`「Policy」（Counts are computed, never stored）与 `scripts/pitfalls-count.sh` 头注释；留存只为「同一个数在一份文件里写两遍是排期好的自相矛盾，不是冗余」这条判断
