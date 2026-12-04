# seek 阶段性战略评审与大方向备忘（2026-12）

> **评审日期**：2026-12-03（基线 `main` @ `d7d9f182`，`v0.14.0+`）  
> **评审来源**：网页版 Gemini（`4 Neon` 任务模式）基于仓内真实代码体量、PRD 脉络、`v8.md` 实验/止损读数的独立静态战略评审 + 本机仓内事实核对校准  
> **前置阅读**：[`docs/prd/v8.md`](prd/v8.md)、[`docs/prd/vision.md`](prd/vision.md)、[`docs/narrative/seek.md`](narrative/seek.md)、[`docs/dsh-analysis.md`](dsh-analysis.md)  
> **定位**：外部第二意见与战略收敛备忘（不含代码修改；30 天止血动作已拆卡进 butler，其余架构解耦与中长期方向留档供后续版本排期对照）。

---

## 0. 一句话结论

`seek` 已经做出了一套在开源 agent 生态里极其稀缺的**系统工程内核**（95%–97.7% 前缀缓存命中率、~6 MB 零运行时单二进制、OS 内核级沙箱、正交两轴权限与 transcript 事件溯源），但正承受四股拉扯：**产品战线持续发散、专用工具膨胀削弱成本护城河、过早投入自进化元系统、以及靠文档/人工台账对冲 AI 高并发产码熵增**。

**大方向收敛**：未来 3–6 个月先把产码节奏和战线收住，重押「可机器自证的 Headless 执行与验证内核」；1–2 年不做大而全的个人计算机终端，而是做成 **Coding Agent 领域的 SQLite / esbuild**——轻量、零依赖、成本最优、可嵌入的本地自主工程运行时。

---

## 1. 优缺点总评：硬实力护城河 vs. 复杂度税

### 1.1 真正稀缺的硬实力（必须死守）

1. **前缀缓存优先（Prefix-Cache-First）的成本护城河**  
   工具 JSON Schema 钉死为包级 `[]byte` 常量、严禁发送前改写历史消息、工具输出写入即截断、动态上下文启动单次捕获，实测 DeepSeek 前缀缓存命中率 **95%–97.7%**（`README.md` 实录 120 turns / 212 tool calls 改 33 文件仅 $0.17）。这是决定 agent 能否高频规模化跑在生产里的底层经济学优势。
2. **零运行时 + OS 内核沙箱的交付洁癖**  
   ~6 MB 纯 Go 静态二进制、零 Python/Node 环境依赖、零常驻 daemon（`cron` 依托 OS `launchd`/`systemd`），叠加 macOS seatbelt / Linux landlock 沙箱与 `git worktree` 隔离，在同类 CLI agent 中辨识度极高。
3. **正交两轴权限模型与 Transcript 事件溯源**  
   `Preference × Workflow` 且 `Workflow` 可强覆盖 `Yolo`，守住了自主执行的安全底线；Plan 与 Session（JSONL schema v3）从 transcript 折叠重建，规避了平行状态文件漂移。
4. **克制的内核边界与多成本车道**  
   23 个内核包（`scripts/kernel-packages.txt`）仅 ~1.6 万行非测试 Go 代码，当前仅剩 1 条内核→外围反向违例（`pkg/agent -> internal/hooks`）；能力判定统一收口 `internal/modelcap`；子代理可路由至低价车道；`seek judge` 仅 ~822 行就落地了 Unix 风格的批处理推理 CLI。

### 1.2 已演变为“复杂度税”的结构性负担

（以下体量读数取自 `2026-12-03` 本地 `scripts/weight.sh` 实测，均为非测试 Go LOC。）

1. **`internal/tools` 膨胀（9,791 行，约占全仓非测试代码的 13%）**  
   `v8.md` §9.2 裸核消融实验（2026-11-18，21 个 eval case 双跑）已表明：扣除 3 个按构造绑定专用 git 工具的 case 后，仅留 5 个基础工具（`read`/`edit`/`write`/`bash`/`grep`）质量基本持平，且**省下 24% 前缀 token 与 43% 费用**。近万行专用工具不仅消耗维护精力，也在直接蚕食前缀缓存带来的成本优势。
2. **双 UI 与控制面维持成本（合计超 2.1 万行 Go + 内嵌前端）**  
   `internal/tui`（12,055）+ `internal/controlplane`（6,508）+ `internal/rpc`（2,510）+ `webfrontend.html` / `static/*`（缩编后约 220 KB），吞掉了相当大比例的工程带宽。
3. **过早投入的“自进化元系统”（合计 ~1.34 万行）**  
   `internal/routines`（3,578）+ `internal/memory`（3,421）+ `internal/hooks`/`hooksconfig`（2,514）+ `internal/skillmgr`（2,176）+ `internal/skilldistill`（1,653），体量几乎追平整个 1.6 万行内核。在单任务一次过率仍未站稳高位前大举扩张跨项目记忆与自动蒸馏，地基与上层投入倒挂。
4. **文档与治理门禁的自重**  
   约 7.6 万行非测试代码配套了 `docs/prd`（~505 KB）、`docs/prd/archive`（~719 KB）、`docs/book`（~536 KB）、`docs/pitfalls`（~571 KB，448 条 live + 15 条 absorbed）。高频改动持续触发 `budget.json` / `weight.sh` / `web-gate` 告警与人工对账，部分自然语言规范已从“护栏”演变成“官僚摩擦”。

---

## 2. 当前迭代方向（v8）诊断与事实校准

### 2.1 为什么高并发产码 + 严苛规范，反而撞出“人审瓶颈”？

1. **产码边际成本趋零，但验证成本非线性上升**：高并发多分支（月 200+ commits / 80+ merges）在多表面耦合的仓库中快速累积语义冲突与边界模糊，“写完”变成了“待人审库存积压”。
2. **缺少“确定性验收契约”的严格审查，必然把举证责任甩给人**：`v8.md` §9.8 读数显示一次过率由基线 64.3% 跌至 32.1%、存疑率升至 51.8%、人审中位从 113′ 升至 181′，触发 v8 止损线（暂停第三波 `U3`/`T3`/`W`）。在缺少显式文件写入 Scope 与机器可判定 Acceptance Spec 的情况下，严苛审查只能以 `doubt` 自保，把所有边缘归因都转嫁给人。
3. **Pitfalls 属于“棘轮式文本打补丁”**：大量本应下沉为编译期约束、linter 或架构单测的规则停留在 Markdown 里，导致上下文和人眼都无法完整消费。

> **本地仓事实校准注记**：按 [`v8.md` §9.5④](prd/v8.md#L152-L169) 与 [`v8.md` §9.8](prd/v8.md#L248-L282)，上述 51.8%–57.7% 存疑率发生在治理层（butler 验卡口径两次收紧 + 沙盒外文件归因/并发冲突缺机器闸），且当时 `autopilot` 内的 `R2` verifier 本身处于零触发状态——因此劣化与 `R2` 代码并无直接因果，属“堵点移位”。但这恰恰反向印证了同一结论：**真正的解药是补齐机器可自证的 Scope 与归因契约，而不是继续叠更严的 LLM 裁判或放任并发产码**。

### 2.2 v8 论题校验

「薄内核 + 外围按需 + 用证据筛形态」的方向本身完全正确，但当前执行只停在“划清单 + 止损观望”：内核与 6 万行外围仍在同一仓库、同一条并发产码流水线、同一套人审队列中互相耦合；已有负收益读数（全量工具贵 43%、止损线触发）但尚未对膨胀模块真正动刀。

---

## 3. 多战线协同与定位取舍

| 战线 | 核心价值与基因契合度 | 维护代价 | 战略定性与校准 |
|---|---|---|---|
| **CLI / Headless 执行内核** | 100% 契合单二进制、前缀缓存、Worktree 并行、OS 沙箱 | 中 | **唯一核心主战场** |
| **ACP 编辑器协议** (`internal/acp`) | 极高杠杆：借 Zed / 外部调度器出海，复用底层执行器 | 低（~2k LOC） | **必保的标准化分发引擎** |
| **批处理引擎** (`seek judge`) | 架构复利：验证 `pkg/llm` 抽象，Unix 哲学独立消费线 | 极低（~822 LOC） | **保持正交与极简，不与 agent 状态机耦合** |
| **Web 工作台** (`controlplane` + 前端) | 外部开源赛道拥挤（Open WebUI 等），难以靠 Go 内嵌前端打赢公开竞争 | 极高（~9k Go + 前端） | **校准：停止当公共平台卷功能；仅保留为个人 tailnet 远程极简控制壳（30 天冻结新功能，只修 bug）** |
| **本地计算机智能终端** (`vision.md`) | 高频截屏多模态直接击穿文本前缀缓存经济性；系统守护与零 daemon 冲突 | 极高 | **保留为 3–5 年远期指针，不进当前路线图；未来也只经外围 MCP 接入，不进核心仓** |

> **关于 Web 工作台的本地校准**：不同于纯开源视角“一刀全删”的建议，结合近期 `main` 演进（`c_sbiect`、`c_o4v4h7`、`c_rek5gq`、`c_to53xf`、`c_tlkp4n`），`seek serve --frontend=web` 承担了作者本人在 tailnet/移动端远程拉起与审批的真实高频工作流。因此合理边界是**明确降格为“个人自用极简远程壳”（冻结扩张、严守体积上限、只修真缺陷）**，不再向大平台型 Web 工作台投入重兵。

---

## 4. 中长期大方向与架构解耦路线

（注：30 天止血动作已同步拆分为 butler 看板卡片，见 §5；本节记录止血之后的解耦与中长期主线。）

### 4.1 架构解耦三步（在止血指标恢复后推进）

1. **剪断最后 1 条内核违例，沉淀可嵌入 Go Engine SDK**  
   用窄接口依赖反转剪断 `pkg/agent -> internal/hooks`（即 `v8.md` U3 仅剩的 1 条靶子），让 `pkg/deepseek`、`pkg/llm`、`pkg/agent`、`internal/modelcap` 形成零外部侵入、边界清晰的核心引擎层。
2. **让 `internal/tui` 降级为“参考客户端”**  
   停止在 TUI 与其他表面间分叉业务逻辑；TUI 与 ACP 统一消费同一套核心事件流契约，把界面层复杂度锁死在展示适配层。
3. **保持 `seek judge` 正交独立**  
   只依赖 `pkg/llm` 与成本/格式护栏，不反向依赖 coding agent 的记忆、工具或工作流状态机；必要时可独立拆为同仓二级二进制或独立子模块。

### 4.2 3–6 个月主线：重押「可机器自证的 Headless 执行与验证内核」

- **建确定性前置验收契约（Scope + Invariant + Tiered Verification）**：不再单纯靠加严 LLM 裁判制造 `doubt`，而是让每个并发 task/worktree 显式绑定文件写入白名单（Scope Manifest）与机器可执行断言（测试/Diff/不变式检查）。机械可证的部分全部由脚本/单测消化，LLM Verifier 只裁定架构意图与边缘风险，把人审中位耗时压回 ≤30 分钟、一次过率拉回 ≥75%。
- **打穿“低成本 + 内核沙箱 + ACP”王牌组合**：瘦身多余内置工具后，把 DeepSeek/低价订阅车道 + 97% 前缀缓存 + seatbelt/landlock 沙箱 + ACP 协议做成极度稳健的后台/编辑器执行底座。

### 4.3 1–2 年北向星：做 **Coding Agent 领域的 SQLite / esbuild**

- 放弃在单仓内包办“大而全个人智能终端”，精准卡位：**轻量、零依赖、成本最优、可嵌入的本地自主工程运行时（Autonomous Local Engineering Runtime）**。
- 向上通过 **ACP / MCP / Go SDK** 接入各类 IDE、外部看板调度器（如 butler / paseo）和企业/个人自动化流水线；向下死守 **单二进制、OS 沙箱与前缀缓存经济学**。
- 未来若要补齐桌面 GUI / 视觉闭环，由外围生态以独立进程经 MCP 挂载，不破坏核心引擎的零常驻与纯文本缓存基因。

---

## 5. 关联：30 天止血执行卡索引（已建于 butler，2026-12-03）

| 止血主题 | 卡号 | 仓库 | 定位 |
|---|---|---|---|
| 写死 30 天冻结边界（Web/controlplane + 自进化元系统仅修 bug） | `c_xo4ih4` | `whyiyhw/seek` | 进 `v8.md` / PRD README 冻结口径，不改 `AGENTS.md` |
| `internal/tools` 非核心工具引用与 eval 绑定审计 | `c_owui7w` | `whyiyhw/seek` | 产出裁剪表 `docs/notes-tools-slim-2026-12.md`，为安全删工具铺路 |
| 高频 Pitfalls 规则机械化为编译期/单测门禁 | `c_xghkv5` | `whyiyhw/seek` | 不碰 `docs/pitfalls/*`（避让在飞 `c_yu7tfy`），落 2–3 条硬检查 |
| 冻结 `docs/pitfalls` 增量并归档存量条目 | `c_i2k5dd` | `whyiyhw/seek` | `[拍板]` 卡，等 `c_yu7tfy` 合入且人确认 `AGENTS.md` 改动后派发 |
| 收紧 AI 并发产码刹车（`gate.DefaultWIPLimit` 6 → 2） | `c_6b5gfh` | `whyiyhw/butler` | 压住待人审库存与存疑积压 |
