### 「先跑再查会话文件」的结构断言查的是被改写过的那份 —— 跑之前先快照
- **Saw**: compact-ab 断言 arm B 种子是 `/compact` 摘要对，却读 `seek -resume arm-b-summary` 之后的会话文件：期望 2 条、首条 `Here is a summary of our earlier conversation.`；实得 5 条、首条 `Language: Match the user's input language…`——红。
- **Why**: 保存即整份重写：`session.Save` 落 agent 完整历史（system prompt 重新 materialise 为首条）再追加新消息——种子跑一轮即变形；非 bug，会话文件代表「现在的对话」。
- **Fix**: 跑前 `cp` 快照（`arm_b_seeded`），断言读快照；runner 注释写明原因，防人改回直接读 `$arm_b`。
- **Lesson**: 被测程序有写权的文件（会话/日志/缓存/状态）跑完即输出、不再是输入；快照一次 `cp`，误判是整轮红绿反转。
- **Refs**: `eval/cases/compact-ab/runner.sh`,`internal/session/session.go:SaveTo`,`pkg/agent/agent.go:Messages`
