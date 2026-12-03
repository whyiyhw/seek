### ACP session/load is an ORDER contract, and the id it loads must outlive the process
- **Saw**: `loadSession` 自柱 P 一直 `false`（paseo/Zed 从不提供 resume）；暴露三个契约。
- **Why**: (1) 历史靠 notifications 流式下发，paseo 在 await load 前已注册原生 id——先发 result 会丢；(2) `session/new` 拿 `filepath.Base(cwd)` 当 sessionId——背后没有文件；(3) ACP 车道从不持久化（TUI/print/rpc 都调 `store.Save`）。
- **Fix**: `session/load` 内联进 dispatch；`cmd/seek/acp_replay.go` 把 transcript 映射成 updates（跳 system；user/assistant → `*_message_chunk`；tool_calls/results → `tool_call(_update)`）；`LoadSession`: load → `Repair()` → `AnchorSession(cwd)` → `subagent.ResolveRoute` → `*b.sess = *loaded` → `ag.Reset`；`NewSession` 返 `session.ID`；`Initialize` 有 store 才宣告 `LoadSession`；`Prompt` 按 `agent.TurnEnd` 存。
- **Lesson**: `loadSession:true` 是双向承诺——持久 id 加 replay；先读懂它的义务与身份契约。
- **Refs**: `internal/acp/server.go`, `cmd/seek/acp_replay.go`, `cmd/seek/main.go` (`acpBackend.LoadSession`/`NewSession`/`saveTurn`/`Initialize`), `docs/prd/archive/feature-paseo-provider.md` §2.4
