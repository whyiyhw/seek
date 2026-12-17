# 更新日志（CHANGELOG）

## 已进 main、未部署
- c_4e6y7k：seek·统计·改进：趋势图「缓存」折线拿 warn 琥珀当系列色，同屏命中率条却是 ok 绿（08/15/22/29）
- c_3tlzt6：叙事稿提炼：seek
- c_l3xhi3：v0.16.0 减法卡（第 7 刀）：glamour fork 收缩 + 2026-12 死码裁决
- c_zjvbvt：v0.16.0 功能卡：judge-engine 剩余工作项 2/3/4/5后半/6（winnow 前置）
- c_ahdsc6：glamour ansi.Options 半截清理：BaseURL/TableWrap/PreserveNewLines 三字段已无写入方，读分支仍在
- c_ypfwjz：ACP：被 session/cancel 打断的工具调用在线上报 completed，且 plan 步停在 in_progress
- c_3ygovq：seek·改进：会话行与工作区头是 div[role=button]，里面还嵌着真按钮（嵌套交互控件）
- c_tpeyqk：seek·手机宽：Markdown 表格收尾 hash 列横滚硬切、无任何滚动提示（13/27）
- c_npkfa5：seek·设置·改进：yolo / 自动压缩两个开关自绘成圆形，读起来是单选钮（10/17/24/31）
- （无卡）ACP 车道支持 auto_compact：原地压缩、回合内同步；三条车道都拒绝空白摘要

## v0.16.0（2026-12-14）

发布说明见 [GitHub Release v0.16.0](https://github.com/whyiyhw/seek/releases/tag/v0.16.0)（与 annotated tag `v0.16.0` 同文：`git tag -n99 v0.16.0`；源文件 `docs/release-notes-v0.16.0.tagmsg`）。

Computer Use 作为可选 MCP 插件接入：`dsh --profile cua-mcp` 的截图走 read-vision 管线进模型，`seek cua status|setup|remove` 一条命令写配置并自检权限/锁屏。MCP 工具可按 server 开启权限门（`"guard": true`，`readOnlyHint` 的工具免问）。修掉全新机器上的首启崩溃与指错方向的缺 key 提示。减法：pitfalls 台账的 Refs 行移出称重、同根合并 11→3（净减 60KB，预算随之下调）。另：anchor 车道接 nightly 观测。

更早的版本见 [GitHub Releases](https://github.com/whyiyhw/seek/releases)——每个 release body 与其 annotated tag 同文。本文件只保留当前版本，历史版本查 git 历史（`git show vX.Y.Z:CHANGELOG.md`）。
