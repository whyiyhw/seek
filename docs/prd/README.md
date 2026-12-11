# seek 产品需求文档（PRD）

本目录只放**规划中 / 在飞**的 PRD 与长期锚点。已交付且只剩历史价值的文档在 [`archive/`](archive/)（v8 D5 归档减法，2026-11-17；c_istt6p 续归 3 份，2026-12-11；c_4hfhlm 再归 3 份，2026-12-11）。

## 版本一览（活跃）

| 文件 | 对应版本 | 状态 | 说明 |
|------|---------|------|------|
| [`v8.md`](v8.md) | seek v0.12.x 起 | 📐 规划稿（§10 冻结期生效） | 薄内核 + 外围插件 + 可度量的自由生长。六柱：R 证据与裁判 / S 摩擦观测 / T 裸核对照与例行消融 / U 薄内核与外围接缝 / V 一次性进程与端 / W 试验田。第一波（R1/S1/T1/T2/U1）已开卡；§6 五项已拍板（2026-11-17）。**§10 自 2026-12-04 起 30 天止痛冻结：Web 与自进化元系统只修 bug**（解冻门槛：一次过率 ≥75% + 人审中位 ≤30min）。|
| [`vision.md`](vision.md) | 1–2 年（附录为 3–5 年远期指针） | ⭐ 北向星 | 定位：本地 headless 执行引擎（2026-12-07 拍板）；原「本地计算机智能终端」降为远期指针，摘要留在附录。方向而非路线图。|

## 独立 feature PRD（活跃）

| 文件 | 状态 | 说明 |
|------|------|------|
| [`feature-orchestration.md`](feature-orchestration.md) | 📐 设计稿（P1 路由已交付） | 编排承重轴：后台子代理生命周期 + 模型路由（P1 已随 v0.11 交付）+ P2 类型化 agent + P3 hooks 面。|
| [`feature-memory-skill-bridge.md`](feature-memory-skill-bridge.md) | 📐 设计稿 | memory↔skill 打通：蒸馏落点 + 生命周期对齐（c_5fdsqb 设计已进 main，里程碑见其 §9）。|
| [`feature-remote-control-plane.md`](feature-remote-control-plane.md) | 🚀 已交付（无剩余排期） | Frontend 端口定义所在——`seek serve` sidecar + 会话绑定路由 + 直连执行。v8「新的端只经 Frontend 端口或 ACP」的参照物，故留活跃区。|
| [`feature-web-frontend.md`](feature-web-frontend.md) | 🧊 冻结期（仅修 bug，禁止新功能扩张） | Web Frontend：全 W 卡（MVP 聊天 → P2 任务面板 → P3 资产面）已交付；自 2026-12-04 起 30 天冻结（[`v8.md`](v8.md) §10），只修缺陷/减法。|
| [`feature-slim-loop.md`](feature-slim-loop.md) | 📐 设计稿 | 减法机制 L2 账与刀 / L3 自噬循环；本目录的预算由它看管。|
| [`feature-skill-distill.md`](feature-skill-distill.md) | 🧊 冻结期（仅修 bug，禁止新功能扩张） | Skill 自动蒸馏（S→K）：一~三期已交付（四层漏斗 + `.drafts/` + 人审 install 铁律）；自 2026-12-04 起 30 天冻结（[`v8.md`](v8.md) §10），不再加触发点/漏斗层。`docs/agents-detail.md` 架构节引用。|
| [`feature-permission-refactor.md`](feature-permission-refactor.md) | 🚀 已交付 | Permission 两轴（Preference/Workflow）重构。AGENTS.md 权限节引用。|
| [`feature-i18n.md`](feature-i18n.md) | 🚀 v1 已交付（§五 v2–v4 待做） | i18n view 层目录 + 奇偶校验。`docs/agents-detail.md` 架构节与根 README 引用。|
| [`feature-read-vision.md`](feature-read-vision.md) | 📐 设计稿（2026-12-11） | read 看图（c_ki7gdn）：视觉模型上 `read` 图片文件 → 工具结果仍为一行文字，图片以本批工具结果后追加的 user 消息进历史；复用资产库 / `ResolveImages` / `WithoutImages`，不改 read schema、session schema 仍为 3。依赖 c_vwxtsx（二进制描述行）。|
| [`feature-judge-engine.md`](feature-judge-engine.md) | 📐 设计稿（2026-11-24） | 判读引擎：`seek judge` 结构化判读面（JSONL in/out + 三值 verdict + 成本硬顶），供外部程序把 seek 当批处理推理引擎用。四个缺口：`--tools=none` 哨兵 / `--no-save`×`--memory` 解耦 / `--isolated`（skills+MCP 无关闭开关）/ `ResponseFormat` 已定义未使用。第一条消费线为信息流产品 winnow。|

## 归档区 [`archive/`](archive/)

已交付 / 已决策、只剩历史价值的文档（git mv 保留全文史，一行一条）：

- [`v0.md`](archive/v0.md) — 初始版本 M0–M8：核心设计决策、架构分层、里程碑记录
- [`v1.md`](archive/v1.md) — v0.2.x 三层记忆 L/M/S + 自动化层
- [`v2.md`](archive/v2.md) — v0.3.x Skill 生命周期（目录包 / install / 调用统计）
- [`v3.md`](archive/v3.md) — v0.4.x 三柱总览（可逆 / 可扩展 / 可定制）
- [`v4.md`](archive/v4.md) — v0.5.x 闭环工效（suggested-reply 自校准）
- [`v5.md`](archive/v5.md) — v0.6.x 代理编排 umbrella（子代理+worktree / cron+routines）
- [`v6.md`](archive/v6.md) — v0.7.x 单点工具补齐 P1 closure
- [`v7.md`](archive/v7.md) — v0.8.x 打擂台 Reasonix：Autopilot / 沙箱 / ACP / 离线 OCR 四柱落地；v8 前置阅读
- [`feature-checkpoint.md`](archive/feature-checkpoint.md) — v0.4.0 柱 A：双层 checkpoint（git ref 快照 + 文件 CAS undo/redo）
- [`feature-shell-hooks.md`](archive/feature-shell-hooks.md) — v0.4.1 柱 B：用户 shell hooks（deny/observe）
- [`feature-tui-ergonomics.md`](archive/feature-tui-ergonomics.md) — v0.4.2 柱 C：斜杠补全 + 自定义 keybindings
- [`feature-suggested-reply.md`](archive/feature-suggested-reply.md) — v0.5.0 柱 D：next-turn 预测 + mispredict 反向注入
- [`feature-subagent.md`](archive/feature-subagent.md) — v0.6.0 柱 G：子代理 + worktree 隔离
- [`feature-routines.md`](archive/feature-routines.md) — v0.6.1 柱 H：cron / wakeup / push 时序触发（零 daemon）
- [`feature-askuser-v2.md`](archive/feature-askuser-v2.md) — v0.7.0 柱 I：AskUserQuestion v2 多题 + preview
- [`feature-code-review.md`](archive/feature-code-review.md) — v0.7.0 柱 J：code-review skill + `/code-review` 命令
- [`feature-bash-monitor.md`](archive/feature-bash-monitor.md) — v0.7.0 柱 K：后台 bash + monitor 工具
- [`feature-lsp.md`](archive/feature-lsp.md) — v0.7.0 柱 L：LSP references 语义找引用
- [`feature-mobile-push.md`](archive/feature-mobile-push.md) — v0.7.0 柱 M：移动端 webhook 桥
- [`feature-autopilot.md`](archive/feature-autopilot.md) — v0.8.0 柱 N：autopilot 无人值守编排
- [`feature-sandbox.md`](archive/feature-sandbox.md) — v0.8.0 柱 O：OS 沙箱（seatbelt / landlock）
- [`feature-acp.md`](archive/feature-acp.md) — v0.8.0 柱 P：ACP 编辑器集成
- [`feature-vision.md`](archive/feature-vision.md) — v0.9.x：原生视觉输入（取代柱 Q OCR）
- [`feature-image-paste.md`](archive/feature-image-paste.md) — v0.8.x：剪贴板图片采集（出口已改喂原生视觉）
- [`feature-goal.md`](archive/feature-goal.md) — v0.8.x：`/goal` 单 agent 死磕达标自治循环
- [`feature-paseo-provider.md`](archive/feature-paseo-provider.md) — paseo 作为 acp 型 provider（butler drive 车道，缺口已随 v0.11 补齐）
- [`feature-edit-read-before.md`](archive/feature-edit-read-before.md) — 决策记录（c_hkqvwk）：维持软提示，不接结构性方案
- [`notes-event-sourcing-adoption.md`](archive/notes-event-sourcing-adoption.md) — 事件溯源 fold 适用性评估（dsh 借鉴线）
- [`notes-memory-skill-gap.md`](archive/notes-memory-skill-gap.md) — memory↔skill 断层盘点（自进化内环备料）
- [`notes-v5-closeout.md`](archive/notes-v5-closeout.md) — v5 收伞三分拍板（不续期）
- [`feature-image-ocr.md`](archive/feature-image-ocr.md) — 柱 Q 本体（被 feature-vision 取代，代码已移除）
- [`feature-plan-tasklist.md`](archive/feature-plan-tasklist.md) — 被 feature-plan-mode 取代
- [`feature-deepseek-app-api.md`](archive/feature-deepseek-app-api.md) — v0.12.0：DeepSeek 应用 API 四项评估收口（文件输入 F1–F5 / ASR+TTS 客户端+语音 frontend / `safety_check` 交付；`read_url` 判红不接）
- [`feature-eval-v2.md`](archive/feature-eval-v2.md) — E1 判定口径 / E2 标定 / E3–E6 落地记录（2026-11-19，c_ennnwa…c_rkoeiy）。被 v3 修订 §2.5，实现面由 `eval/README.md` 维护。
- [`feature-eval-v3.md`](archive/feature-eval-v3.md) — J1–J3（judge 分层 + 校准 + 接线）与 A1–A3（Terminal-Bench-lite 私有锚）落地记录（2026-11-22）。
- [`feature-task-lifetime.md`](archive/feature-task-lifetime.md) — v8 柱 V1：任务寿命脱离进程 + `seek ps/attach/kill` 最小面（2026-11-21，c_wvd7a7）；detach 全语义留待。
- [`feature-active-memory.md`](archive/feature-active-memory.md) — 主动记忆策展（M-index 注入即续命切片，c_ff4pcp）；阶段 2/3 LLM 评估路线图留档。
- [`feature-inspect-rpc.md`](archive/feature-inspect-rpc.md) — RPC 单一数据面权威 + `--rpc` stdio 三 method 冻结的决定记录；数据面并入 feature-web-frontend P3，IDE 线 2026-11-16 关线（c_np5gzu），2026-12-11 随 c_istt6p 实际移入
- [`feature-mcp-client.md`](archive/feature-mcp-client.md) — MCP 深度集成 D1–D5 完结（2026-11-19，Phase 3 grep-hint no-go），三臂对照口径 §5 仍为 `eval/` mcp-semble-routing 用例的出处
- [`feature-webfetch.md`](archive/feature-webfetch.md) — WebFetch v1（W1–W6）：SSRF 防御 + §七 v1 锁定接口（v2 兼容契约）
- [`feature-plan-mode.md`](archive/feature-plan-mode.md) — Plan 模式 v2（P1–P6 + v2.x 已上线）：analyze → propose → execute 闭环 + event-sourcing resume；CONTRIBUTING / `docs/agents-detail.md` 指为 plan 子系统必读
- [`feature-hooks-injection.md`](archive/feature-hooks-injection.md) — hooks 注入三区模型（编排 P3-a）：M-O3.1/M-O3.2 已交付（2026-11-17，c_m2whz2）；仍是 `internal/hooks` / `pkg/agent` 注释与 guide-hooks 所引的三区规矩出处

## 阅读指引

- **第一次了解 seek 架构**：先读 [`archive/v0.md`](archive/v0.md) §1–4（设计决策比交付记录更重要）
- **参与当前开发**：读 [`v8.md`](v8.md)（规划稿）或查看最近 commit 了解最新交付
- **想知道 Memory 怎么工作**：读 [`archive/v1.md`](archive/v1.md) —— 已交付 reference
- **追 bug / 理解某个包为什么这样设计**：回归档区查对应章节 + `docs/book/` 系统设计书

## 版本演进规则

1. 每个大版本一个独立 `.md` 文件，不追加已有文件。
2. 版本之间是**叠加关系**——v1 依赖 v0 的架构基础，除非显式说明"此决策在 v1 中已变更"。
3. 一个版本交付后，其 PRD 移入归档区（git mv，信息不丢），不再修改（勘误除外）。

## 未来愿景

[`vision.md`](vision.md) 描述了 seek 的长期北向星——**本地 headless 执行引擎**（2026-12-07 修订；原「本地计算机智能终端」愿景降为远期指针，摘要留在其附录）。它不是某个版本的路线图，而是指导远期决策的方向框架。愿景文档不随版本迭代更新，只随认知跃迁而修订。
