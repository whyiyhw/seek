### 一条目一文件的 split 在条目内容改过一个字后产出 -2 副本——在途分支带回的旧格式台账会造重复条目
- **Saw**: 两例。① 卡 c_rqcuaa 分支基于迁移前的单文件 `docs/pitfalls.md`（追加 macOS sed 条目 + 改计数块），`git merge main` 撞冲突，`git checkout --theirs docs/pitfalls.md` 取到 main 侧的 14 行静态桩——新条目与计数增量连带消失，没有任何东西会红。② 卡 c_6mbjfq 并 `drive/c_5m3fm6` 后 `scripts/pitfalls-split.sh --dry-run` 报 `would write 1`：一条已迁移的条目被改过一个字（57051286），split 按 slug 避让写出 `…-2.md`，同一坑变成两个文件。
- **Why**: 2026-11-20 c_uxznyn 已把台账拆成 `docs/pitfalls/<section>/<slug>.md`（union 安全），旧分支的改动与桩无语义交集，any-side 都错；而 split 的「已迁移 = 跳过」判据是逐字节相等（`cmp -s`），旧条目有任何在途编辑（错字、Refs、`--write`）即漂移，脚本就当新条目避让。
- **Fix**: 取 main 桩，`###` 条目各落成 `<section>/<slug>.md`（逐字）；split 先 `--dry-run`，报 `-2` 即对已迁移条目的编辑、手工落到现存文件，`would write 0` 才放心跑。判据：`bash scripts/pitfalls-count.sh --check` 与 `grep -r '<条目标题>' docs/pitfalls/`。
- **Lesson**: 合并前先看台账当前形态（`git show main:docs/pitfalls.md | head`）；容器类改动在途时，冲突含义是「内容要搬家」而非「选一侧」——「一条目一文件」消灭追加冲突，不消灭内容漂移（`cmp` 把「内容有差异」当「条目不同」）。
- **并入**（c_ftnfpp 合二为一，旧标题仍可 grep）: 「合并 main 时 pitfall 台账已改「一条目一文件」——挑 one-side 解冲突会把新条目整段吞掉」。
- **Refs**: `docs/pitfalls.md`（静态桩）、`scripts/pitfalls-split.sh`（slug 避让、`cmp -s` 跳过判据）、`docs/pitfalls/README.md`「Split mechanics」、cards c_rqcuaa / c_6mbjfq / c_uxznyn
