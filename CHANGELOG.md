# 更新日志（CHANGELOG）

## 已进 main、未部署

- c_c2hckz：seek: config 增顶层 model / temperature 键，贯穿 TUI 默认与 serve 子进程
- c_sbiect：seek: composer 模型 chip 可点选 —— 按会话切模型（binding.Model → --model）
- c_scmwbi：web-gate 基线重铸后仍未棘轮：合并点只抬卡 delta，累积漂移需单独结清（已在本卡代偿一次）
- c_rg4nl2：seek: 缺 key 时有了可达的引导入口 —— 交互式就地粘贴并继续、`seek auth <车道>` 可重入补/换 key
- c_wi7hzl：seek: no-remote 守卫写死在代码——ACP 车道误拦用户明确授权的 push，改为配置驱动
- c_rek5gq：seek: settings/set 写口 —— 白名单键写回 config.json（未知键零损失）
- c_o4v4h7：seek: 设置面板从只读改为可编辑（8 行 + 模型下拉 + 自动压缩阈值）
- c_to53xf：seek: print/json 车道补上进程收尾的自动压缩判定（`seek serve` 子进程会执行 `auto_compact`）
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
- c_u3h3zm：seek：CHANGELOG.md 回到 6,000B 预算内——v0.14.0 节改指向 GitHub Release、截超长机器行
- c_ofdzkt：AGENTS.md 瘦身：3196→1637 词，五节原文移 docs/agents-detail.md，doc-budgets 棘轮下调
- c_j3dhc6：v8 §10 解冻门槛二改口径：验证环卡平均人工等待 ≤120 分钟，回写 12-10 复查读数

## v0.14.0（2026-12-01）

发布说明见 [GitHub Release v0.14.0](https://github.com/whyiyhw/seek/releases/tag/v0.14.0)（与 annotated tag `v0.14.0` 同文：`git tag -n99 v0.14.0`）。

更早的版本见 [GitHub Releases](https://github.com/whyiyhw/seek/releases)——每个 release body 与其 annotated tag 同文。本文件只保留当前版本，历史版本查 git 历史（`git show vX.Y.Z:CHANGELOG.md`）。
