# 更新日志（CHANGELOG）

## 已进 main、未部署

## v0.18.3（2026-12-27）

发布说明见 [GitHub Release v0.18.3](https://github.com/whyiyhw/seek/releases/tag/v0.18.3)（与 annotated tag `v0.18.3` 同文：`git tag -n99 v0.18.3`；源文件 `docs/release-notes-v0.18.3.tagmsg`）。

安全与修复补丁版，在浏览器里用过 web 控制台的 v0.12.0–v0.18.2 受影响，用 `seek --upgrade` 升级。① web 控制台的 cookie 不再装访问 token，而且光有 cookie 打不开控制台，控制台页面也不能再被别的页面嵌进框架（此前同机其它端口上的服务能从浏览器收到这个 token）；升级后每个浏览器都要用 `seek serve` 启动时打印的链接重新打开一次，想让可能已经外泄的旧 token 作废，删掉 `~/.seek/serve/web.token` 再重启；② `seek -p`（含 `--json`）被 Ctrl-C 或停止信号打断时退出码改为 130，`agent_end` 带 `finish_reason: "canceled"`（此前退出 0，脚本会把半截答案当成功）；③ 编辑器（ACP，如 Paseo、Zed）：支持 `session/close`，关掉的会话从内存里释放、历史仍可重新载入；输入 `/compact` 当场压缩当前会话，回答被截断时的提示（各界面共用）不再叫人用 `/compact`；思考过程按 160 字节或换行合并后再发；工具卡片上的图片每帧不超过 256 KB，模型看到的原图不变；改文件的审批带上改前、改后的预览，客户端可以显示红绿对照；④ web 控制台统计页：趋势图可以用键盘逐点查看，读屏软件能读到摘要和数值，桌面宽度下三张指标卡底边对齐。补丁版不出减法卡，v0.18.0 欠的那一刀留给下个次版本。

更早的版本见 [GitHub Releases](https://github.com/whyiyhw/seek/releases)——每个 release body 与其 annotated tag 同文。本文件只保留当前版本，历史版本查 git 历史（`git show vX.Y.Z:CHANGELOG.md`）。
