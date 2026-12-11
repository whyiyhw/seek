<!-- pitfalls-absorbed: original-section: deepseek-api -->
### [已吸收] `deepseek-reasoner` without `Thinking` parameter silently behaves like fast-chat
- **Saw**: `deepseek-reasoner` gave fast-chat output — no CoT, no `reasoning_content`.
- **Why**: V4 made thinking a request parameter (`Thinking.Type="enabled"`), not a model id; the legacy alias maps to "V4-Flash + thinking mode", so without `Thinking` it falls back to plain V4-Flash (`deepseek-v4-pro` likewise; alias removal 2026-07-24).
- **Fix**: `pkg/deepseek.ShouldEnableThinking(model)` is the predicate (`ModelV4Pro` + `ModelReasoner`); `pkg/agent.runTurnDeepSeek` sets `req.Thinking = &ThinkingMode{Type: "enabled"}` for those; `internal/memory/distill.go` / `dream.go` reuse it so /distill and -dream survive `ModelV4Flash` or the alias retiring.
- **Lesson**: aliases over a parameterised backend change semantics silently — when a feature is both model id and request parameter, normalise at the boundary.
- **Refs**: `pkg/deepseek/types.go:ShouldEnableThinking`, `pkg/agent/agent.go:runTurnDeepSeek`, `internal/memory/dream.go`
- **已吸收**: 标题主语 `deepseek-reasoner` 这个别名已整链退役（服务端 2026-07-24 下线，客户端常量随 `6e30cd5f` / `a978e918` 清扫），本条 Fix 描述的谓词 `ModelV4Pro` + `ModelReasoner` 也已不成立——现行 `ShouldEnableThinking` 只对 `ModelV41Flash` 为真（`pkg/deepseek/types.go:196`）。活形态是「同一个 backend 有两个配置」这件事本身，见 `deepseek-api/reasoning-effort-values-are-high-max-on-deepseek-v4-…` 与 `deepseek-api/deepseek-reasoner-…` 的继任条目 `reasoning-content-rule-for-v4-thinking-…`；留存只为 Lesson「别名盖在参数化后端上会静默改语义」。
