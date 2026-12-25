# 更新日志（CHANGELOG）

## 已进 main、未部署
- c_qda7cc：seek·通用：审批卡 .apcard 的 box-shadow 把整段阴影值当颜色用，整条声明失效，审批卡浮在页面上没有投影（仅 DOM 证据）
- c_rhfhxq：seek·手机宽：未绑定工作区时 composer 工具条破版——「选择工作区」截成「选择工…」、+ 与麦克风钮压成 30×36 椭圆，而此时被禁用的「模型」钮仍占 63px 不让位
- c_6iuinc：seek·审计·手机宽：日志行折成两行后，同一条的两行间距（29–30px）反而大于相邻两条（18–19px），第二行读起来像下一条的开头
- c_npgp6z：seek·projectmd：AGENTS.md 作用域改成「项目边界」——~/AGENTS.md 与兄弟仓的说明不再冒充全局指令
- c_jaaf6p：叙事稿提炼：seek
- c_vbjp3z：CI·Windows 红：projectmd e2e 用 $HOME 冒充家目录，而 Windows 的 os.UserHomeDir 只认 %USERPROFILE%
- c_conoes：seek·skill：符号链接装的技能槽位（`ln -s` 到 ~/.agents/skills）被静默丢弃——`IsDir()` 报的是链接自身模式，`seek skill list` 与 ACP 都看不见，且无处报警
- c_qi3l36：seek·ACP：实现并申报 `session/close`（此前 29/29 次回 -32601、会话表无删除路径，进程 7h23m 到 144MB RSS）——关闭先存盘再丢内存态，transcript 不动；关闭后的 prompt 明报「was closed」而非静默回落
- c_zo7iao：跟进：Paseo initialize 手写 clientCapabilities 掐死 seek 终端与压缩标记车道（上游 #14774）
- c_fokbpm：docs 站：6 个手写 HTML 页的 12 处 `href="guide-*.html"` 照抄了 .md 文件名（实际页是 `*.html`），线上全 404——去掉 `guide-` 前缀，`scripts/gendocssearch` 加相对链接校验并挂进 web-gate

## v0.18.0（2026-12-21）

发布说明见 [GitHub Release v0.18.0](https://github.com/whyiyhw/seek/releases/tag/v0.18.0)（与 annotated tag `v0.18.0` 同文：`git tag -n99 v0.18.0`；源文件 `docs/release-notes-v0.18.0.tagmsg`）。

安全与刹车：yolo 车道可开 OS 写沙箱（`sandbox.enabled`，只管写，缺后端启动即失败）；`hooks.toml` 新增声明式 `[deny]`；工具输出按凭证变量的值脱敏为 `[redacted]`。回合级上限：`--max-total-tokens`（默认 100M）、`--max-wall-clock`（默认 2h），`max_turns` 触顶改报 `max_turns` 并发可见提示（ACP 响应 `max_turn_requests`，`SEEK_ACP_MAX_TURNS`）。回合中途自动压缩补齐 TUI 与 print/json，压缩回执附一段确定的规则块。ACP：会话上下文封顶 select（`context`，default/300K，`SEEK_ACP_CONTEXT`）、OpenCode 车道 `reasoning_effort`、多选发 titled items（人话标签上屏）、压缩提示走能力门控 `compaction_update` + 可见文本回退。MCP 结果钳到 32 KiB 并接重复调用守卫；`read` 显式 limit 生效；工具 schema 补齐 `maximum`/`maxItems`；Web 对话区补三处无障碍语义并修掉翻页脚残留；`opencodeauth` 新机器首次写盘不再丢 token；子代理 failed 事件带 `cause`；四条架构契约转为机械守卫。减法：本版未出减法卡（缺口，记在下一版）。

更早的版本见 [GitHub Releases](https://github.com/whyiyhw/seek/releases)——每个 release body 与其 annotated tag 同文。本文件只保留当前版本，历史版本查 git 历史（`git show vX.Y.Z:CHANGELOG.md`）。
