### /compact's own rescue call cannot fit an overflowed context — the recovery path was the deadlock
- **Saw**: history 溢出后 `/compact` 把 FULL history 发给摘要模型，拿回同样的 `maximum context length` 400；`TestSummarise_OverflowRescue_Completes` 复现（≈159K vs 128K）——app 内无法自愈。
- **Why**: `Summarise` 按设计吃未裁剪的 history——自救要用的资源正是它要恢复的资源。
- **Fix** (c_idisqf): `pkg/agent/compact_rescue.go` 两条车道——`estimateTokens`（ASCII ≈4 B/token，CJK ≈1 token/rune）对 `budget.Limit(model)`；stage 1 截超大 body（留头+标记，不动配对），stage 2 丢最老消息（不丢 system / 摘要轮），会孤立 tool result 的裁剪跳过；`isContextOverflowError` 时半预算重试一次；装得下的 history 逐字节不变（`TestSummarise_NormalPath_BytesUnchanged`）。
- **Lesson**: 恢复路径要按它要恢复的状态设计；裁剪必须守 wire 不变式（tool_call/tool_result 配对）——截内容，留结构。
- **Refs**: `pkg/agent/compact_rescue.go`, `pkg/agent/agent.go:Summarise`/`summariseLLM`, `pkg/agent/compact_rescue_test.go`; sibling §Tooling "Grep tool with broad pattern can deadlock"
