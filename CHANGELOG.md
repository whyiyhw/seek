# 更新日志（CHANGELOG）

## 已进 main、未部署

- `seek -p`（含 `--json`）被 Ctrl-C 或停止信号打断时退出码改为 130，`agent_end` 带 `finish_reason: "canceled"`；此前退出 0，脚本会把半截答案当成功。
- 安全：web 控制台的 cookie 不再装访问 token，而且光有 cookie 打不开控制台；控制台页面也不能再被别的页面嵌进框架。此前本机其它端口上的服务能从浏览器收到这个 token。升级后用 `seek serve` 启动时打印的链接重新打开一次；想让可能已经外泄的旧 token 作废，删掉 `~/.seek/serve/web.token` 再重启 `seek serve`。
- 编辑器（ACP，如 Paseo、Zed）：
  - 支持 `session/close`：关掉的会话先存盘再从内存里释放，历史仍可重新载入；此前长时间运行的 `seek acp` 会一直涨内存。
  - 输入 `/compact` 会当场压缩当前会话，只多一次摘要请求，不占一个对话回合；回答被截断时的提示不再叫人用编辑器里没有的命令。
  - 思考过程按 160 字节或换行合并后再发，不再一个字一帧。
  - 工具卡片上的图片每帧不超过 256 KB，放不下就缩小或改成一行说明；模型看到的原图不变。
  - 改文件的审批带上改前、改后两段内容，客户端可以显示红绿对照，不再只有一段纯文本。
- web 控制台统计页：趋势图可以用键盘逐点查看，读屏软件能读到摘要和数值；桌面宽度下三张指标卡底边对齐。

## v0.18.2（2026-12-27）

发布说明见 [GitHub Release v0.18.2](https://github.com/whyiyhw/seek/releases/tag/v0.18.2)（与 annotated tag `v0.18.2` 同文：`git tag -n99 v0.18.2`；源文件 `docs/release-notes-v0.18.2.tagmsg`）。

安全补丁版，v0.18.1 及更早版本受影响，用 `seek --upgrade` 升级。① `skill_fetch` 的 `subpath`、技能仓库里的链接、技能名和装机记录都不能再指到技能目录之外（此前可能不经询问就移走、删掉或覆盖用户自己的文件）；② 项目自己的文件夹在 PATH 里时，免询问的 `go` 命令和 seek 自己调用的 git 不再启动里面的程序（`git` 本身就在项目里时拒绝运行，`go` 本身在项目里时先询问），macOS 沙箱启动器、编辑器终端里的 `env`、Windows 的 `cmd.exe` 改用固定路径；③ 升到 Go 1.27.5 与 `golang.org/x/net` v0.65.0，修掉 seek 用得到的 5 个已公开漏洞。其它：删掉不起作用的测试和重复代码的注释，CI 从五个 job 并成两个、macOS 没分到机器时自动重跑。补丁版不出减法卡，v0.18.0 欠的那一刀留给下个次版本。

更早的版本见 [GitHub Releases](https://github.com/whyiyhw/seek/releases)——每个 release body 与其 annotated tag 同文。本文件只保留当前版本，历史版本查 git 历史（`git show vX.Y.Z:CHANGELOG.md`）。
