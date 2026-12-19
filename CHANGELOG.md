# 更新日志（CHANGELOG）

## 已进 main、未部署

- c_e4th3j：seek·会话：/compact 之后注入式规则（memory / pre_prompt hook）断档到下一句话——回执里补一段确定的规则块，不复制 system prompt
- c_qy37cr：seek·通用·改进：空的全新会话在手机宽多出一条「— 已到末尾 —」，桌面同态没有（12/26 对 05/19）
- c_tbg7zi：seek·无障碍·改进合并：对话区三处语义缺口（工具调用钮无 aria-expanded、整轮「复制全文」键盘够不到、消息区无 role=log）
- c_5hdekz：seek·安全：把已有的 OS 沙箱接线到 yolo 车道（它现在只挡写，不挡读）
- c_ueixka：seek·安全：hooks.toml 加声明式 [deny] 段（把「不可回滚」写成可审计的数据，而不是一段 shell）
- c_w5afz4：ACP：multi-select 改用 titled 变体（items.anyOf），让人话标签真的上屏
- c_ple2ns：seek·安全：工具输出按**值**脱敏（只认 childenv 已判定的凭证变量名所对应的值），接在 buildToolResultMsg 这一个汇聚点——密钥一旦进 transcript 就永久留存
- c_27c6j7：seek 文档：hooks 指南补 SEEK_* 环境变量表与 toml schema，修 CLI/observer 计数漂移
- c_vdcv4j：ACP：压缩提示走能力门控 compaction_update + 可见文本回退
- c_effcrr：fix(opencodeauth): 新机器首次 auth opencode 写盘丢 token（atomicfile 父目录未建）
- c_tmtksv：回合中途自动压缩统一到 TUI + print/json（midturn-compact 第二/三批）

## v0.17.1（2026-12-18）

发布说明见 [GitHub Release v0.17.1](https://github.com/whyiyhw/seek/releases/tag/v0.17.1)（与 annotated tag `v0.17.1` 同文：`git tag -n99 v0.17.1`；源文件 `docs/release-notes-v0.17.1.tagmsg`）。

`seek acp` 在一个长工具回合中途越过 `auto_compact` 阈值时就地压缩，并在同一回合里自动续跑，不用再发「继续」：完整历史先归档，续跑带上本回合的请求原文与附件、已批准 plan 的状态和最近一个工具轮；阈值在已知窗口上封顶，窗口拒绝（400 超长 / 413）时压缩后重发一次，二线 provider 同样生效。回合尾压缩的两条提示改口为「答案已完整、不会自动续跑」。摘要 prompt 新增「正在做的事与下一步」。Web 控制台：侧栏收成图标轨后，底部五个导航按钮补上可访问名称，面板开着时跟着按钮文字变（c_n6zir2）。

更早的版本见 [GitHub Releases](https://github.com/whyiyhw/seek/releases)——每个 release body 与其 annotated tag 同文。本文件只保留当前版本，历史版本查 git 历史（`git show vX.Y.Z:CHANGELOG.md`）。
