### ACP 压缩提示挂在答案下方，被读成「中断了、待续跑」
- **Saw**: Paseo 一轮答完后自动压缩，末尾 Thinking 块写「conversation continues from a summary」；用户以为被打断，40 分钟后手动发「继续」，模型对着摘要犹豫数分钟。
- **Why**: ACP 压缩只在回合答完、终止帧之前跑，客户端把提示渲染在答案**下方**；「continues」没说本轮已结束，读起来像还有活没干完。
- **Fix**: 开始/完成/失败三条提示都写明「答案已完整 / 本轮已结束、不会自动续跑、下条消息接摘要」；`TestACPAutoCompact_InPlaceKeepsSessionID` 断言 `This turn is finished`。
- **Lesson**: 回合结束后发的过程提示，必须自己说清回合状态——帧顺序传达不到用户。
- **Refs**: `cmd/seek/acp_compact.go`（`acpCompactThought`）、`cmd/seek/acp_compact_test.go`
