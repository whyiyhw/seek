### `deepseek-reasoner` without `Thinking` parameter silently behaves like fast-chat
- **Saw**: `deepseek-reasoner` gave fast-chat output — no CoT, no `reasoning_content`.
- **Why**: V4 made thinking a request parameter (`Thinking.Type="enabled"`), not a model id; the legacy alias maps to "V4-Flash + thinking mode", so without `Thinking` it falls back to plain V4-Flash (`deepseek-v4-pro` likewise; alias removal 2026-07-24).
- **Fix**: `pkg/deepseek.ShouldEnableThinking(model)` is the predicate (`ModelV4Pro` + `ModelReasoner`); `pkg/agent.runTurnDeepSeek` sets `req.Thinking = &ThinkingMode{Type: "enabled"}` for those; `internal/memory/distill.go` / `dream.go` reuse it so /distill and -dream survive `ModelV4Flash` or the alias retiring.
- **Lesson**: aliases over a parameterised backend change semantics silently — when a feature is both model id and request parameter, normalise at the boundary.
- **Refs**: `pkg/deepseek/types.go:ShouldEnableThinking`, `pkg/agent/agent.go:runTurnDeepSeek`, `internal/memory/distill.go`, `internal/memory/dream.go`
