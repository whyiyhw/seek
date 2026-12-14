# 更新日志（CHANGELOG）

## 已进 main、未部署
- c_n4p44k：ACP plan-execute Zed/Paseo 真机手测（c_ai7m6p 遗留）
- c_2s6plb：台账字节口径：book↔pitfall 重叠与 Refs 是否计入称重

## v0.15.2（2026-12-13）

发布说明见 [GitHub Release v0.15.2](https://github.com/whyiyhw/seek/releases/tag/v0.15.2)（与 annotated tag `v0.15.2` 同文：`git tag -n99 v0.15.2`；源文件 `docs/release-notes-v0.15.2.tagmsg`）。

二进制瘦身 30%：TUI 换成去掉代码高亮的 glamour 精简分支，本地 release 构建 23.75MB → 16.58MB。TUI、网页、ACP 和 stdin 审批都新增「本会话总是拒绝」。ACP 的 plan 模式：批准 propose 后真正进入执行态，session/load 不再继承别的会话的模式和授权。另有若干修复：会话读取方不再把 seek 自动写入的消息当作用户输入，子代理继承 safety_check，routines 不再丢失 stdout，以及网页的一批修正。减法卡：c_izrhl3（glamour 精简）。

更早的版本见 [GitHub Releases](https://github.com/whyiyhw/seek/releases)——每个 release body 与其 annotated tag 同文。本文件只保留当前版本，历史版本查 git 历史（`git show vX.Y.Z:CHANGELOG.md`）。
