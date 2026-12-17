### 内嵌资产的 hash 钉是两条并行改页分支的原地冲突——解冲突不是选边，是重算钉值
- **Saw**: c_npkfa5（设置开关圆角）与 c_4e6y7k（趋势折线配色）都改了 `internal/controlplane/webfrontend.html` 并各自把 `webPageSHA256` 更新成自己那版；两条分支先后并 main 时，`git merge main` 在 `webfrontend_static_test.go` 报冲突，冲突块里两侧都是完整的 `const webPageSHA256 = "…"` 行（HEAD / main 各一个）。
- **Why**: 钉值是「整个页面」的一个标量摘要，两侧对同一行的改动必然落在同一行——文本合并只能把两条都留下，而任何一边的钉值对合并后的页面都已经是错的。
- **Fix**: 取合并后页面的真实摘要：`shasum -a 256 internal/controlplane/webfrontend.html`，写回唯一一行；页面的两侧改动本身不重叠，自动合并成立。合并提交 `0f07f363`。
- **Lesson**: 摘要类钉（hash / sha / 计数）在并行改源的分支上**永远**是原地冲突，且「选一边」必然留下一颗红钉——解这类冲突的动作是重算而非选择；同一批改页的卡要串行（本卡与 c_tpeyqk 即为例）。
- **Refs**: `internal/controlplane/webfrontend_static_test.go`（`webPageSHA256`、`TestWeb_AssetHashPinned`）；判例 c_4e6y7k、c_npkfa5；同族：git-merge/自动合并吞掉-html-闭合标签
