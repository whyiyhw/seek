# 更新日志（CHANGELOG）

## 已进 main、未部署
- c_n6zir2：seek·无障碍：侧栏收成图标轨后，底部五个导航按钮没有可访问名称（全部手机镜头 + 桌面收起态）

## v0.17.0（2026-12-17）

发布说明见 [GitHub Release v0.17.0](https://github.com/whyiyhw/seek/releases/tag/v0.17.0)（与 annotated tag `v0.17.0` 同文：`git tag -n99 v0.17.0`；源文件 `docs/release-notes-v0.17.0.tagmsg`）。

`seek acp` 开始按 `auto_compact` 自动压缩：原地压缩（客户端持有的 sessionId 不变，完整历史归档到新 id），在回合内同步完成，取消即中止、历史不动。三条车道都拒绝摘要模型返回的空白摘要（以前会把对话换成一段空摘要）。ACP 上被取消的工具调用如实报 failed 并注明 CANCELLED，所在的 plan 步回到 pending。judge 车道收口：`--isolated`，取消、零状态、行序三项测试钉死，二线车道真正发出 temperature=0。Web 控制台：原生按钮、手机宽表格右缘渐隐、开关圆角、趋势图配色。减法：glamour fork 再瘦一圈（两套没人能选到的主题、13 个死 API、三个从没写入过的 Options 字段）。

更早的版本见 [GitHub Releases](https://github.com/whyiyhw/seek/releases)——每个 release body 与其 annotated tag 同文。本文件只保留当前版本，历史版本查 git 历史（`git show vX.Y.Z:CHANGELOG.md`）。
