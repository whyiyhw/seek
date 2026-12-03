### Custom sessionUpdate variants need the underscore tag — and the tag must ride the wire, not the type
- **Saw**: `_seek_turn_stop` 到客户端变成 `{"stopReason":…,"detail":…}`——没有 `sessionUpdate` 判别位，客户端按该 tag 路由，冒烟 grep 超时。
- **Why**: ACP update 是 tagged union（`{"sessionUpdate":"agent_message_chunk","content":…}`）；`acpUpdate` 用 `map[string]any` 内联 tag，只带字段的 typed struct 会丢掉它。v2 保留 `_` 前缀给实现私有 update；v1-schema 客户端（当前 Zed）对未知 tag 只记日志后丢弃。
- **Fix**: `TurnStopUpdate` 带 `SessionUpdate string \`json:"sessionUpdate"\``，只能经 `NewTurnStop` 构造；wire-shape 测试断言完整 JSON 与 tag 在前（c_vfgeam）。
- **Lesson**: 自定义变体要 `_` 前缀、构造器钉 tag、先断言精确 wire 字节再接消费者，并假设 v1 客户端会丢帧——客户端关键信息也放到 spec 侧（response 的 `stopReason`）。
- **Refs**: `internal/acp/stopreason.go`, `internal/acp/stopreason_test.go` (`TestTurnStopUpdateWireShape`), `docs/guide-zed.md` §4.1, agentclientprotocol.com v2 extensibility docs (`SessionUpdate::Other`)
