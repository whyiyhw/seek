# 更新日志（CHANGELOG）

## 已进 main、未部署
- c_ybvcj5：CI 偶发：macOS 上 TestAskUserLane_PrintModeSaysRephrase/ask_user 的子进程 0.14s 就关了 stdout

## v0.15.0（2026-12-11）

发布说明见 [GitHub Release v0.15.0](https://github.com/whyiyhw/seek/releases/tag/v0.15.0)（与 annotated tag `v0.15.0` 同文：`git tag -n99 v0.15.0`；源文件 `docs/release-notes-v0.15.0.tagmsg`）。

主线三条：ACP 在 Paseo 里补齐（工具卡输出、思考流、resource_link、http MCP、effort 选择器、plan 面板、斜杠命令、会话标题、轮内输入、客户端终端、工作区被删后只读加载会话）；工具减法四刀（先修测量，再删 references/schedule_wakeup、压描述、web_search 默认关、无 picker 的车道不挂 ask_user/propose）；CI 自 11-26 起首次三系统全绿，顺带修掉 Linux sandbox 拦 `/dev/null`、verifier 在 Windows 上写死 `/bin/sh`、`/events` 订阅竞态、Windows 原子写四个真 bug。

更早的版本见 [GitHub Releases](https://github.com/whyiyhw/seek/releases)——每个 release body 与其 annotated tag 同文。本文件只保留当前版本，历史版本查 git 历史（`git show vX.Y.Z:CHANGELOG.md`）。
