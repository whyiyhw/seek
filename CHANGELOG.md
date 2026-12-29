# 更新日志（CHANGELOG）

## 已进 main、未部署

## v0.18.4（2026-12-29）

发布说明见 [GitHub Release v0.18.4](https://github.com/whyiyhw/seek/releases/tag/v0.18.4)（与 annotated tag `v0.18.4` 同文：`git tag -n99 v0.18.4`；源文件 `docs/release-notes-v0.18.4.tagmsg`）。

模型目录更新版，用 `seek --upgrade` 升级。① OpenDesign 菜单从 11 个扩到 43 个，新增 `kimi-k3.2-flash` / `k3.2-flash-eco`（1M ctx、支持视觉、牌价 $0.30/$0.006/$1.20）、`kimi-k3` / `k3.1-pro`、Claude Sonnet 5 系与 Opus 4.8/5、GPT-5.6/6/6.1/6.2 各档、Grok 4.5–4.7、Qwen、Hy4、MiniMax M4、Muse、Seed 等——全部用真实 key 逐个发 Chat Completions 验证 200；当前工作区额度不覆盖（回 402）的模型与日期快照别名不占菜单位，充值后仍可用 `/model <id>` 手切；② OpenCode Go 编译期基线同步到 21 个 Chat-Completions 模型（新增 `k3.2-flash` / `glm-5.4` / `minimax-m4` 和 `-fast` 变体，移除已下架的 `hy4-preview` / `hy3`，免费位 `beam-free` 换为 `beam-contributor`）；③ 免费模型判定改为看 $0 价卡而不是只看 `-free` 后缀；④ 价卡、`verifiedOn` 台账、上下文/输出上限、`modelcap.Vision` 与 `guide-config.md` 同步更新。默认模型不变，工具 schema 与 system prompt 字节未动，不影响前缀缓存。

更早的版本见 [GitHub Releases](https://github.com/whyiyhw/seek/releases)——每个 release body 与其 annotated tag 同文。本文件只保留当前版本，历史版本查 git 历史（`git show vX.Y.Z:CHANGELOG.md`）。
