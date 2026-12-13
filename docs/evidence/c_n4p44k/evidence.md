# c_n4p44k 手测记录：ACP plan-execute（Paseo 真机 + Zed 通道驱动）

日期 2026-12-13。分支 `drive/c_n4p44k`，开工 HEAD `49b817a2`（本记录随附的提交在其后）。
本卡 = c_ai7m6p 的收工遗留：plan-execute 只过了 e2e（脚本化后端），要在**真实客户端**上跑一遍。

## 0. 环境与被测二进制（先说清口径）

| 项 | 值 |
|---|---|
| 机器 / 系统 | mac-mini（无人值守），macOS 27.2.1，arm64 |
| 被测二进制 | `/Users/whyiyhw/.local/bin/seek` — `v0.15.2 · da32c49` |
| 分支 HEAD | `49b817a2`；`git diff da32c495..HEAD` **只含** `cmd/seek/acp_planexec_followup_e2e_test.go`（测试）+ 文档 + 本目录，**产品代码逐字节相同** |
| 因此被测面 | c_ai7m6p（`2518b24a` propose 批准进 plan-execute）与 c_zovzdr（`71dca4a4` load 不继承授权轴）**都在被测二进制里** |
| Paseo | `Paseo.app` 0.21.1，本机 daemon `ws://127.0.0.1:6767`；ACP 线上 `clientInfo={"name":"paseo","title":"Paseo","version":"0.21.1"}` |
| Paseo 能力 | `fs:false, terminal:true`，**无 elicitation** → 审批只能走 `session/request_permission` 兜底 |
| 模型 | DeepSeek（`SEEK_ACP_PROVIDER=deepseek`、`SEEK_ACP_MODEL=deepseek-flash`），真端点，非脚本化后端 |
| Zed | **本机未安装**（`/Applications`、`mdfind`、`~/Library/Caches/Zed` 均无客户端；`~/Library/Logs/Zed/Zed.log` 最后一条是 2026-06-25）→ Zed 二进制真机跑不了，见 §4 与写回交接 |
| Zed 通道 | 用自写 ACP 客户端（`scripts/acp-client-driver.mjs`）**按 Zed 的能力声明**（`elicitation.form=true`、`terminal=false`）驱动真二进制 + 真模型 —— 这不是脚本化 LLM 后端，是真人写的协议对端 |

权限姿态：所有 Paseo 运行 `SEEK_ACP_YOLO=0`（`Ask`，危险动作真弹审批）；
`SEEK_ACP_ASK_TIMEOUT` / `SEEK_ACP_PERMISSION_TIMEOUT` 按场景收紧（默认 120s / 8s，见各轮）。

**原始帧日志**（`SEEK_ACP_LOG`，逐帧、跨进程、带 pid）在 `/tmp/c_n4p44k-paseo/run*.log`（不入库）；
本目录 `logs/` 是 `scripts/extract-frames.py` 裁剪出的判据帧，可逐条对照下文时间戳。

## 1. Paseo（12 轮，真客户端 + 真模型）

每轮都是 Paseo daemon 起的 agent（`paseo run|send`，env 见上），审批由 Paseo 的
`respondToPermission(selectedActionId=…)` 选真实菜单项（`paseo-drive.mjs`）。

| # | 场景 | 日志 | 判据（可核对帧） | 结果 |
|---|---|---|---|---|
| ① | plan 模式 → propose → **approve（逐次）** → 写/读 | `paseo-1-approve-ask.log` | `set_mode plan`→`current_mode_update(plan)`；`request_permission ask-1`（kind=other，菜单 approve/approve_batch/adjust/cancel/seek:skip）→ answered `approve`；随后 `current_mode_update(default)` + `[plan: approved]`（**无** auto-approve 后缀）；step1 started → `wrote 9 bytes to …/ws/result.txt` → step1 complete → step2 read → `2/2 done`；`cat` 得 `OK-PASEO` | 过 |
| ①b | 同上，显式 `SEEK_ACP_YOLO=0` | `paseo-1b-approve-yolo0.log` | 同 ①（answer `approve`、`[plan: approved]`、`wrote 8 bytes`、2/2） | 过 |
| ①c | **approve（非 batch）下的逐次审批** | `paseo-1c-approve-percall.log` | approve → `[plan: approved]`；step1 started 后**out-of-cwd 写**弹 `perm-1`（allow_once/allow_always/reject_once/reject_always）→ `allow_once` → `wrote 11 bytes to …/out4/a.txt`（内容 `PER-CALL-OK`） | 过 |
| ② | **approve_batch：步内自动放行、complete 后复原** | `paseo-2-approve-batch.log` | approved(`(auto-approve-per-step)`) → step1 started(17:05:43.9) → **无任何 request_permission** 直接 `wrote 8 bytes to …/outside/out.txt`（`BATCH-OK`）→ step1 complete(17:05:46.1) → 下一次 out-of-cwd 写(17:05:47.1)**弹 `perm-1`** → `reject_once` → 工具结果 `permission denied: user declined write` | 过 |
| ③ | **取消（cancel 按钮）** | `paseo-3-cancel.log` | answered `cancel` → `plan` entries `[]`（清单清空）+ `current_mode_update(default)` + `[plan: cancelled]`；无文件落盘 | 过 |
| ④ | **非回答：超时**（`ASK_TIMEOUT=8`） | `paseo-4-nonanswer-timeout.log` | 17:09:23.456 弹 `ask-1`，客户端始终不回 → 17:09:31.456 `current_mode_update(default)` + `[plan: cancelled]`，17:09:32.535 应答 `{"outcome":"cancelled"}` | 过 |
| ⑤ | **session/load 后从零起步** | `paseo-5-session-load.log` | 新进程（pid 11243 vs 原 9496）`session/load` 17:11:18.856 → 应答 **`RESULT-modes {currentModeId: default}`**；回放 `plan` 清单（step completed）；新回合的 out-of-cwd 写**照弹** `perm-1`（无继承的 always-allow / 预批准）→ `reject_once`；再下一回合 `perm-2` → `cancelled`（120s 权限超时） | 过（c_zovzdr） |
| ⑤b | **load 不恢复 plan-execute / 步内预批准** | `paseo-8-load-no-preapproval.log` | 上一进程留下 `batch` 已批准 + step1 `in_progress` 的 transcript（回放帧里仍能看到那个 `in_progress`，那只是清单展示）；load（17:19:05.170）后 `RESULT-modes {currentModeId: default}`；第二回合 prompt **只要求用 write 写 p2、没有 plan(start)**，17:19:23 的 out-of-cwd 写**仍弹 `perm-1`** → `allow_once` → `wrote 10 bytes … AFTER-LOAD` | 过（设计如此：load 不恢复 PlanExecute，`preApproved` 因此不生效；本回合没有再 start 一个步，是干净的判据） |
| ⑨ | default 模式直接 propose→批准（D3） | `paseo-9-default-propose-d3.log` | **没有** `set_mode`，也没有任何 `current_mode_update`（wire 一直是 default，D3 要求不推送）；propose→`ask-1`→`approve_batch`；step1 started 后 out-of-cwd 写 `wrote 6 bytes … d3.txt`（`D3-OK`）→ step1 complete | 过（D3：不进 plan 也进 PlanExecute、批量步控生效） |
| ⑩ | 跨回合：预批准是否残留 | `paseo-10-live-turn-gate.log` | 第二回合 `plan(start,2)`（17:24:55.2）→ out-of-cwd 写**未弹审批**直接 `wrote 2 bytes c2.txt`；`plan` 帧带 `step 1 was still in_progress … reset to pending` 提示 | **判读见 §3 F3**：本轮因 prompt 自带 `plan(start)` 而重新上膛，不能证明/否定"跨回合残留" |
| ⑦ | 关卡"收回逐步预批准"（标称） | `paseo-7-turn-cancel.log` | 该轮**线上没有任何 `session/cancel` 帧**（15 帧 = initialize / session/new / set_mode / prompt / request_permission ×1 / session/update ×9，且 `_seek_turn_stop` 是 `end_turn`）→ 该轮没真取消，**不构成取证** | **不成立**（标称 ≠ 线上事实，见 §3 F2） |
| ⑪ | **`session/cancel` 中断步内执行 → 预批准收回** | `paseo-11-session-cancel.log` | step1 started + `bash sleep 90`（terminal/create 走 ACP terminal lane）；17:26:08.313 `session/cancel` → `terminal/kill`→`wait_for_exit` SIGTERM、`terminal/release` → `_seek_turn_stop stopReason=cancelled` + `id:3 result{"stopReason":"cancelled"}`；第三回合的 out-of-cwd bash（`echo CANCEL-REVOKED > …`）**照弹 `perm-1`** → `reject_once` → `permission denied: user declined bash`，文件未生成 | 过（设计 §6 第 4 条） |
| ⑫ | **审批卡挂起时的 `session/cancel`** | `paseo-12-cancel-during-permission.log` | step1 started → `bash sleep 120` 弹 `perm-1`（19:48:10.445）**等人** → 19:48:28.782 `session/cancel` → 权限请求应答 `{"outcome":"cancelled"}`、工具结果 `permission denied: user declined bash`、`_seek_turn_stop stopReason=cancelled` + `result{"stopReason":"cancelled"}`；`plan` 清单停在 `in_progress` 无后续帧 | 过（卡住解锁不挂死）；措辞"declined"并入 c_ypfwjz |

> ⑫ 的同一份日志里 19:46:29 那一轮是失败的开跑（`paseo run --cwd …` 没带 `--new-workspace`
> 时 agent cwd 仍是调用方目录，本轮 = 本卡 worktree，见 §F8）——它也被 `paseo stop` 取消，
> 顺带留下一条"propose 审批挂起时 cancel → `[plan: cancelled]` + `plan entries []`"的帧，
> 与本表 ③ 同形。

落盘核对（`cat` 实测，均在 `/tmp/c_n4p44k-paseo/`）：
`ws/result.txt=OK-PASEO`、`out4/a.txt=PER-CALL-OK`、`outside/out.txt=BATCH-OK`、
`out9/p1.txt=PREAPPROVED`、`out9/p2.txt=AFTER-LOAD`、`out11/d3.txt=D3-OK`、`out8/s1.txt` 有而 `s2` 无（⑦ 未走到第 2 步）。

## 2. Zed 通道（elicitation 表单分支，4 轮）

Paseo 声明不了 `elicitation`，它的审批永远走 `request_permission` 兜底；**Zed 走的是
elicitation 表单**（`ask_user` → `elicitation/create`）。本机没有 Zed 二进制，于是用
`scripts/acp-client-driver.mjs`（自写 ACP 客户端，真二进制 + 真模型，能力声明按 Zed：

```
fs: {readTextFile:false, writeTextFile:false}, terminal: false, elicitation: {form: true}
```

）驱动同一份 plan-execute 路径。它回答的是表单（`q1` / `q1_other` 两字段），不是权限菜单。

| 场景 | 日志 | 判据 | 结果 |
|---|---|---|---|
| 表单 **approve_batch** | `elicitation-form-approve.log` | `[stderr] acp: ask_user lane enabled (client advertises elicitation.form)`；`[form] fields=q1,q1_other` → answered `q1=approve_batch`；`[plan] pending:…` → `[mode] -> default` → `[tool] [plan: approved] (auto-approve-per-step)` → step1/step2 全走完；**`permissionPrompts: []`**（整条批准没借权限菜单）；`cat ws18/out/form.txt` = `FORM-OK`；终帧 `DONE-FORM` | 过 |
| 表单 **adjust**（选项 + 自由文本） | `elicitation-adjust.log` | 4 次 `q1=adjust` + `q1_other=please-split-it` → 4 次 `[tool] [plan: adjust requested]`；`modeUpdates` 只有 `["plan"]`（**留在 plan、不推 default**）；终文 "never ran." | 过（adjust 保持只读；轮数不设上限是人的点击行为，非缺陷） |
| 表单 **非回答：超时** | `elicitation-noreply-timeout.log` | 客户端收到表单后**故意不回** → `[stderr] acp: ask_user unanswered: acp: no reply from client (timeout)` → `[plan: cancelled]` + `[mode] -> default` | 过 |
| 表单 **畸形回答（菜单外 id）** | `elicitation-badid.log` | answered `q1=no-such-option`（从未提供过） → 按取消处理：`[plan: cancelled]` + `[mode] -> default` | 过（closed-menu 姿态） |

## 3. 发现（逐条）

**F1（取证工具缺陷，已修）** `SEEK_ACP_LOG` 的行**不是帧**：一次协议写可能被读侧分几批到达，
于是每行各自带 `<ts> pid=<pid> <<|>> ` 前缀，一帧 JSON 跨多行。上一轮的裁剪器逐行
`json.loads`，于是**恰好最大的那几帧被整条丢掉**——`session/load` 的请求和它的 `modes`
应答（就是 ⑤ 的判据）都不在 `paseo-5-session-load.log` 里，只有 `session/new` 的
`current_mode_update` 残留，读起来像"load 没跑"。修法：按 `(pid, 方向)` 累积、parse 成功
才成一帧，并给 `modes` 应答压成一行 `RESULT-modes`。本轮已重生成全部 13 份日志
（`scripts/extract-frames.py` 新版本，跨行重组 + 保留 `_seek_turn_stop` 与 `bash` 两帧）。
对应 pitfall：`docs/pitfalls/acp-editor-headless-lanes/acp-tracelog-lines-are-not-frames-….md`
（让我多花了一小时的正是它：先以为是 load 没跑）。

**F2（标称与线上事实不符，已在本记录更正）** `paseo-7-turn-cancel.log` 的标签写着
"session/cancel 收回逐步预批准"，但那一轮线上**没有任何 `session/cancel`**——客户端只是
approve_batch→step1→写→complete→end_turn。所以该轮**不算取消路径的取证**；真正证明
"`session/cancel` 收回预批准"的是 ⑪（`run13`，有 cancel 帧 + 下一回合真弹审批）。

**F3（验证设计坑，已记 pitfall）** ⑩ 的 prompt 写着"预批准现在应该没了：先 `plan(start,2)`
再写"——但 `plan(start)` 本身就是**重新上膛**（`planbridge.go` 的 `StepChanged`：`batch &&
currentIdx>=0 → SetPreApproved(true)`）。于是这次写自动放行，既不能证明"跨回合残留"，
也不能证明"已收回"。要验 disarm，就不能在写之前 start 一个步。对应 pitfall：
`docs/pitfalls/acp-editor-headless-lanes/plan-start-re-arms-the-per-step-gate-….md`。

**F4（产品缺陷，已开卡 c_ypfwjz）** 取消中断的工具调用在 ACP 线上**报成 `completed`**，
且模型可见文本只有 `(exit=-1, elapsed=24.094s)`，没有任何"被中断"的字样：
`run13` 17:26:08.330 `tool_call_update status:completed`（`bash sleep 90`，`rawOutput.exitCode=-1`）。
同一取消路径上，`plan` 清单**停在 `in_progress` 且此后无任何帧更新它**（客户端会一直转圈），
直到下一回合的 `plan(start)` 才被顺手 reset。ACP v1 的 tool_call status 没有 `cancelled`
成员，所以修法得在文本/status 映射上取舍（先 `failed`？还是 rawOutput 前缀 + 模型文本追加
"— cancelled by user"）——交给缺陷卡，不在本卡改产品代码。

**F5（覆盖缺口 → 本轮已补上）** `session/cancel` **发生在权限提问挂起时**（设计 §6 第 4 条的
姊妹路径："cancel 也会解锁 in-flight permission"）。⑫ 即此场景：`perm-1` 挂起 18 秒后 cancel，
线上立刻以 `{"outcome":"cancelled"}` 解锁、工具结果 "permission denied"、回合
`stopReason=cancelled`，没有挂死。**剩下的缺口**是"取消后下一回合的写是否回到逐次询问"——
⑪ 已在小节里验过（cancel 后下一回合弹审批），⑫ 与 ⑪ 合起来覆盖整条路径。

**F8（工具事实：`paseo run --cwd` 不改 agent 的 cwd）** 第一发 ⑫ 的 agent 实际跑在本卡
worktree（日志第三行 `=== seek acp start cwd=/Users/…/drive-c-n4p44k ===`）：`paseo run`
的 `--cwd` 只影响调用方，agent 的 cwd 跟着 workspace 走，除非同时给
`--new-workspace local`（该选项才创建/采纳 workspace 并把 agent cwd 指过去）。无人值守脚本里
按 `--cwd` 以为切了目录是错的——它可能让 agent 在**受管仓库**里跑写操作，是纪律风险不是小毛病。
复现：`run14.log` 两个 `session/new` 的 `cwd` 一真（worktree）一预期（ws14）。

**F6（机器配置漂移，非仓库缺陷）** `~/.config/zed/settings.json`（2026-05-31）把
`command` 写成 `/usr/local/bin/seek`——本机没有这个路径（seek 在 `~/.local/bin/seek`）。
即使装上 Zed，这份配置也起不来 agent server。属主会话/人的机器侧更正，见 §4。

**F7（无人机交互未覆盖）** Paseo 侧是本机 daemon + `respondToPermission` 选真实菜单项
（ACP 传输、审批语义、持久化都是 Paseo 自己的实现），但**GUI 窗口里点按钮**这一步没做
（无人值守、无 UI 自动化），因此**没有截图**，只有协议帧日志。

## 4. 车道能力外 / 交接（主会话或人补证）

1. **Zed 真机跑一遍**（本机未安装 Zed，且 §F6 的 settings 路径是坏的）。要补证的人：
   装 Zed → 把 `agent_servers.seek.command` 改成 `which seek` → 手点一遍 ①③④⑪ 四个场景，
   留 Zed 侧日志（`~/Library/Logs/Zed/Zed.log` + `SEEK_ACP_LOG`）。§2 的 4 轮表单证据是
   **同一通道的能力声明替身**，不等于 Zed 二进制验证。
2. **Paseo GUI 截图**（按钮/卡片外观）：需要有人值守的 GUI 会话。协议帧日志已齐
   （`logs/paseo-*.log`），截图是它缺的那半。
3. **（已补）** cancel 的两个形态本轮都验过：③ propose 审批选 `cancel`、⑪ 执行中 cancel、
   ⑫ 审批卡挂起时 cancel。`paseo-drive.mjs` 需要 paseo 的客户端包，本机只能从 app.asar
   解出的临时目录借用（`/private/tmp/paseo-asar.uEzk/x`），脚本已写明用法。

## 5. 复现方式

```
# Paseo（daemon 已在跑；env 逐轮不同，见各轮 log 首行 pid）
# ⚠️ --cwd 只影响调用方；要 agent 真在那个目录跑，必须加 --new-workspace local（§F8）
paseo run --no-wait --json --provider seek --new-workspace local --cwd /tmp/c_n4p44k-paseo/wsN \
  --env SEEK_ACP_YOLO=0 --env SEEK_ACP_LOG=/tmp/c_n4p44k-paseo/runN.log \
  --env SEEK_ACP_ASK_TIMEOUT=120 --env SEEK_ACP_PERMISSION_TIMEOUT=120 "…"
# 审批（脚本会轮询 pendingPermissions，直到出现）
(cd /private/tmp/paseo-asar.uEzk/x && node drive.mjs <agentId前缀> approve_batch 60)
# 取消：paseo stop <agentId前缀>

# Zed 通道（elicitation）
node docs/evidence/c_n4p44k/scripts/acp-client-driver.mjs /tmp/c_n4p44k-paseo/wsN approve_batch

# 裁剪判据帧
python3 docs/evidence/c_n4p44k/scripts/extract-frames.py /tmp/c_n4p44k-paseo/runN.log > \
  docs/evidence/c_n4p44k/logs/<name>.log
```
