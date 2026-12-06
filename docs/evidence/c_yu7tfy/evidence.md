# c_yu7tfy 证据：docs/pitfalls 超预算 —— 下沉 + 修死引用 + 压高段

日期 2026-12-03。分支 `drive/c_yu7tfy`，开工 base = `7fa943a5`（Merge branch 'drive/c_o4v4h7'）。

## 读数（`bash scripts/weight.sh | grep '^docs/pitfalls'`）

| 时点 | BYTES | LINES | STATUS |
|---|---|---|---|
| 卡面基线（2026-12-03 实测） | 559563 | 2800 | over +26063 |
| 本 worktree 开工实测 | 563376 | 2814 | over +29876 |
| 收尾前一轮 | 518003 | 2793 | ok |
| 补回被压掉的承重句 + 1 条新条目 | 520728 | 2799 | ok |
| 收工（再补 3 处 Ref/Reason 回补） | 521052 | 2799 | ok |
| 返工第 1 轮：10 条英文条目按 base 英文原文重压（+ 4 处承重句回补） | 523377 | 2799 | ok |
| 返工第 2 轮：3 条承重句回补（list-file 之外的残余核） | 523491 | 2799 | ok（≤524000，余 509 B；对 533500 预算余 10009 B） |
| 第 2 轮之后续压中段（29e960c4…fc27848f，HEAD=fc27848f，工作树干净） | 523466 | 2785 | ok |
| **收尾复读：merge main 后（09cf9277，main 带进 1 条新条目）** | **525835** | 2792 | **ok**（对 533500 预算余 7665 B） |

> 收尾复读（2026-12-06，主会话）：下文 §返工 里的 523491 / f3515071 等读数是**返工第 2 轮
> （f6332175）当时的历史读数**，之后分支又续压了 15 个提交并合入 main，以上表最后一行为准。
> 验收 A 要求 STATUS ok 且 BYTES ≤ 524000（卡面写的是「留 ≈9.5KB 给后续新条目」的目标线）。
> 分支自身（fc27848f，合入 main 之前）读数 523466，满足；合入 main 之后读数 525835，超出
> 524000 共 1835 B。超出的部分来自 main 侧这一窗口新增的 1 条条目
> （web-frontend-asset-plane/前端源体积超线时先分桶注释……），不是本卡的改动。这一点留给验证判读。

返工后比 521052 涨 2325 B —— 语言还原成英文必然比中文长（CJK 一字换回英文 ≈ 2–3 B），
这是修红线的代价，不是新膨胀：重压时同步回补了 4 处先前被削掉的承重句
（gofmt 的「全红是环境形状不是代码缺陷」、别名日落的「picker/状态栏最后才想到」、
v4.1 的「旧 id 会话走 unknown-model 处理」、inline-mode 的「gh/gemini 也这么跑」）。
更关键的是 8 条已回到与 base 逐字节等长（见 §返工「改动清单」），它们不再有压缩空间却被
英译中坑了一次——红线优先于省字节。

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

- 改动 255 个条目文件（其中 3 个是 base 里没有的新文件：2 条 FIM 下沉件 + 1 条本卡新条目）。
  以 base `7fa943a5` 逐条按字节比对可比的 252 条：**344 857 → 305 558 B，合计省 39 299 B**。
  （返工轮把 10 条英文条目从中文还原成英文，净涨 ≈2.4 KB，所以比首轮的省幅小一点。）
- 另新增 1 条：`tooling/verify-facts-list-file-是逐字路径…`（1321 B）——批量核验时踩到的
  真坑（带尺寸列的 list-file 会让 `verify-facts.py` 静默变成「0 文件全绿」），属本卡副产物。
- 每个批次的 `verify-facts` 都当场跑过；返工轮又对全部 255 条整体复跑一次（结果见 §验收 B）。
- 只删过程铺垫 / 重复叙述；Saw 的可观测事实、Why 的一条根因、Fix 的改法+文件/commit、
  Lesson 的可复用判断保留。反引号 token、7+ 位 hex、`c_xxx` 卡号、标题行一律不动。
- **语言：初版这一条说的是「一律不动」，与事实不符，已返工修正。** 首轮压缩把 10 条英文条目
  （acp-session-load、custom-sessionupdate、compact-rescue、a-benign-log-line、peak/off-peak、
  reasoning-content-rule、a-hook-registered、zhipu-bills 的 Saw 段、tui batch picker 的 Saw 段、
  reasoning-effort 部分）压成了中文，踩了 c_snscbi 定的红线。返工轮已按 base 英文原文逐条重压，
  这些条目现在 CJK=0（见 §返工第 1 轮）。

## 返工第 1 轮（2026-12-03，独立验证判「B 事实不丢」存疑）

验证侧的疑点：约 10 条**英文条目**被压成了中文（标题仍是英文），踩了 c_snscbi 的结构口径
「英文条目不得被译成中文」；而 evidence 旧版声称「语言一律不动」与 diff 不符。

**怎么查齐的**（三个只读脚本，都在 `/tmp` 下，不写仓库文件）：

1. 按字段而不是按整文件比对——`Saw/Why/Fix/Lesson/Refs` 逐行看 base 的 CJK 与英文词数，
   新文里 CJK>15 或英文词 < base 一半 → 记可疑。这一遍把 10 条里 9 条抓齐。
2. 整文件口径（base 的 CJK 为 0、新文 CJK>0）复核 → 13 条，其中 3 条是最新一次提交里
   刚回补的承重句带来的（`tooling/go-s-time`、`go/slash-menu`、`hook-memory/terminal-lifecycle`
   的 Refs 括注），属于同一条红线的残留，一并还原。
3. 反向口径（base 中文为主、新文英文词暴涨）→ 0 条，确认没有反向改写。

**改动清单**（逐条对 base `7fa943a5` 的字节差，`git cat-file -p` 原始字节）：

| 条目 | 首轮错在哪 | 返工做法（Δ 字节 vs base） |
|---|---|---|
| `deepseek-api/deepseek-s-peak-off-peak-…` | 四段全中文 | 回 base 英文原文重压（-4） |
| `tui/batch-ask-user-picker-…` | 全中文 | 回 base 英文原文（同字节数，Lesson 里一个句号改分号） |
| `ci-gates/a-benign-log-line-…` | 全中文 | 回 base 原样（与 base 逐字节相同，已不在 diff 里；`sub-60-row` 在） |
| `hook-memory/a-hook-registered-…` | 全中文 | 同上（-44） |
| `agent-loop/compact-s-own-rescue-…` | 全中文 | 回 base 原样（`− output reserve`、`elision note` 在） |
| `acp-editor-headless-lanes/custom-sessionupdate-…` | 全中文 | 回 base 原样（`\`json:…\`` 的反引号转义在） |
| `deepseek-api/reasoning-content-rule-…` | 全中文 | 回 base 原样（`api-docs` 指南链接在） |
| `acp-editor-headless-lanes/acp-session-load-…` | Saw/Why/Fix/Lesson 中文 | 回 base 原样 |
| `llm-provider-quirks-m6/zhipu-bills-…` | Saw/Why/Fix/Lesson 中文 | 回 base 原样（2026-11-18 实测日期在） |
| `deepseek-api/reasoning-effort-…` | Fix/Refs 中文 | 改回英文，保留 `3f8c6ba3` + think 退役说明（-64） |
| `tooling/zero-hits-for-the-old-path-…` | Refs 括注 + `与` 连接词 | 回 base 原样 |
| `tui/inline-mode-drift-…` | 承重句被削（并非翻译） | 补回 base 的完整 Saw/Why/Fix/Lesson（-51） |
| `go/slash-menu-status-bar-…` | Refs 括注中文 | 回英文 + 补「instead of printing…」（-5） |
| `hook-memory/the-terminal-lifecycle-…` | Saw 的 `(card c_xt6ql7) 两例：` | 回 base 原样 |
| `ci-gates/gofmt-gate-…` | 承重句被削 | 补回「全红=环境形状」与「repo blobs are LF」（-494） |
| `deepseek-api/provider-model-alias-sunset-…` | 承重句被削 | 补回「picker/状态栏最后才想到」（-109） |
| `deepseek-api/v4-1-launch-…` | 承重句被削 | 回补「旧 id 走 unknown-model 处理」（-83） |
| `config-precedence/load-save-round-trip-…` | Refs 带一段自述（② 之外的多余） | 只留 ② 要求的改写（-72） |
| `release-upgrade/changelog-…` | Refs 中文解释（② 指定）+ Why 冗词 | 压成英文短句，保留「两处实现都在 butler 仓」（-18） |
| `tooling/go-s-time-parseduration-…` | —（② 指定改法） | Refs 换死引用（+3，见「遗留」） |

注意：有 8 条回到 base 原文后大小与 base 一致（a-benign-log-line / compact-rescue /
custom-sessionupdate / zhipu-bills / reasoning-content-rule / acp-session-load / zero-hits /
terminal-lifecycle，其中 7 条因此**不再出现在 diff 里**）——那是首轮唯一改动就是英译中，
还原即归位。其余条目的字节差在 `git cat-file -p` 原始字节口径下也一律 ≤ base，
audit-extra 的「不膨胀」检查全过。

**修复后复核**（三条口径全过，脚本只读、不写仓库）：

```
被翻译(CJK 0 -> >20)            : 0
base 英文为主而 CJK 增长        : 0
base 中文为主而英文词暴涨       : 0
语言字段级复核（按 bullet）      : 仅 1 条 `release-upgrade/changelog-…` 的 Refs 从 0→21 CJK
```

最后那 1 条是**有意为之**：卡面 ② 明确要求 Refs 写「机制在 butler 仓，本仓只钉 wire format
约定」，原文的 `internal/drive/changelog.go` / `scripts/deploy.sh` 必须消失。该条 base 就是
中英混排（CJK 200），Refs 换成中文解释属于 ② 的指定改法，不是英译中。

**遗留（如实登记，不改）**：`tooling/go-s-time-parseduration-…` 比 base 大 3 B —— 唯一变化是
Refs 从 `cmd/seek/skill_query.go:cmdSkillStats` 改成 `internal/skillcli/query.go:cmdSkillStats`，
新路径字符多 3 个。这是 ② 的指定改法（死引用必须换掉），不是压缩失败。

另有 2 类残余（本返工轮**只修语言**，不在其范围，如实登记备下轮）：

- `audit-extra.py` 的「裸标识符 / 整数 / 单位数值」维度仍有 **61 行命中、合计 100 个 token**
  （逐 token 复算：`git cat-file -p` 原始字节对当前文件）。分布与性质：
    - 约 60% 是日期/编号被改写成别的形态后 `2026`/`11`/`25` 这类分段整数「消失」——假阳性；
    - 约 25% 是尺寸/几何细节（`16px`、`390px`、`740px`、`64px`、`100 KiB`、`2.2s`…）
      随句子被删；
    - 少数是真丢的符号：`-32601`（丢负号）、`±20KB`（丢 `KB`）。
  这一维度是 c_snscbi 的**补充核**，不是本卡验收 B 的三类（反引号 token / 7+ hex / `c_` 卡号），
  该三类在返工轮复跑为 0 缺失。而本卡只剩 509 B 到目标线（524000），把 100 个 token 全部
  回补必然越线——按卡面「压到闸绿即止」，这里只登记、不动手；清零请另开一轮（或接受
  目标线内的分批回补）。
- `docs/evidence/c_snscbi/verify-facts.py` 与 `audit-extra.py` 都是**会写盘**的一次性脚本
  （分别写 `facts-report.txt` / `audit-extra.txt`，两者都被 git 跟踪）。本轮为避免改动
  已跟踪文件，用的是拷到 `/tmp` 后把输出目录改指 `/tmp` 的只读副本；仓库里这两份报告
  未被修改。


## 返工第 2 轮（2026-12-03，验证侧判「内容已修好、4 个文件未提交」）

验证侧结论：5 项中 4 项过，待决项只是工作树有 4 个文件未提交（含 3 条承重句回补）。
本轮只做「提交化 + 读数对齐」，译中/压字节的行为一律没再做：

| 文件 | 回补的承重句 | Δ 字节 |
|---|---|---|
| `acp-editor-headless-lanes/acp-configoptions-…bare-string…` | Why 里恢复 `unknown methods stay -32601` | +29 |
| `acp-editor-headless-lanes/declaring-a-capability-…` | Saw 里恢复 `（该类 ±20KB 区域 elicitation 0 命中）` | +49 |
| `go/child-process-steals-dev-tty-…` | Why 里恢复 `（Esc → cancelStream → ctx.Done）` | +36 |

（Δ 对上一提交 `f3515071` 的单行差，三者合计 +114 B —— 523377 → 523491。）

三条都是 c_snscbi「被删掉的可观测事实要回补」的直接后果：`-32601` 与 `cancelStream` 都在
现存代码里（`internal/acp/server.go` 的 `replyErr(-32601)`、`internal/tui/commands.go` 的
`m.cancelStream()`），不是记忆型细节。`±20KB` 的 `KB` 是 audit-extra「单位数值」维度此前
登记的真丢符号之一，顺手在这条里补上，未扩面。

复跑（本轮的机械核验，全部只读）：

```
bash scripts/selftest.sh weight  → docs/pitfalls  523491  2799  533500  ok
bash scripts/pitfalls-count.sh --check → pitfalls-count: OK（live=443 absorbed=17）
bash scripts/verify-doc-budgets.sh → 1 document(s) within budget
go test ./... → 全绿
```

`verify-facts.py` 这次仍用 `/tmp` 下的只读副本（`OUT_DIR` 指 `/tmp`）。先只跑本轮改的 3 条
（base `7fa943a5`）：`OK: 3 个改动文件、49 个事实 token 全部仍在；结构与五弹齐全`；
提交后又按 `git diff --name-only 7fa943a5 -- docs/pitfalls` 生成的 255 条清单整体复跑一次，
结果与第 1 轮完全一致（8 行问题 + 5 条缺 token，全部是 ② 指定删掉的死引用本身 + 3 条
base 不存在的新文件，没有新的缺失）。

`bash scripts/verify-doc-budgets.sh` 在本车道可以跑通（返回 0），与第 1 轮验证侧的
「not-in-lane」说法不同：它只读、不写盘，白名单放行；上面那条读数就是本轮实跑的。

## 验收

**A) 体积闸** — `bash scripts/weight.sh | grep '^docs/pitfalls'`（返工第 2 轮复跑）：
`docs/pitfalls  523491  2799  533500  ok` → STATUS ok 且 ≤524000（目标线也满足，余 509 B）。

**B) 事实不丢** — 复用 `docs/evidence/c_snscbi/verify-facts.py` 的只读副本（base `7fa943a5`，
把 `OUT_DIR` 指向 `/tmp`，不写仓库里那份已跟踪的 `facts-report.txt`）。
排除 ② 里「按要求删掉死引用」的 5 个文件后，其余 250 条整体复跑（其中 247 条可与 base 对比，
另 3 条是 base 里没有的新文件：2 条 FIM 下沉件 + 1 条本卡新条目）：

```
base=7fa943a5 list=/tmp/list250.txt checked=247 facts=3779
3 条 = 「基线里没有此文件（新增条目，跳过）」= 2 条 FIM 下沉件 + 1 条本卡新条目
其余 247 条：0 缺失，结构与五弹齐全
```

含那 5 个的完整清单（255 个 .md，返工轮实测）结果：

```
文件名列表 = 255；3 条在 base 不存在（2 条 FIM 下沉件 + 1 条本卡新条目）—— 故 checked=252、facts=3865
其中 5 条报缺，缺的 token 全部是 ② 里按卡面指令删掉的死引用本身，其余 0 缺失：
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
