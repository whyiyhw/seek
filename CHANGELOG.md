# 更新日志（CHANGELOG）

## 已进 main、未部署

- 安全：升到 Go 1.27.5 与 `golang.org/x/net` v0.65.0，修掉 seek 用得到的 5 个已公开漏洞（v0.18.1 及更早的二进制受影响）。
- 安全：`skill_fetch` 的 `subpath`、技能仓库里的链接、技能名都不能再指到技能目录之外；此前会移走或删掉用户自己的文件夹，且不询问。
- 安全：项目自己的文件夹在 PATH 里时，免询问的 `go` 命令和 seek 自己调用的 git 不再启动里面的程序；macOS 沙箱启动器、编辑器终端里的 `env`、Windows 的 `cmd.exe` 改用固定路径。

## v0.18.1（2026-12-27）

发布说明见 [GitHub Release v0.18.1](https://github.com/whyiyhw/seek/releases/tag/v0.18.1)（与 annotated tag `v0.18.1` 同文：`git tag -n99 v0.18.1`；源文件 `docs/release-notes-v0.18.1.tagmsg`）。

安全补丁版，v0.18.0 及更早版本受影响。① 免询问的 `git` 工具与 bash 安全命令能借参数或项目文件启动任意程序——安全命令改成参数白名单，`git` 工具对 `branch`/`tag`/`ls-remote` 用白名单、其余子命令拦危险参数（含缩写）；`make -n`/`npm ls`/`pnpm ls`/`yarn list`/`go mod download` 移出清单；② 改 `.git`/`.hg` 目录按项目外处理；③ `grep`/`list_dir` 读项目外与 `read` 同规则；④ `seek goal run` 的子代理也挂上拦 push 的守卫。其它：`AGENTS.md` 作用域收到项目边界，`~/AGENTS.md` 不再冒充全局指令（c_npgp6z）；符号链接装的技能能加载，坏链接有告警（c_conoes）；`SEEK_ACP_LOG` 一帧一行（c_jisow4）；Web 控制台审批卡投影、手机宽 composer 工具条、审计行归位（c_qda7cc、c_rhfhxq、c_6iuinc）；docs 站 12 处死链修复（c_fokbpm）。补丁版不出减法卡，v0.18.0 欠的那一刀留给下个次版本。

更早的版本见 [GitHub Releases](https://github.com/whyiyhw/seek/releases)——每个 release body 与其 annotated tag 同文。本文件只保留当前版本，历史版本查 git 历史（`git show vX.Y.Z:CHANGELOG.md`）。
