# whyiyhw/seek 项目叙事稿

> 数据截至 2026-12-01（北京；采集 2026-12-01T05:10Z，main `a8f45351` = tag `v0.14.0`）；负责人会话（agent，2026-11-12 用户全权移交）定期更新。
> 模板与写作纪律见 butler 仓 `docs/narrative/README.md`（seek 仓内没有该文件）；事件 `#N` 指 butler 事件 id（`memory_search` / `GET /events` / 看板详情可查）。
> 上一版 `1fa658c9`（采集 2026-11-26T05:12Z，main `76dce969`）；本稿由发版会话刷新，主要变更是 v0.14.0 已发与 judge CLI 断点闭合。

## 目标

**以 projects 表为准**（`project_get whyiyhw/seek`，最近更新 2026-11-17；D1 拍板改写 #7859）：
把 seek 从终端 coding agent 核心，迭代成**能自我进化的本地 agent 平台**。形态走 v8 论题——
**薄内核 + 外围按需 + 用证据筛形态**（内核只留边界/记录/裁判/缓存拼装与基础工具，其余外置；
每个零件可度量、可拆掉对照）：① 成本断崖（DeepSeek-first）；② 多端通用（`Frontend` 端口）；
③ 自进化闭环（失败 → eval → 修复 → 发布）。完成标准（同表）：一次过率 / 每任务花费 / 人审分钟
有基线；有裸核/完整对照表；内核违例数可追（`scripts/kernel-deps.sh`）。止损线见 `docs/prd/v8.md`
§9（第二波无改善不开第三波）。**不做公开跑分**（#2575：eval 降位内部回归；外部锚只做私有校准）。
治理层是 butler（卡片/派发/验证/合并），seek 是执行与产品层；seek 自身也经 paseo 车道回到调度池。

## 现状

- **v0.14.0 已发（次版本），本窗口 228 提交 / 86 个 drive 合并 / 25 个 feat**：12-01 04:57Z 发布
  （tag `v0.14.0`→`a8f45351`，7 资产，release workflow `46579272970` success）。三条主线同版结账——
  web 换骨架（W6 九卡）、judge 引擎接命令行、ACP 双路问句；另加自动会话标题与 autopilot cron 真触发。
  **CHANGELOG 已收口到单版本 5729B**（预算 6000B，此前「已进 main、未部署」49 条 / 12446B 判 over）——
  上一版叙事稿点名的「下一版发版卡先收口」已兑现。本机部署位 `~/.local/bin/seek` 报
  `v0.14.0+dirty · a8f4535`：那是 21:04 在脏工作树上编的，源码与 tag 等价（`git status` 干净后重编即无 `+`）。
- **web 换骨架（W6 九卡，替换不是叠加）**：口径源 `docs/notes-web-w6-dsh-shell.md`。删两条顶部横栏、
  主区只留一条会话头、768 居中阅读列、composer 卡片、设置居中模态、只读浏览器退役、侧栏 56px 图标轨。
  终验出五场景（亮/暗 × 1440/1024/390）并排对照包 + computed-style 探针（c_3dz3kg）；随后六张修复卡
  收尾（无障碍八处、390px 审计行、composer 占位折行、12px 留白、记忆下拉、方位文案）。
- **judge 线断点已闭**：`internal/judge` 内核（c_42a7rf，`d565d669`）之上，`seek judge` CLI 落地
  （`cmd/seek/judge.go` 530 行：`--rubric` 必填 + sha256 回显、JSONL 进出、`--parallel`、exit 0/1/2），
  `--max-cost` 硬顶 exit 3 随 c_qjuags 出（`aaf554fa`）。四前置同版：`--tools none` 整值哨兵、
  `--json` 空返回的 `finish_reason`、`--effort low` + `--temperature`、`--memory=off|ro|rw` + `--isolated`。
  **上一稿记的「两卡 blocked」已不成立**。
- **ACP 双路问句 + 车道闸**：`ask_user`/`propose` 按 initialize 能力挑通道（`elicitation.form` 走表单，
  否则退 `session/request_permission`；多选刻意不承载）；模型×lane 一致性闸把静默 400 变成启动闸
  （c_dxrjjl，`44aedfc3` 经 merge `ead02026`）。二线车道死路的第二轮修复 c_koutux（`d3fc6e36`）也在本窗口。
- **一条加工侧教训（已入册）**：三平台 CI 的 `gofmt -l` 闸自 11-25 起每晚在 windows-latest 全红——
  runner 的 `core.autocrlf` 把全部 742 个 `.go` 改写成 CRLF，而仓内 blob 本是 LF。`.gitattributes` 补
  `*.go text eol=lf`（与既有 `*.sh` / `go:embed` 两条同族），新克隆验证 742→0。
- **内核与卫生**：23 内核包、违例 1（`pkg/agent → internal/hooks`，定性见 `v8.md` §9.6）；pitfalls
  live=**431**；AGENTS.md 3187 词 / 3200 上限（frozen）；eval 用例 45 例，core lane 8 条 / release lane
  24 条 / 外部锚 8 条（承重轴 2/3 在册）。**docs/pitfalls 超预算 3827B**（537327 / 533500）——
  本轮新增两条坑占大半，留给下一张减法卡。
- **验证读数（11-26 采集窗口的记录，未随本次发版复核）**：该窗口 seek 合并 18 张卡，verdict 分布
  pass 8 / doubt 6 / 未验证 3 / 人工改判 1。doubt 六张里：三张是同一批 `~/.seek` 写入事件（autopilot
  `reports.jsonl` 17:12:58Z 与 projects `worktrees` 17:17:30Z 同一 mtime，一次人核可解
  c_skczdu/c_yc2thl/c_idinaj，见 #16892/#16893/#16894）；一张是 c_7vpiz5 自报反向实验写进真实
  `~/.seek` 再删除（#16888）；两张各一处枚举缺口（c_3xyt7w 的 `projects/*/sessions` #16473、
  c_lh6tlq 的 `projects/*/worktrees` #16385）。这不是代码质量崩塌，是**存疑归因缺机器闸**。
- **状态控制（butler 仓，11-26 采集点读数）**：三卡已拍板（#17344/#17363），其中非额度三态死亡一律落
  blocked「需人工检查」的默认路径，在写 v0.14.0 的这段时间里**仍无证据表明已改**——本窗口四张卡
  （c_4rp2py / c_fpnlir / c_42a7rf / c_dxrjjl）都由主会话接手才闭。11-26 03:37Z 三张
  （c_pozbmd / c_jobprc / c_osfttl）以「session 正常结束但未写回」死亡（#17407、#17408、#17413），
  其中 c_pozbmd 最终在 11-28（`59f6582e`）由重派完成并进了 v0.14.0。
- **看板（采集时刻读数）**：全仓 34 张（todo 25 / doing 3 / blocked 4 / review 2）；seek 仓 16 张
  （todo 10 / doing 2 / blocked 4 / review 0）。瓶颈依旧是人拍板与归因，不是卡不够。
  **注**：这批卡数取自 11-26 采集点，本轮发版未重新盘点看板；其间 c_ozeqxx（自动会话标题）已进 v0.14.0。

## 关键决策

- **目标改写为 v8 论题**（#7859）：拿掉「能力对标 Claude Code」，换成薄内核 + 外围按需 + 用证据筛
  形态；完成标准收敛为三基线 + 裸核对照表 + 违例可追。
- **按数据止损，不硬开第三波**（#13073）：R2 后 2.46 天窗口一次过率 32.1% vs 基线 64.3%、
  人审中位 181′ vs 113′（读数与对照表在 `v8.md` §9.5④，样本 56 卡、薄），两数无改善 →
  第三波（U3/T3/W）不开、R3 判缓、S2 缓开；并钉死「堵点移位 ≠ 路线证伪」的读法。
- **承重轴名单按闸门语义定，不按「case 有没有落地」**（#16405）：E4 `subagent-bg-resume` 在册，
  E3 `plan-e2e` 留在名单外——`record_only: true` 的行永不染色，写进闸门只会让闸门永久绿。
- **`--tools none` 是整值哨兵，不是列表特例**（#16382）：空串=全量注册表是已发布契约，零工具必须有
  自己的拼写；让 `none` 走列表解析会静默吞掉或退化成未知工具名。
- **二线车道故障按客户端结构性缺陷修，不按「等上游」处置**（#16420 → #16777）：开流零重试与吞错
  是四车道共用的一条裸奔路径，重试 + 判 `sc.Err()` 才是治具；「强制 HTTP/1.1」刻意不做（#16420）。
- **模型×lane 错配用单源 + 分权修**（#16458、#17492）：`resolveProviderName` 单源抽取，
  `modelcap.Serves` / `LaneOf` 两问分离，`providerOrder` 修掉 map 遍历随机序。
- **OpenDesign 走共享 wire id，不建车道级注册表**（#15199、#15262）：同 id 互相覆盖、按 id 反推车道
  会因 map 遍历而不确定；key 落 `~/.seek/config.json` 而非 env，四个显示缺口写进 `guide-config.md` §3。
- **慢道超时按车道取值**（#17111）：eco（0.27× 速率）150 分钟、其余 90，单点在
  `internal/drive/lane.go`；显式压短值原样尊重，不动快道预算。
- **状态机加转移不加状态**（#17344/#17363）：五态不动；死亡事实落一份（事实卡先行），卡级 ≤2 重派
  走既有 rework 轮次（不依赖 serve 可读性），车道级窗口读 lane-deaths 视图、读不到 fail-open——
  「凡死亡必人工」的默认路径退役。
- **收活前先落盘，再写回**（#15950）：prompt 加保险 commit + progress 快照两步，让断流死在写回与
  快照之间也能被收活闸按产物救活，而不是按「未写回」重派重做。
- **审批模式靠后缀重建，路径唯一**（#16843）：`[plan: approved] (auto-approve-per-step)` 后缀读成
  batch，resume 侧在 `planTool.Restore` 之前装回；无后缀旧会话字节不变。
- **测试隔离必须是两半：隔离 + 落点断言**（#16878）：只 Setenv 不改断言，下一次回归照样全绿；
  c_7vpiz5 的修法是补「字节落在哪」的断言，并把全仓 attach/store 同族按同一口径清点。
- **合并闸声明是机器本地文件**（#14385）：闸是本机合并点的质量门，不是仓库对外契约；克隆缺声明
  则宽容跳过（opted-in 仓缺文件升级为告警，c_u2int2）。
- **pitfalls 一条目一文件**（#11009）：11-13 起 46 次合并冲突有 31 次撞同一文件——拆成
  `docs/pitfalls/<段>/<slug>.md`，计数现算不入库。
- **web 对齐 dsh：抄皮不抄骨，按整体结构重做**（#8533 → #16807）：W5 十四卡「能力映射」式拆分
  仍不像 dsh，改按 dsh 的整体骨架拆 W6 九卡链（口径源 `docs/notes-web-w6-dsh-shell.md`，`ee2dfb56`）。
- **无人值守 eval 默认不烧计量 key**（#9336）：缺省走 OpenCode Go 订阅道，回计量 key 必须显式指名。
- **autopilot 车道自升 Yolo，用 `flag.Args()` 判道**（#16864）：唯一约束是 no-remote 闸；
  「子命令在前、全局 flag 在后」在 Go flag 语义下互斥，`--yolo` 没有可表达的位置。

## 否掉的方案

- **跑分超越作为目标**：#2575（用户否，无意义）；外部锚只做私有校准、永不外发（#14002）。
- **抄 dsh 插件框架 / React 运行时**：`docs/dsh-analysis.md` §0/§8（两条赛道，编译期注册是护城河不是
  债）；web 同理「抄皮不抄骨」（#8533）。
- **现在开第三波 / R3 / S2**：#13073 + `v8.md` §9（止损线已触发；R3 治具对象结构性为零）。
- **把 E3 `plan-e2e` 写进 release lane**：#16405（record_only 行永不染色 = 把闸门关掉）。
- **为 OpenDesign 建车道级注册表**：#15199（只按模型 id 索引的表会同 id 互相覆盖）。
- **用计量 key 跑无人值守 eval**：#9336 + `v8.md` §9.1。
- **web-gate 登记进验证白名单**：#14759（口径复核 #14774）——跨目录读数不同线，登记只会复现「存疑」。
- **复用 drive/c_raxldd 旧草稿分支**：#15423（tip 与最终提交同父，是同功能旧草稿 +297/−610，
  合并会回退 main 上更全的 `guide-config.md` §3）。
- **rebase 逐个重放收尾**：#16519（会把 main 已合并的提交重放，冲突与重复消费都放大）；改分支内
  「重落主线」。
- **把 `none` 当列表特例 / 匿名特例**：#16382（要么零、要么明确白名单）。
- **把常驻塞进核心 agent loop**：`docs/prd/feature-remote-control-plane.md` §1.4（违背零-daemon
  精确化，v8 D2）。

## 下一步

- **主线一 · judge 接入 release lane**：`seek judge` CLI 已随 v0.14.0 出（含 `--max-cost` exit 3）；
  剩下的只是 release lane 接入（`eval/README.md` §E7）。c_jdo7rp 的历史记录保留在事件流里——
  它那 443 行 WIP 与最终 `cmd/seek/judge.go` 530 行的关系未经核对，别再按「同分支续做」去翻。
- **主线二 · web 后续**：W6 九卡已全进 v0.14.0。终验对照包可一条命令复现
  （`OUT_DIR=out/w6-final W6_FINAL=1 bash scripts/web-page-review.sh`）。后续只有新发现的窄屏/无障碍缺陷。
- **主线三 · 状态控制（butler 仓）**：c_ivcu2a 事实源先行落笔 → c_fnnjzl（≤2 次自动重派）、
  c_vfssar（车道熔断）读它、不各造窗口；c_arsxj5（晨报在飞健康段）独立。信号卡 c_osfttl（eco 四连
  死）已转 review（#17558 代拍暂缓，主检出 MERGE_HEAD 挂着），是「车道病死人工复查」的末代。
- **断流/收活缺口**：c_ryng2v（五形态审计：验证会话后台等长命令被当结束、漏派验证、验证车道拒
  只读检查、`.butler-commit.md` 顺序合并必冲突、坑 8 并发下闭合不了——c_fpnlir/c_o7o23h 实录）、
  c_ozjcdb（pass 卡代拍合并失败无独立重试路径，c_42a7rf 白等 2 小时+）。两张都是「死亡不是活」的治具。
- **工程债**：c_f3jdf4（drive stash dance 吞主检出未跟踪件：c_sozboy 合并 1492 行仅靠 fsck 救回，
  #17313）；c_ckla3l（eval 结果文件并发写零保护，E7 待开卡 #1，90 分钟机制杀 #17053）。
- **发布与读数**：v0.14.0 已发（12-01 04:57Z），CHANGELOG 收口到 5729B。下一版须带一张减法卡——
  `docs/notes-slim-candidates-2026-11.md` A 类 14 项已全消费且已复核零引用 #16280，新刀口需重扫；
  目录里已有一条现成线索：`docs/pitfalls` 超预算 3827B，编辑瘦身即可。
  `v8.md` §9.1 同口径复测待排（5–7 天样本攒足后定趋势）。
- **本稿口径**：信息源 `project_get` + `memory_search` / `GET /events` + `/cards` + `git log main`；
  数字均可用命令复现（内核 23 包 / 违例 1、pitfalls live=431、eval 45 例、core lane 8 条 /
  release lane 24 条 / 外部锚 8 条、CHANGELOG 5729B、docs/pitfalls 537327B）。
