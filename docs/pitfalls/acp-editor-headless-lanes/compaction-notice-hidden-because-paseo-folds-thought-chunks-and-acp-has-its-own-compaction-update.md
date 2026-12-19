### ACP 压缩提示在 Paseo 里看不见：思考区被折叠，协议另有 compaction_update
- **Saw**: 回合中途自动压缩后 Paseo 时间线没有任何提示（Claude 会话有专用「正在压缩…」分隔条），用户以为连接断了。
- **Why**: seek 把提示发成 `agent_thought_chunk`，Paseo 归成 reasoning item 并折叠隐藏（`timeline_rows` 的 `text:""` + `collapsed:["reasoning_merge"]`）；Paseo 的专用标记只认 `compaction_update`（Claude/OMP/Codex 各有原生事件映射），而 0.21.6 的 generic ACP 路径既不声明 `session.compaction` 也不处理该 update。
- **Fix**: `internal/acp/compaction.go` 提供能力门控的 `compaction_update`（`in_progress`→`completed`/`failed`/`cancelled`，同一 id；schema 要求仅在客户端声明 `session.compaction` 时发）；未声明的客户端（当前 Paseo）降级为带独立 `messageId` 的 `agent_message_chunk`，可见且不并入答案正文。
- **Lesson**: ACP 上「过程提示」不要塞进 thought 通道——客户端会折叠它；先查客户端 SDK 有没有专门的 sessionUpdate（`zod.gen.js`），按能力声明选协议帧，再留可见文本兜底。
- **Refs**: `internal/acp/compaction.go`, `cmd/seek/acp_compact.go`, `cmd/seek/acp_compact_test.go`, `internal/acp/compaction_test.go`
