### `verify-facts.py` 的 list-file 是逐字路径——带尺寸列的清单会静默变成「0 文件全绿」
- **Saw**: 批量压 pitfalls 时清单写成 `path<TAB>bytes`（方便并行对账），喂给 `docs/evidence/c_snscbi/verify-facts.py <base> <list>` → `OK: 0 个改动文件、0 个事实 token 全部仍在`、退出码 0：整批没核验却是绿灯。
- **Why**: 每行原样当路径 `open(path)`/`git show base:path`，`changed_files()` 只按 `.endswith(".md")` 过滤——`…md\t1257` 不以 `.md` 结尾被丢，空清单自然零缺失；唯一痕迹是首行 `checked=0 facts=0`，`OK` 与真绿一样。
- **Fix**: 清单一行一条纯路径；跑完先核首行 `checked=` 等于清单行数；尺寸账另存（如 `*.sizes.tsv`）。
- **Lesson**: 核验脚本的「全绿」要和「查了多少」一起读，`checked=0` 的 `OK` 是假绿；新输入格式先跑正例确认真读了文件。
- **Refs**: `docs/evidence/c_snscbi/verify-facts.py`（`changed_files`）、`docs/evidence/c_yu7tfy/evidence.md` §B
