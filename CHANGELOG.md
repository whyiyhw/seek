# 更新日志（CHANGELOG）

## 已进 main、未部署
- c_d7mcbr：seek·设置·改进：桌面宽下首行输入框占位符被截成「车道名（留空 = 按已配 ke」，自动压缩的开关独占一行、对不上标题（10/24）

## v0.15.1（2026-12-11）

发布说明见 [GitHub Release v0.15.1](https://github.com/whyiyhw/seek/releases/tag/v0.15.1)（与 annotated tag `v0.15.1` 同文：`git tag -n99 v0.15.1`；源文件 `docs/release-notes-v0.15.1.tagmsg`）。

v0.15.0 当天的跟进版：视觉模型能看 `read` 读到的图片（read-vision，默认开，`read.view_images=false` 关）；`read` 遇到二进制文件只回一行说明；修 TUI `/new`、`/reset` 后 hooks 失效、粘贴图片和文档出错；OpenDesign 菜单去掉不可用的 hy4-preview；发版二进制不再带 `+dirty`。减法卡：docs/pitfalls 压缩 24KB。

更早的版本见 [GitHub Releases](https://github.com/whyiyhw/seek/releases)——每个 release body 与其 annotated tag 同文。本文件只保留当前版本，历史版本查 git 历史（`git show vX.Y.Z:CHANGELOG.md`）。
