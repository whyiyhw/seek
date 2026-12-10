# 更新日志（CHANGELOG）

## 已进 main、未部署

- c_c2hckz：seek: config 增顶层 model / temperature 键，贯穿 TUI 默认与 serve 子进程
- c_sbiect：seek: composer 模型 chip 可点选 —— 按会话切模型（binding.Model → --model）
- c_scmwbi：web-gate 基线重铸后仍未棘轮：合并点只抬卡 delta，累积漂移需单独结清（已在本卡代偿一次）
- c_rg4nl2：seek: 缺 key 时有了可达的引导入口 —— `seek --provider=X` 交互式就地粘贴并继续、`seek auth <车道>` 可重入补/换 key（无参数印凭证来源表、`seek auth help` 自带帮助），非交互车道照旧单行报错；「交互式」判据改用 isatty（`< /dev/null` 不再被当成有人在敲键盘），车道判别改读 `flag.Args()[0]`（` --provider=X goal` 这类前置标志不再漏过无人值守闸）
- c_wi7hzl：seek: no-remote 守卫写死在代码——ACP 车道误拦用户明确授权的 push，改为配置驱动
- c_rek5gq：seek: settings/set 写口 —— 白名单键写回 config.json（未知键零损失）
- c_o4v4h7：seek: 设置面板从只读改为可编辑（8 行 + 模型下拉 + 自动压缩阈值）
- c_to53xf：seek: print/json 车道补上进程收尾的自动压缩判定 —— `seek serve` 每轮派生的 `seek -p … --json` 子进程终于会执行面板里开着的 `auto_compact`；fork 机制收进 `internal/compact` 单一实现，JSONL 增 additive 的 `compact` 行，`agent_end.session_id` 指向新子会话（控制面据此回绑，executor 零改动）
- c_oxcixv：重试预算重做：传输层重试收敛到 pkg/retry（5 次阶梯 + 失败分类 + Retry-After）
- c_u4bukb：cmd/seek 的 guard 用例被 ambient SEEK_REMOTE_GUARD 污染——补 t.Setenv 与子进程隔离，让派单车道 go test 不再假红
- c_tlkp4n：seek: 前端源超 §4.3「全部前端源 <200KB」线 ~114KB——处置（前端减法 or escape hatch 评审）
- c_xo4ih4：减法/止血：在 PRD 中写死 30 天冻结期（Web/controlplane 与自进化元系统仅修 bug）
- c_wmiifc：seek·手机宽：对话里的 Markdown 表格列被压碎（表头「待办数」竖排三行）
- c_mrdc7c：seek·手机宽：工具调用代码块长行不折行、右侧被裁且无滚动提示
- c_o5s667：seek·设置：服务配置里两个复选框的标签被挤成窄列、折成 3 行
- c_whhdvj：seek·手机宽：composer 的「模型」按钮被挤成「模…」/「模」
- c_xghkv5：减法/止血：把最高频 Pitfalls 规则机械化为编译期/单测门禁（不碰 docs/pitfalls）
- c_c26s26：ACP: 轮内用户输入接线 —— 第二次 prompt 注入到在跑回合（引擎能力已有，缺 wire 契约决策）
- c_uolixi：seek·通用·改进：设置表单控件无可编程标签、全页无 h1、输入框边框对比度 <3:1
- c_yu7tfy：docs/pitfalls 超预算 26063B —— 减法：下沉退役主题 + 修死引用 + 压高段条目（压到闸绿即止）
- c_owui7w：减法/止血：盘点 internal/tools 非核心工具引用面与 eval 绑定，产出删减清单
- c_jvz5cu：seek ACP: bash 走客户端终端（terminal/create → 卡片嵌 terminal 块），让 Paseo/Zed 渲染真终端流
- c_e2p7nc：seek：捞回 drive/c_ru7rbn 未落地的两条 pitfall（.gitignore 行已落），落完删分支
- c_ckgm6k：叙事稿提炼：seek
- c_bf4q4x：seek：修裸核消融测量——命中>prompt 的账、3 遍取中位、补长会话与 plan 探索 case（工具减法 1/3）
- c_fwukll：seek：删 wakeup 与 references 工具（连带 internal/lspclient）——工具减法 2/3，等 1/3 的测量修好
- c_pqagvp：seek：压缩 memorytool 与 skillinstall 的工具描述（行为不变）——工具减法 3/3，等 1/3 的测量修好
- c_pwlju4：seek：web_search 改为默认禁用、config "web_search": true 开启（用户拍板 2026-12-10）
- c_agq2v4：seek：headless 车道（-p/-json/rpc/goal/autopilot/benchmark/dream）不再挂 ask_user/propose，提示/模式提醒/拒绝提示同步改散文口径——工具减法 4/4
- c_4x5oms：seek：docs/pitfalls 编辑式瘦身——压长条目、合并同段重复，回到预算下并留 ≥15KB 余量
- c_lfqdk3：seek：docs/pitfalls 体积预算纳入合并闸（weight.sh 只报告不拦，c_fwukll/c_pqagvp 因此超预算漏过）

## v0.14.0（2026-12-01）

v0.14.0 — 把三件半成品结账的次版本。**web 换骨架**：不往旧骨架上叠能力，照 dsh 的整体结构重做——删掉两条顶部横栏、主区只留一条会话头、对话流收进 768 阅读列、输入区变 composer 卡片、设置改居中模态、只读浏览器退役；九张卡串行换完，五场景（亮/暗 × 1440/1024/390）并排对照 + computed-style 探针留证。**判读引擎走到命令行**：`seek judge` 有了 JSONL 进出、有界并发、四个退出码与 `--max-cost` 硬顶，配套的零工具面、记忆三态、`--effort low`、`--temperature` 一并到位。**ACP 补上第二条问句通道**：没申报 `elicitation.form` 的客户端退到 `session/request_permission`，同时把「模型 id 与会话车道错配」从静默 400 变成启动闸。

前缀缓存：sysprompt 字节未动；工具面只有一条 schema 变了（`agent` 的 provider 枚举加 opendesign），升级后首轮需重新 prefill，其后照常命中。

### Notable changes

- **web 换骨架（W6 九卡：替换，非叠加）**. W6-1 视觉底座（全页等宽换系统无衬线 + token 按 dsh 实测定值）；W6-2 骨架（`#status`/`#bar` 两条横栏删除，侧栏接管品牌/新会话/导航/设置）；W6-3 对话流（768 居中阅读列，用户气泡/助手无框/工具单行/系统灰行四形态，实时与历史收敛到同一套 DOM）；W6-4 输入区（composer 卡片 + 元信息行，空态 Hero 居中）；W6-5 点会话即进入（只读浏览器退役，首条消息时懒 `/resume`，「看 ≠ 切」不变）；W6-6 设置改居中模态；W6-7 资产面板归位；W6-8 侧栏收起成 56px 图标轨（≤1024 自动收、≤480 常驻 + 抽屉）；W6-9 终验对照包。随后六张修复卡：无障碍底线八处（标签/role/main/焦点环/选中态/17px 小钮）、390px 审计行结论被截断、已绑定态 composer 占位折行被裁、两侧真的各留 12px、记忆下拉窄屏、空态与方位文案跟着布局走。

- **判读引擎（judge）接线**. `internal/judge` 内核之上落 `seek judge`：`--rubric` 必填且 sha256 回显、JSONL 进/出、`--parallel 1..16`、退出码 0 全判完 / 1 有未判行 / 2 用法错 / 3 `--max-cost` 触顶（输出文件仍完整，下批可续）。四个前置同版落地：`--tools none` 是整值哨兵（空列表仍是「全量注册表」）、`--json` 空返回有机器可判定信号（`turn_end.finish_reason`）、`--effort` 加 `low` 档且 `--temperature` 不写就不发键（0 与缺席是两个 wire 状态）、`--memory=off|ro|rw` 与 `--isolated` 把记忆链从 `--no-save` 正交拆出。`--tools` 校验前移到 MCP fork 之前——写错一个工具名不该先加载九个 MCP 工具。

- **ACP：双路问句 + 车道闸**. `ask_user`/`propose` 在 initialize 按能力挑通道：申报 `elicitation.form` 的客户端走表单（Zed 零变化），其余退到 `session/request_permission`（每题一个选择题弹窗，选项全 `allow_once` + 末尾 `seek:skip`）。多选刻意不承载——每项拆 yes/no 会退化成普通审批对被 auto-accept 静默全选，等于伪造答案。Paseo 0.17.4 不申报 form 且无 handler 是实测结论。同侧还落模型×lane 一致性闸：宿主只回传网关 wire id 时会落进官方车道 400，改为启动即点名该钉的 lane（`modelcap.Serves`/`LaneOf` 分权、`providerOrder` 修 map 随机序、opendesign 子代理路由）。

- **无人调度与记账**. cron 触发的 autopilot run 拿到真 trigger 并加计量 key 闸（无人值守不烧 per-token key）；车道自升 pref 到 YOLO，flag 两种位置形状收口；R2 verdict 落盘为 append-only JSONL；ASR 用量接进 `voice-usage.jsonl`（`pricing.ASRCost` 此前零调用方）。

- **会话标题**. 首轮自然结束后用一次 Flash 命名会话，写进 transcript 拥有的 header（additive 字段，schema 仍 3）；回退序固定为「人工改名 > 生成的 header > 派生首行」；`--no-title` / `config auto_title` 可关，`seek -list` 补 TITLE 列，serve / ACP / `-list` 共用一处解析。

- **可靠性**. 握手预算 10s → 20s（克隆 `DefaultTransport`，proxy/HTTP2 原样），超时类失败退避 3s 而非与瞬时 reset 共用的 500ms——`TLS handshake timeout (after 2 attempts)` 不再判死整轮；`resolveProviderName` 优先级改为「显式 `default_provider` > key 探测」，声明缺 key 启动即报错而非静默换道；后台记忆管线（dream/distill/memory_observe/skill-distill）改走订阅网关。

- **卫生（两条真 bug）**. ① CI 首闸 `gofmt -l` 在 windows-latest 上自 11-25 起每天全红：runner 的 `core.autocrlf` 把全部 742 个 `.go` 改写成 CRLF，而仓内 blob 本是 LF——`.gitattributes` 补 `*.go text eol=lf`（与已有的 `*.sh`/嵌入资产两条同族）。② 审批卡 `decideApproval` 先投递决定、后广播 resolved 回执，子进程读完 stdin 的输出会抢在回执帧之前——回执先行，投递在后。另：`plan` resume 恢复 `(auto-approve-per-step)` 后缀并回写 `Session.Plan`；`skill_commit` 成功后删掉暂存父目录；两处测试把 `SEEK_HOME` 钉进临时目录（此前 PDF 落进真实 `~/.seek`）。

- **减法**. `docs/pitfalls` 编辑瘦身（287 条删冗余不删事实）与 `docs/prd` 四篇归档——都是「行为不变」的那种删。

更早的版本见 [GitHub Releases](https://github.com/whyiyhw/seek/releases)——每个 release body 与其 annotated tag 同文。本文件只保留当前版本，历史版本查 git 历史（`git show vX.Y.Z:CHANGELOG.md`）。
