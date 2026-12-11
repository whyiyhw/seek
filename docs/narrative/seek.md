# whyiyhw/seek 项目叙事稿

> 数据截至 2026-12-09（北京；采集 2026-12-08T19:55–20:20Z，main `38e2cdb1`）；负责人会话（agent，2026-11-12 用户全权移交）定期更新。
> 模板与写作纪律见 butler 仓 `docs/narrative/README.md`（seek 仓内没有该文件）；事件 `#N` 指 butler 事件 id（`memory_search` / `GET /events` / 看板详情可查）。
> 上一版 `af5a680e`（采集 2026-12-01T05:10Z，main `a8f45351` = tag `v0.14.0`）；本稿由负责人会话刷新，主要变更是定位收敛为 headless 引擎、30 天止血冻结生效、工具减法进入「先修测量」阶段。

## 目标

**以 projects 表为准**（`project_get whyiyhw/seek`，最近更新 2026-11-17T11:53Z；D1 拍板改写 #7859）：
把 seek 从终端 coding agent 核心，迭代成**能自我进化的本地 agent 平台**。形态走 v8 论题——
**薄内核 + 外围按需 + 用证据筛形态**（内核只留边界/记录/裁判/缓存拼装与基础工具，其余外置；
每个零件可度量、可拆掉对照）：① 成本断崖（DeepSeek-first）；② 多端通用（`Frontend` 端口）；
③ 自进化闭环（失败 → eval → 修复 → 发布）。完成标准（同表）：一次过率 / 每任务花费 / 人审分钟
有基线；有裸核/完整对照表；内核违例数可追（`scripts/kernel-deps.sh`）。止损线见 `docs/prd/v8.md`
§9（第二波无改善不开第三波）。**不做公开跑分**（#2575 / #14002：eval 降位内部回归；外部锚只做私有校准）。

**表外补注（待落库对齐，不假装读到了）**：2026-12-07 用户拍板把形态进一步收敛为「**headless 执行
引擎**」，不做大而全的个人计算机终端（#24467，依据 `docs/notes-strategy-review-2026-12.md` §3/§4）。
projects 表**尚未收录**这一条；落库由主会话完成，届时本段与表一起改。治理层是 butler（卡片/派发/验证/
合并），seek 是执行与产品层；seek 自身也经 paseo 车道回到调度池。

## 现状

- **窗口体量与部署位**：main `38e2cdb1`，自 `v0.14.0`（`a8f45351`，12-01 04:57Z 发布）以来 main 首父线
  净增 **30 个提交**（25 次分支合并 = 24 条 drive 分支 + 1 条 `fix/e2p7nc-gitignore`，加 5 笔直落：
  4 笔文档 + 1 笔 web-gate 棘轮），可达提交 **138 个**；v0.15.0 未发。本机部署位 `~/.local/bin/seek` 报
  `v0.14.1-0.20261207014513-38e2cdb1b56a`（12-07 01:45Z 构建），源码即 main 尖端，工作区干净即无 `+`。
- **30 天止血冻结已生效**（12-04 06:42Z 落笔，至 2027-01-03）：Web 工作台与自进化元系统**只修 bug**，
  禁新面板 / RPC / 蒸馏层（v8 §10，#23127）；§10 同时明文把 pitfalls 归档、工具裁剪、内核倒置划在
  冻结面之外。冻结期内 Web 面落地的改动全是修缺陷（c_wmiifc 表格分列 / c_mrdc7c 代码块折行 /
  c_o5s667 设置开关行 / c_whhdvj composer chip / c_uolixi 表单标签与框线对比度），体积两张
  （c_tlkp4n / c_scmwbi）在冻结起点之前已合；**ACP 两道新能力不在冻结面内**（c_c26s26 / c_jvz5cu），
  照常推进。**解冻要判的两个数没有新读数**——最近一次是 11-22 窗口（一次过 32.1% / 人审中位 181′，
  v8 §9.8，56 卡、薄），复查时必须重测。
- **前端预算口径分家并落进机器闸**：`scripts/web-gate.sh` 两条独立线——前端源 raw ≤280KB
  （286,720B；当前 229,540B，余 57,180B）、二进制净增 ≤204,800B（pin 32,034,048B，按 delta 棘轮）。
  §4.3 旧的「<200KB 前端源合计线」被重锚替换（#22971），绝对值 pin 入口 `--update-baseline` 退役
  rc=2（#21750）。**两线永不混用**是拍板原文。
- **ACP 两条新能力落地**：外委终端（`terminal/create` → 卡片嵌真终端流；凭证用 `env -i` 重建做等价，
  做不到等价就不外委，#24176 / 合入 #24204）；轮内注入（回合中第二条 prompt；成功 `end_turn` +
  `_seek_turn_stop{injected}`，失败 `-32000` 拒绝不再排队，#24020 / 合入 #24041）。
- **工具减法进入「先修测量」阶段**（#24476）：c_bf4q4x 在 review（修消融测量：命中>prompt 的账、
  3 遍取中位、补长会话与 plan 探索 case）；后两张 **blocked 等它合入**——c_fwukll（删 wakeup +
  references，连 `internal/lspclient`）、c_pqagvp（压 memorytool/skillinstall 描述）。审计口径在
  `docs/notes-tools-slim-2026-12.md`：11 个非核心包 19,307B/请求前缀开销，真正可动的三件约
  −1,511 行（含连带包 lspclient 751）。
- **内核与卫生**：23 内核包。`scripts/kernel-deps.sh` 报 3 条内核→外围边，`internal/guards` 已把
  三条**全 pin 为「已承认」**（#23177）——而 `v8.md` §9.6 仍写「真违例 1」，两处口径**未收口**
  （下一步列了收口项）。pitfalls live=**450**（absorbed 20 / 37 段），532,483B / 533,500B
  （余 1,017B）；AGENTS.md 3,196 词 / 3,200 上限（frozen）；eval 45 例（core 8 / release 24 /
  外部锚 8）；**CHANGELOG 9,041B / 6,000B 超 3,041B**（`selftest.sh weight` 判 over，软建议非闸）。
- **验证读数已过期，如实标注**：11-22 之后没有重算批次读数（v8 §9.8 的三数仍是 11-22 窗口值）。
  本窗口逐卡点名：c_xo4ih4 独立验证 pass 3/3（#23130）；c_mrdc7c / c_o5s667 / c_whhdvj / c_uolixi /
  c_owui7w / c_yu7tfy 验证 pass 后代拍合并。四张不是顺风：c_xghkv5 的独立验证**没出 pass**（验收②
  读数由主会话事后补，不能顶替 verdict），且分支改了 AGENTS.md，代拍驳回（#23971）后由用户拍板才合
  （#24019）；c_jvz5cu 因落「安全面」被代拍驳回（#24187），用户明确指示后才合（#24204）；
  c_tlkp4n 与 c_c26s26 先遭代拍驳回（#22365 / #23090），用户拍板（#22971 / #24020）后才合。
  **仍没有合成一次过率 / 人审分钟**——叙事稿不替代台账，这里只记「该复测」。
- **看板（12-08 19:55Z 快照 + 20:0xZ `/cards` 采集）**：seek 仓在飞 **4 张**（blocked 2 / review 1 /
  doing 1）；全仓在飞 **17 张**（review 8 / todo 5 / doing 2 / blocked 2）。瓶颈仍是人拍板与归因，
  不是卡不够。

## 关键决策

- **定位取「headless 执行引擎」，不做大而全终端**（#24467，用户 12-07 拍板）：前缀缓存的成本优势、
  单二进制、OS 沙箱、worktree 并行都是引擎型底子；终端路线高频截屏会打穿文本前缀缓存，常驻守护也和
  「零 daemon」冲突。本次只定了这一条，协议优先还是 SDK 优先仍未拍板。
- **工具减法先修测量、再动刀，且按「能力回归」而非使用率判去留**（#24476 → #24159）：复算 11-18 消融
  发现两行「命中>prompt」的账，扣除后「省 43%」可能只剩约 26%，测量不修不能支撑删工具决策；分档判据是
  「删了会不会造成能力回归」——git / list_dir / webfetch 是内置只读子 agent 的唯一入口（bash 只读白名单
  里没有等价物），monitor 与 `run_in_background` 成对，webfetch 的 URL 闸无 bash 等价物。使用率只作辅助。
- **体积闸的判据从绝对值 pin 改成 delta 棘轮**（#21750）：闸本身是活的（能跑、能判红、能回滚），漂移的
  成因是「绝对值 pin 记的是哪个目录量的」而非代码增长；`--update-baseline` 退役 rc=2，`--ratchet <±N>`
  只位移 delta 并逐项拒绝坏输入。
- **前端源码上限重锚 280KB 并并入硬闸，否决 `web` build tag**（#22971，用户拍板五项）：旧线是被注释撑破
  的（321,457B 里 124,275B 是注释），删注释当场红 5 个测试（含 Lucide 许可证声明钉），等于用断言覆盖换
  字节；web 是 serve 唯一面向用户的 frontend 且 voice 强依赖它，默认构建不拆分。
- **30 天止血冻结写进 PRD 而不是 AGENTS.md**（#23127）：AGENTS.md 是每会话付费的常驻指令面；冻结带期限
  （至 2027-01-03），过期即失效，放 `v8.md` §10 与 30 天周期同寿，解冻后不会继续误导读者。
- **散文约定机械化进 `internal/guards`（纯静态 AST 闸 + 双刃 pin）**（#23177）：判据天然属于
  `go test -race`（CI 三 OS 都跑），不必再往 selftest 白名单加条目；不做 `go list` 子进程，能一次扫完
  发布矩阵六个目标。单向白名单会腐化成橡皮章，所以现存边必须存在、新边必须不存在，pin 过期也红。
- **「live」分类靠减法做真，不改标、不只改文案**（#22070 用户拍板 A → #22054）：删掉 executor 的
  config 快照字段（`Model` / `Temperature` 与两处 argv 转抄），让子进程自己读 config；分类是「键的生效
  面」这一事实的载体，实现与分类必须同源。
- **`auto_compact` 两车道同做，不留永远为空的枚举组**（#21719 → #22348）：`tui_only` 分类在该卡收尾时
  整组删掉，避免第二份真相；print 只多一行 stderr，只做 json 会让 `seek -p` 与 `seek -p --json` 行为分叉。
- **ACP 轮内注入契约按 A 案，wire 契约归人定**（#24020，用户 12-06 拍板）：成功回 `end_turn` +
  `_seek_turn_stop{injected}`（v1 客户端丢弃未知 tag），注入失败直接 `-32000` 拒绝不再排队；`c_n3hdal`
  的拒绝分支与空文本副作用一并接受。这是长期契约，已写进 ACP PRD §9。
- **外委执行以「`env -i` 重建等价」为入闸条件**（#24176，合入 #24204）：客户端用自己的进程环境起终端、
  `terminal/create` 的 env 只能追加，`env -u` 按名删只抓得到 seek 自己想得到的名字；做不到等价（Windows /
  找不到 env / 非法 UTF-8 / 挂了 OS 沙箱）就不外委、回本地执行。`_meta` 放 `tool_call_update` 的 update 级。
- **拍板落地由主会话直接合并，不走「解卡」**（#24488 教训）：对 review 卡解卡会把它翻回 todo，被调度器
  原样重派重验又回到 review 原点。
- **合并收尾失败不得跳过合并账**（#24082）：`drive merge` 在删分支被 git 拒绝后直接退出，阶段 6 的合并账
  没写，BoardTop 就把已合并的卡一直算作待合并——根因修复已另开卡。
- **承重轴按闸门语义定，不按「case 有没有落地」**（#16405）：E4 `subagent-bg-resume` 在册，E3 `plan-e2e`
  留在名单外——`record_only: true` 的行永不染色，写进闸门只会让闸门永久绿。
- **`--tools none` 是整值哨兵，不是列表特例**（#16382）：空串=全量注册表是已发布契约，零工具必须有自己
  的拼写；让 `none` 走列表解析会静默吞掉或退化成未知工具名。

## 否掉的方案

- **退役前端源码合计线、降级为趋势读数**：#22365 代拍驳回（改判见 #22971——重锚 280KB 硬闸，不是退役）。
- **启用 `web` build tag 拆分默认构建**：#22971 ① 否决（web 是 serve 唯一已交付 frontend，voice 强依赖）。
- **用绝对值 pin 的体积闸**：#21750（`--update-baseline` 退役 rc=2）。
- **把 live 分类改标 restart、或只改文案**：#22070 用户拍板 A 否（按返工口径把 live 做真）。
- **只做 json 车道的自动压缩**：#22348（同一 `endCompact`、同一收尾点，print 只多一行）。
- **公开跑分作为目标**：#2575（用户否）；外部锚只做私有校准、永不外发（#14002）。
- **现在开第三波 / R3 / S2**：#13073 + `v8.md` §9（止损线已触发；R3 的治具对象结构性为零）。
- **把 E3 `plan-e2e` 写进 release lane**：#16405（record_only 行永不染色 = 把闸门关掉）。
- **用计量 key 跑无人值守 eval**：#9336 + `v8.md` §9.1。
- **靠更严的 LLM 裁判治存疑**：`docs/notes-strategy-review-2026-12.md` §2.1（存疑主体是治理层的归因/范围
  裁定，解药是机器可自证的 Scope 与验收契约，不是再叠一层裁判）。
- **抄 dsh 插件框架 / React 运行时**：`docs/dsh-analysis.md` §0/§8（两条赛道，编译期注册是护城河不是债）；
  web 同理「抄皮不抄骨」（#16807）。
- **为 OpenDesign 建车道级注册表**：#15199（只按模型 id 索引的表会同 id 互相覆盖）。
- **把常驻塞进核心 agent loop**：`docs/prd/feature-remote-control-plane.md` §1.4（违背零-daemon 精确化）。
- **由 agent 代拍安全面合并**：#24187（代拍驳回留 review，等用户 #24204 明确指示后才合）。

## 下一步

- **主线一 · 工具减法（three-step）**：c_bf4q4x（review，验收含把第二份对照表回填 `v8.md` §9.2：
  中位数花费比 / 每遍比值 / 命中率，命中>prompt 一栏为 none）→ 合入后把 c_fwukll（删 wakeup +
  references + `internal/lspclient`）与 c_pqagvp（压 memorytool/skillinstall 描述）翻回 todo 并行。
  **websearch 下线与否仍待人拍板**（不在这三张卡内，#24476）。
- **主线二 · 定位落文档（尚无卡，等用户 review）**：`docs/positioning-headless`（worktree
  `../seek-wt-positioning`，HEAD 仍在 `e437eb3a`）有 4 个 PRD 文件改动未提交（README / v8 / vision /
  feature-remote-control-plane），待用户 review（#24476 末句）；合入同批由主会话把 projects 表目标按
  #24467 对齐（表与稿一起改）。
- **主线三 · judge 的下一程（尚无卡；上一稿的「接 release lane」已兑现）**：`seek judge` CLI 随 v0.14.0
  出齐（含 `--max-cost` exit 3）；judge 判分已在 release lane **在册为闸**——`read-tail-fact` 的
  `expect.json` 写着 `judge.mode=gate`（15fbd14a，卡 c_xhbqae，2026-11-24 用户拍板开 gate；
  校准 agreement 0.88 / false-pass 0）。`code-review-effort-low` 同为 gate 但 `record_only: true`，
  judge 判红不染 exit code。余下的是「要不要扩大到更多 case」＋真 key 的 5 轮复跑
  （`eval/README.md` §Judge 层），两者都归主会话/人（无人值守道假 key 纪律）。
- **主线四 · 冻结到期复查（卡待开，建议 wake_at=`2027-01-03T00:00:00Z`）**：到期判两数（一次过率
  ≥75% / 人审中位 ≤30min）→ 达则解冻、未达续冻一次（`v8.md` §10）。**前置是攒够 5–7 天样本先复测**
  （建议先落一张「v8 §9.8 同口径复测」卡，无 wake_at）。
- **口径与预算收口（无卡，勘误级）**：① 内核违例口径两处不一致（`v8.md` §9.6「真违例 1」vs guards
  三边全 pin，#23177）——要么改 §9.6 的「真违例」定义（承认边不算），要么拆 pin。② CHANGELOG 9,041B /
  6,000B 超 3,041B，`docs/pitfalls` 只剩 1,017B 余量——下一版减法卡的现成刀口。
- **遗留手动作（车道能力外）**：v0.14.0 的 GitHub Release 正文若仍是 goreleaser 自动生成列表，
  需人跑 `gh release edit v0.14.0 --notes-file docs/release-notes-v0.14.0.tagmsg`——发版会话当时被
  no-remote 闸拦住（#21240），本稿未能复核是否已补。
- **本稿口径**：信息源 `project_get` + `memory_search` / `GET /events`（12-01 以来 150 条 seek decision，
  其中 86 条是派单噪音）+ `/cards?include=done` + `git log main`；数字均可复现（内核 23 包、pitfalls
  live=450、eval 45 例、lane 8/24/8、CHANGELOG 9,041B、pitfalls 532,483B、前端源 229,540B、
  二进制 pin 32,034,048B）。
