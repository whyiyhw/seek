### ACP 的 cancels 表按 sessionId 建键——同一会话连发两条 prompt 会互相删掉对方的取消注册
- **Saw**: 同会话第二条消息在 turn 门后排队零回执；首轮结束后 `session/cancel` 打不到第二轮。
- **Why**: `Server.cancels` 为 `map[sessionID]CancelFunc`，`session/prompt` 不判 in-flight 即覆写；`handlePrompt` defer 无条件 `delete(cancels, sid)`。「一会话一 prompt」仅是注释；另四个跨会话方法都回 `-32000`。
- **Fix** (c_n3hdal / c_c26s26): 注册带指针身份 `*turnReg`，只删自己；二次 prompt 问可选接口 `TurnInjector`——拒则 `-32000`（不静默排队），受则 `cmd/seek/main.go:PromptDuringTurn` 注入当前轮，回 `end_turn` + `_seek_turn_stop{stopReason:"injected"}`。测 `internal/acp/duplicate_prompt_test.go`、`cmd/seek/acp_inject_test.go`、smoke mid-turn。
- **Lesson**: 无代码与测试强制的「只有一个」是一厢情愿；共享注册表靠值里的身份认领，不靠 key。
- **Refs**: `internal/acp/server.go`、`pkg/agent/inject.go`、`docs/guide-zed.md` §5.8
