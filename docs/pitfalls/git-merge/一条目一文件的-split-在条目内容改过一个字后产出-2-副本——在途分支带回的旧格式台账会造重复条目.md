### 一条目一文件的 split 在条目内容改过一个字后产出 -2 副本——在途分支带回的旧格式台账会造重复条目
- **Saw**: ① c_rqcuaa 分支基于单文件 `docs/pitfalls.md`，`git merge main` 冲突后 `git checkout --theirs docs/pitfalls.md` 取到 14 行静态桩，新条目与计数增量无声消失。② c_6mbjfq 并 `drive/c_5m3fm6` 后 `scripts/pitfalls-split.sh --dry-run` 报 `would write 1`：已迁移条目改了一个字（57051286），按 slug 避让写出 `…-2.md`。
- **Why**: 2026-11-20 c_uxznyn 已拆成 `docs/pitfalls/<section>/<slug>.md`，旧改动与桩无交集，any-side 都错；split 判「已迁移」靠 `cmp -s`，任何在途编辑（错字、Refs、`--write`）都被当新条目。
- **Fix**: 取桩，条目逐字落 `<section>/<slug>.md`；`--dry-run` 报 `-2` 就手工改现存文件，`would write 0` 才跑；`bash scripts/pitfalls-count.sh --check`、`grep -r '<条目标题>' docs/pitfalls/` 核对。
- **Lesson**: 合并前 `git show main:docs/pitfalls.md | head` 看形态；容器改动在途时冲突意为「搬家」而非「选边」。
- **并入**（c_ftnfpp）: 「合并 main 时 pitfall 台账已改「一条目一文件」——挑 one-side 解冲突会把新条目整段吞掉」。
- **Refs**: `docs/pitfalls/README.md`「Split mechanics」
