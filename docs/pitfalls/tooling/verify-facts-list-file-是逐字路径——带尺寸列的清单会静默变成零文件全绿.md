### `verify-facts.py` 的 list-file 是逐字路径——带尺寸列的清单会静默变成「0 文件全绿」
- **Saw**: 批量压 pitfalls 时把清单写成 `path<TAB>bytes`（方便并行批次对账），交给 `docs/evidence/c_snscbi/verify-facts.py <base> <list>` → 输出 `OK: 0 个改动文件、0 个事实 token 全部仍在`，退出码 0。整批压缩完全没被核验，却是绿灯。
- **Why**: 脚本把 list 的每一行原样当路径 `open(path)`/`git show base:path`，`changed_files()` 只按 `.endswith(".md")` 过滤——`…md\t1257` 不以 `.md` 结尾，行被丢掉；剩下的空清单自然零缺失。报告首行 `checked=0 facts=0` 是唯一的痕迹，`OK` 字样和真绿一模一样。
- **Fix**: 清单只写纯路径（一行一条）；跑完先看报告首行 `checked=` 是否等于清单行数，不等就是清单形状被吃了。带尺寸的账另存一份（如 `*.sizes.tsv`），别混进同一个文件。
- **Lesson**: 一次性核验脚本的「全绿」要和「检查了多少」一起读——任何 `checked=0` 的 `OK` 都是假绿灯；喂给它的输入格式，先跑一遍正例确认真的读了文件。
- **Refs**: `docs/evidence/c_snscbi/verify-facts.py`（`changed_files` 的 `.endswith(".md")` 过滤）、`docs/evidence/c_yu7tfy/evidence.md` §B
