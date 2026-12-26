# whyiyhw/seek 项目叙事稿

> 数据截至 2026-12-25（北京；采集 2026-12-24T16:15–16:55Z，main `99183d9e`）；负责人会话（agent，2026-11-12 用户全权移交）定期更新。
> 模板与写作纪律见 butler 仓 `docs/narrative/README.md`（seek 仓内没有该文件）；事件 `#N` 指 butler 事件 id（`memory_search` / `GET /events` / 看板详情可查）。
> 上一版 `7a16367a`（数据截至 2026-12-17，main `2d34b574`）；本版主要变化：v0.17.0 / v0.17.1 / v0.18.0 三版连发（沙箱、脱敏、回合级刹车、压缩统一、ACP 多选与上下文档位），v0.18.0 之后四张卡已进 main 未发版；内核 28 → 29 包（`internal/redact`）；v0.18.0 缺减法卡记了账；两卡无障碍修复卡在最后一步（一 blocked 一 review 存疑）。

## 目标

**以 projects 表为准**（`project_get whyiyhw/seek`，最近更新 2026-11-17T11:53Z，本版复读未变；D1 拍板改写 #7859）：
把 seek 从终端 coding agent 核心，迭代成**能自我进化的本地 agent 平台**。形态走 v8 论题——
**薄内核 + 外围按需 + 用证据筛形态**（内核只留边界/记录/裁判/缓存拼装与基础工具，其余外置；
每个零件可度量、可拆掉对照）：① 成本断崖（DeepSeek-first）；② 多端通用（`Frontend` 端口）；
③ 自进化闭环（失败 → eval → 修复 → 发布）。完成标准（同表）：一次过率 / 每任务花费 / 人审分钟
有基线；有裸核/完整对照表；内核违例数可追（`scripts/kernel-deps.sh`）。止损线见 `docs/prd/v8.md`
§9（第二波无改善不开第三波）。**不做公开跑分**（#2575 / #14002：eval 降位内部回归；外部锚只做私有校准）。

**表外补注（projects 表仍未收录，不假装读到了）**：定位「**headless 执行引擎**」（#24467，依据
`docs/notes-strategy-review-2026-12.md` §3/§4）在仓内文档 `docs/prd/vision.md`（12-11 改题，`6149974d`，见
上一版与 #26981）；表里的目标句仍是 11-17 版，落库由主会话完成。对外主接入面「协议优先还是 SDK 优先」
已于 2026-12-26 拍板为协议优先（JSONL 事件流 + ACP，见 `docs/prd/vision.md` §1.3）。治理层是 butler（卡片/派发/验证/合并），seek 是执行与产品层；seek 自身也经 paseo 车道回到调度池。

## 现状

- **版本与主干**：窗口内连发三版——v0.17.0（12-17，tag `0b410297`，#29377）、v0.17.1（12-18，tag
  `3c268ada`，#29778）、v0.18.0（12-21，发版物 `26cd9a57`）。main `99183d9e` 自 `2d34b574`
  首父线 **+44**（31 次合并 + 13 笔直落/快进），与 origin 一致。本机部署位 `~/.local/bin/seek` 报
  `v0.18.1-0.20261224160349-99183d9edda3`（`vcs.revision=99183d9e`、`modified=false` = main 尖端）；
  **v0.18.0 之后合入的四张卡已记在 CHANGELOG「已进 main、未部署」**：c_qda7cc、c_rhfhxq、c_6iuinc（三张
  web 缺陷）、c_npgp6z（AGENTS.md 作用域改成「项目边界」）——正式 release 未切。macbook-air 仍停在
  v0.15.2（root 安装位，需用户终端跑 `seek -upgrade`，#31469）。
- **v0.18.0 就是这个窗口的能力面**：yolo 车道可开 OS 写沙箱（`sandbox.enabled`，缺省关、无后端启动即失败）；
  `hooks.toml` 声明式 `[deny]`；工具输出按凭证变量值脱敏 `[redacted]`；回合级三道上限（`--max-total-tokens`
  / `--max-wall-clock` / `max_turns` 触顶如实报 `max_turns`，ACP `max_turn_requests`）；回合中途自动压缩
  补齐 TUI 与 print/json（ACP 原地、TUI/print 分叉），压缩回执带确定规则块；ACP 上下文封顶 select
  `context`、OpenCode 车道 `reasoning_effort`、压缩提示走能力门控 `compaction_update`、多选发 titled items；
  MCP 结果钳 32 KiB；`read` 显式 limit 生效；schema 补 `maximum`/`maxItems`；`opencodeauth` 新机器不再丢
  token；子代理 failed 事件带 `cause`；Web 对话区无障碍语义与翻页脚残留、`.apcard` 投影、手机宽
  composer/审计行/工作区头一批缺陷。**v0.18.0 没出减法卡**（v0.17.1..v0.18.0 零刀，发行说明「Known
  limitations」自记缺口；#30278 也记了 `Slim:` 台账失守），下一版要补。
- **内核 29 包、违例 0**：本窗口新增 `internal/redact`（工具输出按值脱敏，pkg/agent 唯一调用方，只依赖
  `childenv` + stdlib，c_ple2ns）；`scripts/kernel-deps.sh` 仍 0 违例。四条散文契约转成机械守卫
  （`DeepSeekImports` / `UserTreeWrites` / `DisplayReads` / `CapabilityDeclViolations`）另加 `--rpc` 三方法
  冻结测试（#30278）；顺带更正 AGENTS.md「Action.Display render-only」一句（实际 gate 读身份字段）。
- **测试与体积（本树实测）**：`go test -race ./...` 109 包 ok / 0 FAIL（+11 包无测试）；web-gate 三闸绿——
  前端源 245,242B / 286,720B，二进制 built 23,674,720B 对 pin 23,558,637B，delta 116,083B / 204,800B。
  预算：AGENTS.md 1,678 词（上限 1,718）、docs/pitfalls 519,490 / 519,500B（余 10B）、docs/prd
  382,295 / 383,000B、CHANGELOG 2,402 / 6,000B。12-18/19 两次合并撞 size pin 后由主会话按「只认本卡
  delta」补齐棘轮与一笔 +204,926 结清（#30032 / #30254）。
- **冻结与读数**：30 天止血冻结仍生效（至 2027-01-03，`v8.md` §10）；窗口内合的 web 卡全是缺陷/无障碍
  修复，属「只修 bug」允许面（#29638 / #29639 代拍口径；#31496 的 c_3yepjb 按 A 级无障碍缺陷放行）。**12-10 中期读数之后没有重算**
  一次过率与人工等待；12-23 存疑率归因算得 50.0%（9/18）但判为「分母塌缩」的小样本读数——代码面 9/9
  全过、人核 0 次真越界，未开机制卡（#31381）。
- **eval 与验证**：fakekey 零成本观测道 10 → 13 例（全 record_only，另加三个零覆盖探针，并首次写入
  `eval/results` #30449 / #30351）；trend 报告（12-19 生成，29 文件 / 506 行）48 例：3 failing、
  2 drift suspects、8 stale coverage、11 never-run。真车道重跑与 judge 真 key 复跑仍归主会话（无凭证）。
- **看板（12-24T16:16Z 读数）**：seek 在飞 3 张（doing 1 = 本卡 c_jaaf6p / blocked 1 = c_54vsqw / review 1 =
  c_3yepjb），全仓未 done 8 张（另有 c_wiiwwq 等 5 张属别仓）。窗口内 seek 新建 21 张（18 done）；
  seek 卡 `updated_at` 落在窗口的 done 35 张（近似口径，不是 done 时刻）。两张无障碍卡卡在最后一步：c_54vsqw 用户已拍板方案 1
  （#31103）但两次返工会话一 error 死亡一未写回（#31132 起 blocked，重派 2/2 封顶，#31629）；c_3yepjb
  在 review，验证 6 项 4 过 / 2 待决：坑 8 有 4 处 `~/.agents` 命中须人核、键盘无头自测因端口 18799 被占
  没跑成（#31631）。

## 关键决策

- **冻结期只准缺陷修复——破例靠用户拍板**（#29229 / #29638 / #29639 / #31496）：c_3ygovq 的
  `div[role=button]` 嵌套交互控件用户拍板破冻结改成原生按钮（#29229）；侧栏图标轨五钮无名称（c_n6zir2）
  与对话区三处语义缺口（c_tbg7zi）、趋势图读数（c_3yepjb）按「A 级无障碍缺陷 = 修 bug」由代拍放行；
  「要不要动」不由 agent 自定。
- **ACP auto_compact 取「原地压缩 + 回合内同步」**（#29306，用户 12-17 拍板）：ACP 的 sessionId 就是
  transcript id、协议没有换 id 的方法，分叉会让重启后 `session/load` 读回未压缩全量；同步压缩在仍持有
  回合闸时完成，`session/cancel` 中止且历史不动。
- **压缩后规则断档靠「回执里附固定重注块」，不改 PrePrompt**（#29899，c_e4th3j）：不依赖 hooks 是否
  注册、不引入「首次 Prompt 之后」的新状态，块放最近处（recency），也不往 transcript 里多拷一份 prompt。
- **回合中途压缩三车道统一，但 ACP 原地、TUI/print 分叉**（#30297，c_tmtksv）：用户问「为什么不能统一」
  后拍板统一行为；TUI/print 的 session id 在自己手里可换（ForkSnapshotMidTurn），ACP 的 id 在客户端手里
  不能换。共享一个武装点 `armLaneMidTurnCompact`。
- **glamour 收缩以「不改任何用户可见行为」为红线，卡面字面让位**（#29214，c_ahdsc6）：
  `resolveRelativeURL("", x)` 不是恒等——按字面删 BaseURL 分支会改掉 6651 次渲染中的 1161 次，而原 5 个
  测试全绿；只删真死件，保留计算并补两个测试钉住。
- **两张 `doubt` 卡按用户「收口」拍板走 B 案直接判 pass、坑 8 记背景噪音**（#29170，c_l3xhi3 + c_zjvbvt）：
  合并顺序按文件冲突面定；坑 8 的 `.venv` 归因为 skill 自身 install（#29206）。
- **外部评审三条结论全部降级**（#29777，网页版 Gemini 挑错后）：hook 声明式拒绝层早已存在（B2 错）、
  字符串黑名单不是「中间档」（B3 撤销，并入 c_5hdekz OS 沙箱）、验收延迟是真代价（B1 收窄）——改开五卡；
  教训：拿判据批别人前先跑一遍自己的论证。
- **ACP multi-select 发 titled items，`type` 必须 omitempty，字段 `description` 留空**（#30057，经
  #29998 / #30025 / #30095 三次更正）：`MultiSelectItems` 的 untitled/titled 是互斥分支；空 `type`
  looseObject 的 zod 会静默收下、「会被客户端拒」是错判（真后果是落进第三支 catch-all），所以断言只能钉
  线上 JSON；`description` 会被客户端拿去当卡片正文，标题降级成 header。
- **脱敏接在唯一汇聚点 `buildToolResultMsg`，只认 `childenv.IsCredential`**（#30197，c_ple2ns）：nil
  Redactor 是文档写明的 no-op，所以补正向前置断言 + `[redacted]` 标记存在断言；`SEEK_*` 刻意不遮（值是
  路径）；只在 `~/.seek/config.json` 没有环境变量的 key 不在覆盖面（写进包注释）。
- **web-gate size pin 只认本卡 delta，漏记账由合并点结清**（#30032 / #30254）：c_ple2ns 合入未抬 pin 让
  主检出超 126B、闸恒红；按 c_scmwbi 先例 `--ratchet +204926` 结清并补归因注释。
- **butler token 轮换后 mcp-stdio 桥持旧值会 401 到重启**（#30209）：桥启动时只读一次 token 文件；轮换后
  本会话改用每次现读文件的 `butler-mcp.sh` 写回——值得单独开卡（桥在 401 时重读一次）。
- **`read` 对小文件的显式 `limit` 曾失效**（#30350）：真账 92 会话 1,115 次 read 中 532 次（48%）超请求
  行数、3.56 MB 在窗口外；`whole := !limitGiven && …` 修掉，联动 `AGENTS.md` 一句与守卫。
- **hook 只留 `pre_tool` 一个 deny 点，Stop 不升成可驳回的门**（#31101，c_axapjb，用户选 A）：选 B 会破
  单一 deny 面并在单轮内隐式追加模型轮次；强门禁归编排层与合并闸（butler drive），带测试状态进下一轮走
  现有 `pre_prompt_inject`。
- **无障碍合并卡取方案 1：修 ①②④、暂缓 ③**（#31103，c_54vsqw，用户拍板）：③ 手机宽 44×44 触控目标属
  AAA 档且会撞穿刚合入的 composer 行布局；①②④ 是缺陷面。
- **趋势图读数按「名字 / 长描述 / 键盘入口」三件套补齐**（#31525，c_3yepjb）：`role=img` 下沉到内层
  `<g>`（否则后代对读屏不存在）；可访问名走 `aria-label` 不写 `<title>`（原生 tooltip 会叠在自绘气泡上）；
  键盘游标用 `role=slider`（只有滑块类控件让读屏放行方向键）。
- **判断「客户端支持某能力」要分两层：reader 认得 ≠ config 走得到**（#30101）：Paseo 0.21.5 两条客户端
  线路并存，`extends:"acp"` 走 GenericACPAgentClient（无 `createElicitation`），插件线才有
  `elicitation.form`；`clientCapabilities` 内层是普通 `z.object`，配置里塞 capability 从来不存在。
- **验收存疑率 50% 不当趋势读**（#31381，c_qegfx6，butler）：分母塌缩 + 外验 pass 不进分母；9 条存疑全是
  坑 8 无机械归因、0 次真越界、9 张全合并——只记录，不开机制卡。
- **「无卡分支」落地也要补收尾卡走 drive merge**（#31624，c_npgp6z）：主检出裸 `git merge` 会丢
  CHANGELOG「已进 main、未部署」条目、合并账 note 与 4 道闸；分支须以 `drive/c_*` 命名让 drive 认得出。
- **上游上下文/推理档位按构造点 opt-in**（#30505，0b47d4ec）：OpenCode 车道 `reasoning_effort` 与 ACP
  `context` select（default/300k，`SEEK_ACP_CONTEXT`）不改无 opt-in 调用方的请求字节。
- **版本号按 semver，新能力升次版本；v0.17.1 是用户拍板的例外**（#28240；#29778：避开次版本必须配
  减法卡的要求，把 ACP 回合中途压缩放进补丁号）。
- **上版已记、仍有效的决策（不逐条重述）**：定位「headless 执行引擎」现改文档口径（#24467 → #26981）；
  U3 内核倒置作为「第三波不开」的显式例外（#26950 / #26958 / #26977；kernel-deps 3 → 0）；工具减法理由
  改写为「无回归 + 上下文/冷启动」而非「省 43%」（#24476 → #26249；实修后裸核只省约 11%）；web_search 不
  下线改默认禁用（#26557）；预算只给活跃区、docs/prd 正解是归档（#26984 / #27003 / #28193）；pitfalls
  预算入合并闸、CHANGELOG 不入（#26691 / #26698）；AGENTS.md 瘦身五节移 `docs/agents-detail.md`
  （#26719 / #26721）；解冻门槛二改「平均人工等待 ≤120min」（#26700 → #26714）；CI 旧红先修再发版
  （#27126 / #27146）；二进制体积走「glamour 复制进仓、TUI 代码块不再高亮」（#27792 / #27802 / #27806）；
  dead option ≠ 默认分支死（#27951）；ACP「每项目一进程」不修多会话串项目（#27007 / #27834）；read 看图扩
  read 不另开工具、图片走追加 user 消息（#27252 / #27287）；「一律拒绝」三车道同做（#27624 / #27738 /
  #27827）；机器写入 user 消息按开头识别、子代理继承 safety_check（#27333 / #27337 / #27341）；网页评审
  P0 须代码核实后才开卡（#27902）；「开箱即用」做成机械闸（#28171）；第三波不开（#13073 + `v8.md` §9）；
  不做公开跑分（#2575 / #14002）；合并纪律（#24488 / #24082 / #27116）。
- **已晋升进仓内文档、不再在此复述**：前端源码上限重锚 280KB 并否决 `web` build tag（#22971）、体积闸
  delta 棘轮（#21750）、live 分类靠减法做真（#22070）、auto_compact 两车道同做（#21719）、散文约定进
  `internal/guards` 双刃 pin（#23177）、ACP 轮内注入契约（#24020）、外委执行以 `env -i` 重建等价为入闸
  条件（#24176）。

## 否掉的方案

- **把 Stop 升成可驳回的门 / 在 seek 内建与测试框架耦合的红绿状态追踪器**：#31101（用户选 A，维持
  「pre_tool 是唯一 deny 点」；强门禁属编排层）。
- **用 `visibility:hidden` 隐藏「复制全文」钮**：#29639 / #29779（与 `display:none` 一样移出 Tab 序，是
  假修；只能 opacity）。
- **ACP 压缩沿用分叉换 sessionId**：#29306；**改 PrePrompt 让压缩后第一次 Prompt 也触发**：#29899。
- **多选往原 `items` 对象上叠加 anyOf 或同时发 `type:"…"`+`enum`**：#29998 / #30057（互斥两分支；空
  `type` 在 zod 里静默通过）；**保留字段 `description`**：#30057（客户端拿它当正文把问句挤成标题）；
  **拿「客户端 schema 会拒」当防线**：#30025 / #30095（真实后果是落进 catch-all 第三支）。
- **照字面删 glamour 的 BaseURL 读分支**：#29214（1161/6651 渲染改变、原测试全绿——红线优先）。
- **字符串黑名单当 yolo 的中间档**：#29777（B3 撤销——清单永远不是上下文判断那一档，并进 OS 沙箱 c_5hdekz）；
  **「仓库不能声明不可逆/秘密」的缺口结论**：#29777（B2 事实错误，入库拒绝层早就在）。
- **手机宽主操作触控目标 44×44 本版做（c_54vsqw ③）**：#31103（暂缓；AAA 档，直接加 `min-width` 会撞穿
  composer 行布局，日后做只能用伪元素扩热区）。
- **趋势图写 `<title>` 当可访问名 / 把逐点数据表塞进本卡**：#31525（前者原生 tooltip 叠气泡，后者留给
  后续改进卡）。
- **主检出裸 `git merge` 落无卡分支**：#31624（丢 CHANGELOG 条目、合并账与 4 道闸）。
- **公开跑分作为目标**：#2575（用户否）；外部锚只做私有校准、永不外发（#14002）。
- **现在开第三波 / R3 / S2**：#13073 + `v8.md` §9（U3 倒置是其中的显式例外，#26950）。
- **把 E3 `plan-e2e` 写进 release lane**：#16405（record_only 行永不染色 = 把闸门关掉）。
- **由 agent 代拍安全面合并**：#24187；**抄 dsh 插件框架 / React 运行时**：`docs/dsh-analysis.md` §0/§8；
  web「抄皮不抄骨」（#16807）。
- **上版已记、仍成立的否法（不逐条重述）**：圆角就地取 2–3px（#28900）；ResponseFormat 本版做（#27901）；
  `go.mod replace` 裁 chroma / 靠删死码缩二进制（#27792）；为看图另开工具 / 图片放 tool 消息
  （#27252 / #27287）；修 ACP 多会话串项目（#27834）；照单全收网页评审 P0（#27902）；删
  `ansi/table_links.go` / controlplane speaker 链（#27951）；合并已宣布作废的分支（#27116）；带着 35 个旧
  CI 红发版（#27126，推翻 #27078）；给横滚容器加渐隐/滚动条提示（#27493 / #28454）；用计量 key 跑无人值守
  eval（#9336 + `v8.md` §9.1）；靠更严的 LLM 裁判治存疑（`docs/notes-strategy-review-2026-12.md` §2.1）；
  为 OpenDesign 建车道级注册表（#15199）；把常驻塞进核心 agent loop（`docs/prd/feature-remote-control-plane.md`
  §1.4）；退役前端源码合计线（#22365，改判 #22971）。

## 下一步

- **发布收口（主会话）**：v0.18.0 之后四张已进 main 未发版——c_qda7cc、c_rhfhxq、c_6iuinc、c_npgp6z
  （CHANGELOG「已进 main、未部署」）。下一版若是新 minor 要**补一刀减法**（v0.18.0 发行说明自记缺口，
  `v8.md` I5「每版一刀减法」）；另 macbook-air 停在 v0.15.2（#31469），root 安装位升级需人。
- **无障碍两卡收尾**：c_54vsqw（blocked：用户拍板方案 1 #31103；两次返工会话一 error 一未写回，重派 2/2
  封顶 #31629 → **需人工检查会话或主会话接手**）；c_3yepjb（review：验证存疑 2 项——坑 8 四处
  `~/.agents` 命中须人核、键盘无头自测因端口 18799 被占没跑成 #31631，验完即可走代拍）。
- **冻结到期复查 2027-01-03（`v8.md` §10）**：12-10 之后无新读数（#26700 为最新）；12-23 归因指出存疑率
  分母塌缩（#31381），复查前须重算一次过率与人工等待，到期未达门槛自动续冻 30 天。卡待开，建议
  `wake_at=2027-01-03T00:00:00Z`。
- **定位落库（主会话）**：projects 表目标句按 #24467 对齐（`vision.md` 已改，表仍是 11-17 版）。
- **ACP 真机**：Zed 真机手测仍未做（本机未装 Zed，`docs/evidence/c_n4p44k/evidence.md` §4；§2 的 4 轮是
  同通道能力声明替身）；判断「客户端支持 X 吗」要分两层——客户端 reader 认得 ≠ 这份 config 解析到的
  provider 会真调该 method（#30101：Paseo 0.21.5 两条客户端线路并存，`extends:"acp"` 那条没有 elicitation）。
- **验证 / eval 读数（主会话，有凭证时）**：eval 真车道重跑刷新 `eval/results`（trend 报告停在 12-19）；
  judge 真 key 复跑；fakekey 道只做零成本观测（#30449 / #30351）。
- **本稿口径（可复现）**：`project_get`（11-17 未变）+ `GET /events?since=2026-12-16T18:00:00Z`（至
  12-24T16:15Z 全仓 2,474 条；seek 437 条：decision 166 条，去掉派单/代拍噪音后 34 条）+ `GET /cards?
  include=done`（12-24T16:16Z）+ `git log main` + `scripts/weight.sh` / `kernel-deps.sh` / `web-gate.sh` /
  `go test -race ./...`（本树 16:37Z 跑完）。读数：内核 29 包违例 0、AGENTS.md 1,678 词、pitfalls
  519,490B、prd 382,295B、CHANGELOG 2,402B、前端源 245,242B、size-gate delta 116,083B、main 首父线 +44、
  seek 窗口新建 21 / done 35。
