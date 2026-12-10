# c_agq2v4 抓包：headless 车道（-p）请求体的挂载面与指令面

`capture.py`（本地假 OpenAI 兼容端点，零 API 花费、无真实 key）跑两个二进制
各一次 `-p hi --json`，记录首次请求：

| 量 | before（main `0b78ef06`） | after（本分支 `b3c5a1e4`） | 差 |
|---|---|---|---|
| 工具数 | 20 | 18 | −2（`ask_user`、`propose`） |
| 工具数组 JSON 字节 | 28,587 | 21,525 | **−7,062** |
| 请求体字节 | 39,851 | 31,039 | **−8,812** |
| 系统提示字节 | 10,796 | 9,050 | −1,746 |
| 其中「Available tools」块 | 6,445 | 4,700 | −1,745 |
| 工具块点名 `ask_user` | 是 | **否** | — |
| 工具块点名 `propose(` | 否 | 否 | — |

原始读数：`capture.json`。after 的工具数组只剩 18 个（`Skill, bash, edit,
enter_worktree, exit_worktree, git, grep, list_dir, memory_amend, memory_archive,
memory_recall, memory_remember, monitor, plan, read, skill_commit, skill_fetch,
write`）——即「减两个、其余全在」，不是别的工具替换了它们。

**注**：这 31 个 `-p` 请求字节里还带着**技能清单**（skills manifest）——
`plan-mode` 技能的 description 里有一句提到 `ask_user`（技能文案是用户内容，
本卡不改）。所以「消息里出现 `ask_user`」在 after 仍会有 1 处；本卡的断言面是
**工具块**（`Available tools:` 那一段），那一块 after 里已经清零（
`tools_block_mentions`）。
