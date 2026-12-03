# c_yu7tfy 证据：docs/pitfalls 超预算 —— 下沉 + 修死引用 + 压高段

日期 2026-12-03。分支 `drive/c_yu7tfy`，开工 base = `7fa943a5`（Merge branch 'drive/c_o4v4h7'）。

## 读数（`bash scripts/weight.sh | grep '^docs/pitfalls'`）

| 时点 | BYTES | LINES | STATUS |
|---|---|---|---|
| 卡面基线（2026-12-03 实测） | 559563 | 2800 | over +26063 |
| 本 worktree 开工实测 | 563376 | 2814 | over +29876 |
| 收尾前一轮 | 518003 | 2793 | ok |
| 补回被压掉的承重句 + 1 条新条目 | 520728 | 2799 | ok |
| 收工（再补 3 处 Ref/Reason 回补） | **521052** | 2799 | **ok**（≤524000，余 2948 B；对 533500 预算余 12448 B） |

开工比卡面高 3813 B：卡面 442 条、本 base 444 条——卡面测量之后 main 又并了
`drive/c_o4v4h7`（+2 条）。口径未变，只是时间点不同，与本卡「只增不减」的诊断一致。

## ① 下沉（2 条，live 444 → 442，absorbed 15 → 17）

| 原路径 | 新落点 | 原 B |
|---|---|---|
| `deepseek-api/fim-endpoint-is-at-beta-completions-with-legacy-openai-shape.md` | `absorbed/` 同名 | 764 |
| `deepseek-api/fim-usage-ratio-is-inherently-low-…-fim-complete.md` | `absorbed/` 同名 | 1257 |

- 依据：`0c801629`「退役 fim_complete 工具链」；`grep -rn 'fim_complete' --include=*.go .` 零命中，
  `pkg/deepseek/fim.go` 已不存在。
- 做法：标题加 `### [已吸收] ` 前缀、尾部补 `- **已吸收**: …` 指针、首行加
  `<!-- pitfalls-absorbed: original-section: deepseek-api -->`，正文逐字保留（只加指针 bullet）。
- `go-language/deepseek-http-5xx-…` 只是 Refs 里提到 `FIM`，主题不是 FIM → 不下沉，只把
  `(also `Chat`/`FIM`)` 改成 `(also `Chat`)`。

## ② 修死引用（卡面 4 条 + 顺带的 FIM Refs 1 条 = 5 个文件）

| 条目 | 旧 Ref | 新写法 |
|---|---|---|
| `tooling/go-s-time-parseduration-…` | `cmd/seek/skill_query.go:cmdSkillStats` | `internal/skillcli/query.go:cmdSkillStats` |
| `config-precedence/load-save-round-trip-…` | `internal/config/rawwait.go`（拼错） | `internal/config/rawwrite.go` |
| `deepseek-api/reasoning-effort-values-…` | 含 `internal/tools/think/think.go:bumpEffort` | 换成 `pkg/deepseek/types.go` 注释 / `effortChoices` / `effortLevels` / `TestAgent_EffortOverridesThinking`，并注明 think 已随 `3f8c6ba3` 退役 |
| `release-upgrade/changelog-条目行首-cid-…` | `internal/drive/changelog.go` / `scripts/deploy.sh` | 「实现在 butler 仓，本仓不含这两个文件，只钉 wire format 约定」 |

复核（应为空，实为空）：
```
grep -rln 'cmd/seek/skill_query.go\|internal/config/rawwait.go\|internal/tools/think/think.go\|internal/drive/changelog.go\|scripts/deploy.sh\|pkg/deepseek/fim.go' docs/pitfalls --include=*.md | grep -v absorbed
```

## ③ 压缩

- 改动 260 个条目文件；按 base `7fa943a5` 逐条比对：合计 **省 41 624 B**（这 260 个文件
  355 722 → 314 098 B）。
- 另新增 1 条：`tooling/verify-facts-list-file-是逐字路径…`（1321 B）——批量核验时踩到的
  真坑（带尺寸列的 list-file 会让 `verify-facts.py` 静默变成「0 文件全绿」），属本卡副产物。
- 每个批次的 `verify-facts` 都当场跑过；最终又对 255 个压缩文件整体复跑一次。
- 只删过程铺垫 / 重复叙述；Saw 的可观测事实、Why 的一条根因、Fix 的改法+文件/commit、
  Lesson 的可复用判断保留。反引号 token、7+ 位 hex、`c_xxx` 卡号、标题行、语言一律不动。

## 验收

**A) 体积闸** — `bash scripts/weight.sh | grep '^docs/pitfalls'`：
`docs/pitfalls  521052  2799  533500  ok` → STATUS ok 且 ≤524000（目标线也满足，余 2948 B）。

**B) 事实不丢** — 复用 `docs/evidence/c_snscbi/verify-facts.py`（base `7fa943a5`）。
把 ② 的 5 个「按要求删掉死引用」的文件排除后，其余 255 个压缩文件整体复跑：

```
OK: 255 个改动文件、3918 个事实 token 全部仍在；结构与五弹齐全
```

含那 5 个的完整清单（260 个 .md）结果：

```
OK/缺项统计：260 个改动文件、4004 个事实 token；5 个文件报缺，缺的 token 全部是 ② 里
按卡面指令删掉的死引用本身，其余 0 缺失：
  config-precedence/…：internal/config/rawwait.go（拼错文件名 → 改正为 rawwrite）
  deepseek-api/reasoning-effort-…：internal/tools/think/think.go:bumpEffort（工具已退役）
  go-language/deepseek-http-5xx-…：FIM（工具链已退役，见 ①）
  release-upgrade/changelog-…：internal/drive/changelog.go / scripts/deploy.sh（不在本仓）
  tooling/go-s-time-parseduration-…：cmd/seek/skill_query.go:cmdSkillStats（已迁 internal/skillcli）
```

即：除了「本来就要删掉的死引用」，没有第二个 token 丢失。这是 ② 与 B 的语义冲突点——
按卡面 ② 的复核命令要求，那些字符串必须消失；B 的意图（压缩时不静默丢事实）仍成立。

人工抽读 25 条（中英各半，覆盖 acp-editor-headless-lanes / agent-loop / ci-gates /
config-precedence / eval / hook-memory / llm-provider-quirks-m6 / tooling / tui /
web-frontend-asset-plane / worktree-windows），逐条确认 Saw/Why/Fix/Lesson 四弹俱全。
另做一轮机器体检：按 bullet 逐条比对 `git diff` 的前后长度，把压缩后不足原 55% 的
24 条逐条读原文，补回被削掉的承重句（`edit` 工具 Aider 对照、CSP 拒 style 的签名、
chooser 的「宁可 cancelled 不可伪造」、pricing 页覆盖漂移、±9KB 抖动史等 12 处）。

**C) 格式与全量**
- `bash scripts/pitfalls-count.sh --check` → `pitfalls-count: OK`；`live=443 absorbed=17
  sections_with_entries=37, rollup rest=314`（开工 444/15，① 的 −2/+2，另新增 1 条）。
- `bash scripts/verify-doc-budgets.sh` → `verify-doc-budgets: 1 document(s) within budget`。
- `go test ./...` → 全绿（纯文档改动）。

**eval/run.sh 不适用**：本卡 diff 只含 `docs/pitfalls/**` + `docs/evidence/c_yu7tfy/`，
无代码路径，eval 用例的输入面（prompt + 工具面）零变化。

## 疑点登记（本卡不裁决）

1. 卡面基线 559563 与开工实测 563376 差 3813 B —— 见上表，base 多了 2 条（`c_o4v4h7` 合并）。
2. `c_snscbi/evidence.md:11` 记「收工 521401B ok（合并 8b841c52）」，而在 `8b841c52` 的
   detached worktree 上实测 541717 B。差 20 KB 未查明（可能是该卡读的是合并过程中的中间
   提交，或 11-26 c_bohzri 改 weight.sh 口径之前/之后的读数）。**本卡按卡面实测 541717 连线
   之外的实际读数（563376）作基线**，不改那张卡的账。
