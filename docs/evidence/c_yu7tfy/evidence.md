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
| 收尾复读：merge main 后（09cf9277，main 带进 1 条新条目） | 525835 | 2792 | ok（对 533500 预算余 7665 B；**超出 524000 目标线 1835 B**） |
| 返工第 3 轮开工：再 merge main（9e422b8f，main=`dbd70543` 又带进 2 条新条目 4061 B） | 529896 | 2805 | ok |
| ① 回补 7 条 + ② 下沉 legacy-aliases（9dd68d0a） | 529293 | 2799 | ok |
| Refs 去重 74 条（d70dc9c1） | 526643 | 2797 | ok |
| 再下沉 2 条 + Refs 去重续 2 条（a16c75fe） | 524357 | 2785 | ok |
| Refs 去重续 31 条（2b64558a） | 523359 | 2785 | ok（≤524000，余 641 B） |
| 抽读回补 3 处（c00d064d） | 523492 | 2785 | ok（≤524000，余 508 B） |
| 独立审查后：再 merge main（10d948b7，main=`f7141b8d` 只改 `.gitignore`，读数不变） | 523492 | 2785 | ok |
| **收工：审查应修 2 个 Refs 符号 + 因果句回补 3 处（d4618723 = docs/pitfalls 终态）** | **523677** | **2785** | **ok（≤524000，余 323 B；对 533500 预算余 9823 B）** |

> 收尾复读（2026-12-06，主会话）：下文 §返工 里的 523491 / f3515071 等读数是**返工第 2 轮
> （f6332175）当时的历史读数**，之后分支又续压了 15 个提交并合入 main，以上表最后一行为准。
> 验收 A 要求 STATUS ok 且 BYTES ≤ 524000（卡面写的是「留 ≈9.5KB 给后续新条目」的目标线）。
> 分支自身（fc27848f，合入 main 之前）读数 523466，满足；合入 main 之后读数 525835，超出
> 524000 共 1835 B。超出的部分来自 main 侧这一窗口新增的 1 条条目
> （web-frontend-asset-plane/前端源体积超线时先分桶注释……），不是本卡的改动。这一点留给验证判读。
>
> 返工第 3 轮（2026-12-06）：上表后 8 行是本轮。525835 是对 main=`3e6302c3` 的读数；执行期间 main
> 两次前进——先到 `dbd70543`（带进 4061 B 新条目），收尾前又到 `f7141b8d`（只改 `.gitignore`）——
> 所以本轮两次 merge main，从 529896 起压，收工读数 523677 对 main=`f7141b8d` 成立
> （`dbd70543`..`f7141b8d` 不动 docs/pitfalls，verify-facts 两个基线结果相同；详见 §返工第 3 轮）。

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

## 返工第 3 轮（2026-12-06，主会话复核后重开）

复核点名：`f6332175` 之后的续压删掉了 5 个反引号 token，并削掉三处「为什么」。本轮按 main 版原文
回补，并把体积压回 ≤524000。**四段正文只做了回补，一字未删**——本轮的减重全部来自下沉与 Refs 去重。

**开工先发现的事：main 是移动靶。** 重开时 main=`3e6302c3`（已在分支里，读数 525835）；执行期间
共享 checkout 又合入 3 张卡（c_xghkv5 / c_c26s26 / c_uolixi），main 前进到 `dbd70543`，带进 2 条
新条目（`cancels-map-keyed-by-sessionid…` 2604 B、`a-new-enum-value…` 1457 B，合计 4061 B；未改
任何既有条目）。验收 A 写的是「在已合入 main 的分支上量」，所以先 `git merge main`（9e422b8f，
无冲突）再动手：起点读数是 529896 而不是卡面的 525835，要减的量从约 2.1 KB 变成约 5.9 KB。
收尾前 main 又前进到 `f7141b8d`（只改 `.gitignore`），再 merge 一次（10d948b7），读数不变。

### ① 回补（共 15 处 / 14 条，全部按 main 版原文）

**点名清单（7 条，+607 B）**

| 条目 | 回补内容 | Δ B |
|---|---|---|
| `tooling/jq-without-input-files…` | sibling trap 整句（`map(.case)` / `Cannot index string with string "case"`） | +83 |
| `web-frontend-asset-plane/tolocalestring-是环境态…` | Fix 的调用点清单（侧栏/会话元信息/`@` 候选/子代理/记忆/统计下拉/趋势 tooltip 与 x 轴） | +91 |
| `web-frontend-asset-plane/SSE 测试里 t.Cleanup…` | `t.Cleanup` → `t.Cleanup(resp.Body.Close)` | +17 |
| `deepseek-api/reasoning-content-rule…` | `StripReasoningContent` → `pkg/deepseek.StripReasoningContent` | +13 |
| `lane-guards-refusal-wording/策略的默认姿态属于车道…` | Why 的论证：ACP 人就在编辑器里（push 常是用户当场指令），goal/autopilot 才是无人值守 | +99 |
| `setup-wizard-provider-menu/tty-means-isatty…` | Why：字符设备只回答「是不是按字节流访问」，不回答「有没有人在敲键盘」；PTY 和 /dev/null 在这一位上完全一样 | +153 |
| `llm-provider-quirks-m6/网关下线…410…` | Why：厂商给的自救指令被当成不可恢复的故障——订阅池周级翻新，保存了几周的会话必然踩到 | +151 |

tty 与 410 两句卡面写的是「酌情补」，都补了：它们各自是那条的根因句，缺了 Why 只剩现象。

**抽读 / 扫描 / 独立审查时另找回的（8 处，+318 B）**

| 提交 | 条目 | 回补内容 | Δ B |
|---|---|---|---|
| c00d064d | 410 条目 Fix | （并把 run.model 重指，否则之后每个 turn_end 的 $ 都按旧卡算）——why 从句 | +81 |
| c00d064d | `agent-loop/compact-s-own-rescue…` Fix | elision note in the prompt——返工第 1 轮 evidence 记过它在，实际已不在（非反引号 token，verify-facts 抓不到） | +28 |
| c00d064d | `agent-loop/every-mismatched-finish…` Fix | productive turns reset——硬停闸的行为事实 | +24 |
| d4618723 | `tui/long-streaming-replies…` Fix | Floor 4 because higher floors re-enable the overflow.——`internal/tui/view.go:350-354` 的注释同义 | +54 |
| d4618723 | `web-frontend-asset-plane/placeholder-不计入-textarea…` Why | 桌面 740px 内容宽一行放得下，所以只有手机宽中招。 | +70 |
| d4618723 | `filesystem/attributing-a-failure-to-the-sandbox…` Fix | (127 also means "command not found")——`internal/tools/bash/sandboxhint.go:40` 同义 | +37 |
| d4618723 | `eval/a-extractive-scorers…` Refs | 补回去重时误删的 Refs 组 `runner.sh`（`FACTS`）里的 `FACTS`（见 §独立审查） | +13 |
| d4618723 | `transcript-analysis-offline-metrics/committed-metric-snapshots…` Refs | 补回去重时误删的 Refs 组里的 `analyse`（见 §独立审查） | +11 |

回补前逐处对过现存代码。有一处**查过之后没有补**：attributing-a-failure 同句里被削的
「since its stderr can carry an errno phrase」——现行代码给「先判 runner failure」的理由已经换成
另一条（`sandboxhint.go:163-165`：the more serious reading / the worse lie），补回去会是过期理由。

### ② 减重（合计 −6219 B）

| 动作 | 对象 | Δ B |
|---|---|---|
| 下沉 | `deepseek-api/deepseek-legacy-aliases-deepseek-chat-deepseek-reasoner-sunset-2026-07-24`（1210 B） | −1210 |
| 下沉 | `ci-gates/hand-maintained-counts-drift-silently-…`（1104 B） | −1104 |
| 下沉 | `git-merge/派生生成块的合并冲突不能「挑一侧」…`（1078 B） | −1078 |
| Refs 去重 | 107 条（74 + 2 + 31）；其中 2 个误删符号后已回补（+24，计在下面的「审查后」里） | −3752 |
| 回补 | 点名 7 条 / 抽读 3 处 / 审查与扫描后 5 处 | +607 / +133 / +185 |

**下沉依据**（三条的 Fix 今天都无法执行；正文逐字搬进 `absorbed/`，只加标题前缀与已吸收指针）：

- `deepseek-legacy-aliases…`：标题主语 `deepseek-chat` / `deepseek-reasoner` 两个别名——服务端
  2026-07-24 下线；客户端常量 `ModelChat`/`ModelReasoner` 随 `6e30cd5f`「remove retired
  deepseek-chat/reasoner aliases」删除；条目里写的继任默认 `ModelV4Flash` 又随 `a978e918`
  「collapse the registry to deepseek-flash — retire the V4 ids entirely」退役。现状：
  `git grep 'ModelChat\|ModelReasoner\|ModelV4Flash' -- ':!docs'` 零命中，`pkg/deepseek/types.go`
  只剩 `ModelV41Flash`，`ShouldEnableThinking` 仅对它为真——条目 Fix 里「Constants remain …
  `ShouldEnableThinking(ModelReasoner)` still returns true」已不成立。活形态在
  `provider-model-alias-sunset-dates-silently-orphan-string-literal-references.md` 与
  `v4-1-launch-retired-model-ids-keep-answering-…`。
- 另两条（计数生成块）：Fix 都指向 `docs/pitfalls.md` 头部生成块与
  `scripts/pitfalls-count.sh --write`。`ca6f46a8`（2026-11-20）的提交信息原话：「Replaces the
  generated-block machinery … no --write, no stored counts, no header block for two branches to
  conflict over」。现状：脚本只剩 report / `--check` / `--selftest`（`--write` 只出现在头注释的
  「已删除」说明里），`docs/pitfalls.md` 是静态桩，全仓无其它 `: BEGIN` 生成块标记。
- 同族但**没有**下沉的 `deepseek-reasoner-without-thinking…`：别名虽已退役，它规定的判据
  `ShouldEnableThinking` 与 `runTurnDeepSeek` 的接线仍在（只是成员换成了 `ModelV41Flash`），
  属「机制仍活、事实过期」，按 README「fix 落地而约束仍成立的不算吸收」留在 live。

搬运口径的精确说法：三条的 Saw/Why/Fix/Lesson 四段与下沉前的分支版本逐字节相同；后两条的
Refs 行在下沉的同一轮还做了去重（删的符号都在各自正文里逐字出现）。

**Refs 去重的口径**：Refs 是可选的导航行；条目正文已经逐字写到的路径 / 符号，Refs 里再列一遍
只是重复。只动 `- **Refs**` 行，两种形态——① 独立的指针项（单个反引号 token）正文已有 → 去掉；
② 「`文件`（`符号`/…）」组里正文已有的符号从括号里去掉，文件路径留着。正文 = 整条目去掉该
Refs 行。四段正文一字未动；2 条的 Refs 整行变空后删除。去重脚本先 dry-run 逐条看过再 apply；
三批跑完后复跑均为 0 候选（口径内穷尽）。

**为什么选这两类减重而不是续压正文**：返工的起因正是续压削掉了承重句；前几轮「删连接词」的
边际收益只有每条 20–30 B，要凑 5.9 KB 得再动约 200 条正文。下沉（每条 ≈1.1 KB）和 Refs 去重
不碰任何一句 Why / Lesson。

### 独立审查（异模型只读审本轮 diff，`9e422b8f..5d529fdc`）

收尾前让一个不同档位的快速模型独立审了本轮 diff，六项核查它都自己跑了一遍：四段正文是否被动
（只有点名回补 + 同文搬家）、回补是否忠于 main（字符级比对，10 处全部是 main 原文子串、零夹带）、
三条下沉的提交与 grep 证据、Refs 去重逐条读 27 条、语言红线、evidence 数字。结论：无阻断，
「这轮 diff 能交」，3 处应修——

1. **Refs 去重的 2 个假阳性**（已修，d4618723）：脚本按「子串」判正文已有，把 `FACTS`（正文里
   只出现在 `NO-FACTS-AVAILABLE` 这个字符串里）和 `analyse`（只是散文词 analyser 的一部分）
   误判成重复。两个符号按 main 版原文补回 Refs 组。随后改用**整词口径**（标识符边界 + 不粘连
   连字符）把去重删掉的 token 全量重扫：修前 155 个里违例 2（即上述两个），修后 153 个里违例 0。
2. **evidence 计数笔误**（已修）：verify-facts 的缺失 token 写成了 9 个，实为 8 个。本文件的初稿
   与提交 5d529fdc 的提交信息里都写过「9 个」，以本节为准。
3. 两处可选措辞（已采纳）：下沉「正文逐字」的精确口径（见上）；absorbed 里两条的 Refs 仍指向
   `docs/pitfalls.md` §Status——该节已不存在，但 absorbed 层按设计内容冻结，不改。

### 机械核验（docs/pitfalls 终态 = d4618723，base = main `f7141b8d`）

```
python3 docs/evidence/c_snscbi/verify-facts.py main <list>   （/tmp 只读副本，OUT_DIR 指 /tmp）
  list = git diff --name-only --diff-filter=AMR main HEAD -- docs/pitfalls   → 381 条路径
  # base=main checked=375 facts=5541
  12 个文件 = README（结构误报 2 行）+ 6 个新路径「基线里没有此文件」（5 条 absorbed 下沉件
        + 1 条本卡新条目）+ 5 条报缺，共 8 个 token，全部是卡面 ② 指定删掉的死引用：
    internal/config/rawwait.go（拼错文件名 → 改正为 rawwrite）
    internal/tools/think/think.go:bumpEffort（工具已退役）
    FIM（工具链已退役，见 ①）
    internal/drive/changelog.go / :changelogAppend / scripts/deploy.sh / :changelog_promote（不在本仓）
    cmd/seek/skill_query.go:cmdSkillStats（已迁 internal/skillcli）
  → 除 ② 之外零缺失
```

另做一层 verify-facts 覆盖不到的核对（同一事实类扩到 7 类：反引号 / hex / 卡号 / 裸点路径
标识符 / 下划线标识符 / 带单位数值 / 2 位以上整数），把返工前（8c47c656）与现在逐条对 main 比：

```
共有条目 444 条：本轮新增缺失 0
本轮回补：反引号 5 个（即复核点名的 5 个）+ 裸标识符 2 个（deepseek.StripReasoningContent、run.model）
          + 下划线标识符 1 个（turn_end）+ 整数 1 个（127）+ 带单位数值 1 个（740px）
既有残余（非本轮）：裸标识符/数值口径对 main 仍缺 108 个 token（dot 15 / int 68 / unit 20 / snake 5，
          分布在 53 条）——开工前是 113 个 / 56 条
```

每个提交单独跑过 verify-facts（批 1：7 文件 129 token；批 2：74 文件 1083；批 3：4 路径；批 4：
31 文件 602；批 5：3 文件 81；批 6：5 文件 52），缺失都只有上表那 8 个死引用里的对应项。
批 2/4 另跑裸标识符 / 数值 / 标题 / 末尾换行 / 语言 / 不膨胀复核（对上一提交）：0 问题；
批 3 的 2 个改动文件同样 0 告警，2 个 absorbed 新路径不在该脚本比对范围。

### 人工抽读（13 条，中 7 英 6，逐条对 main 版）

中文：410 条目、tty 条目、lane-guards、SSE t.Cleanup、toLocaleString、断点一换方位文案、placeholder。
英文：jq-without-input-files、reasoning-content-rule、flag-default、compact-s-own-rescue、
macos-bash-3-2-has-no-mapfile、every-mismatched-finish。

结论：13 条的 Why 都还载着根因（410：两层预算各漏一半 + 订阅池周级翻新；tty：字符设备判据答非所问；
lane-guards：共用一张写死的表 vs 在场是车道属性；SSE：defer 先于 Cleanup；断点：字符串钉证不了
布局；compact-rescue：救援路径自己放不进窗口；placeholder：scrollHeight 不含 placeholder……），
Lesson 的可复用判断都在。抽读撞见的前几轮残余见 ① 的第二张表（c00d064d 的 3 处）。

抽读只能撞见抽到的那几条，所以又把 main 版里**带因果标记**的句子（because / otherwise / since /
否则 / 所以 / 因为…）逐条对到现版本，覆盖不足的共 22 句，逐句读后分三类：已用别的措辞保留的
（如 410 Lesson 的「否则互相指向的 410 让 agent 无限自转」）不处理；属于过程记录的（卡面范围、
返工说明）不处理；真被削掉的 why 从句 3 处，已按 main 原文补回（d4618723）。

### 本轮只登记、不动手

1. **读数对 main=`f7141b8d` 成立，余量 323 B。** main 在本卡执行期间前进了两次；验证与合并时
   若 main 又带进新条目，合并后的读数按新增字节数上移。
2. 前几轮压缩留下的**事实级**削句（不是 why 从句）仍在，例如 long-streaming 的「the guard covers
   content deltas, ToolDelta, and folded-tail reasoning」与 Lesson 里的「Compromise: live shows
   multiple `▸ seek` blocks vs replay's one」、断点一换的「超长选项…235px 还会把面板头撑出横向溢出」。
   它们不在复核点名范围，余量也不够逐条回补；连同上面的「108 个裸 token」一起留给下一轮决定。
3. `tui/mouse-drag-to-select-did-nothing.md` 的 `Update (alt-screen era)` 段写着「mouse capture is
   back on」，与现行代码相反（`internal/tui/run.go:33`：No `tea.WithMouseCellMotion()`）——事实
   已过期。README 允许「改旧条目修事实」，但不在本轮点名范围，留给主会话定。
4. Refs 去重的口径（Refs 不重复正文已逐字写到的指针）如果要变成长期约定，应写进 README 的
   Policy 一节（约 +90 B）——那是立规矩，留给主会话 / 人拍板，本轮没有改 README。
5. 同族多条（下张减法卡的候选；合并与否属编辑决定，需人拍板）：bash 3.2「多字节字符紧跟 $var」
   有 3 条（`tooling/` 2 条 + `web-frontend-asset-plane/` 1 条）；SSE 测试 `srv.Close()` 挂死有 3 条
   （`testing/` 2 条 + `web-frontend-asset-plane/` 1 条）。

## 验收（返工第 3 轮，docs/pitfalls 终态 = d4618723，main=`f7141b8d`）

**A) 体积闸** — `bash scripts/weight.sh | grep '^docs/pitfalls'`：
`docs/pitfalls  523677  2785  533500  ok` → STATUS ok 且 ≤524000（余 323 B；对 533500 余 9823 B）。
`bash scripts/selftest.sh weight` 车道实跑同一读数、rc=0。在已 merge main（`f7141b8d`，比上一轮
多带进 4061 B 新条目）的分支上量。对 main 的净变化：575269 → 523677（−51592 B）。

**B) 事实不丢** — verify-facts 以 main 为基线零新增缺失：缺失清单只剩卡面 ② 按要求删的 8 个死引用
+ README 结构误报 + 新路径跳过（完整清单见 §返工第 3 轮「机械核验」）。7 类事实对比：本轮新增缺失 0。
人工抽读 13 条（中 7 英 6）+ 因果句全量扫描（22 句逐句读）确认「为什么」没被压没，见 §返工第 3 轮
「人工抽读」。收尾前另做了一次异模型只读审查（无阻断；2 个 Refs 去重假阳性与 1 处计数笔误已修），
见 §独立审查。

**C) 格式与全量**
- `bash scripts/pitfalls-count.sh --check` → `pitfalls-count: OK`；`live=446 absorbed=20
  sections_with_entries=37`，rollup TUI=35 API=45 Go=50 rest=316（main 为 450 / 15：本卡下沉
  5 条 −5、新增 1 条 +1 → 446；absorbed 15 → 20）。`bash scripts/selftest.sh pitfalls-count` PASS。
- `bash scripts/verify-doc-budgets.sh` → `verify-doc-budgets: 1 document(s) within budget`（rc=0）。
- `go test ./...` → exit 0：106 个包 ok、7 个包 no test files、无 FAIL（在 d4618723 的树上实跑；
  d4618723 之后只改了本 evidence 文件）。`go vet ./...` → exit 0。
- eval/run.sh **不适用**：本卡 diff 只含 `docs/pitfalls/**` + `docs/evidence/c_yu7tfy/`，无代码路径，
  eval 用例的输入面（prompt + 工具面）零变化。

### 历史读数（返工第 2 轮，base `7fa943a5`，保留备查）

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
