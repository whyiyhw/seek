### ACP 的 cancels 表按 sessionId 建键——同一会话连发两条 prompt 会互相删掉对方的取消注册
- **Saw**: 同一会话发第二条消息像被吞：在 turn 门后排队零回执；第一轮跑完后 `session/cancel` 再也打不到第二轮。
- **Why**: `Server.cancels` 是 `map[sessionID]CancelFunc`，`session/prompt` 无 in-flight 判定就覆写；`handlePrompt` 的 defer 无条件 `delete(cancels, sid)`——删的可能是别人那条。「一个 session 同时最多一个 prompt」只是注释里的前提，没有代码或测试保证（`server_test.go` 无一处发两次 prompt）；其余四个跨会话方法都老实回 `-32000`。
- **Fix** (c_n3hdal / c_c26s26): 注册改指针身份 `*turnReg`，defer 只删自己那条；同会话第二次 prompt 先问可选兄弟接口 `TurnInjector`——拒绝回 `-32000`（绝不静默排队），接受则 `PromptDuringTurn` 把文本注入进行中的一轮并回 `end_turn` + `_seek_turn_stop{stopReason:"injected"}`。测试：`internal/acp/duplicate_prompt_test.go`、`cmd/seek/acp_inject_test.go`、smoke mid-turn 探针。
- **Lesson**: 没被代码强制、没被测试覆盖的「同时只有一个」不变量只是一厢情愿；「注册→用完→注销」的共享表要能回答「我怎么知道这条是我的」——值里带身份，不靠 key。
- **Refs**: `internal/acp/server.go`（`cancels`/`turnReg`）、`cmd/seek/main.go:PromptDuringTurn`、`pkg/agent/inject.go`、`docs/guide-zed.md` §5.8、`scripts/acp-smoke-test.sh`
