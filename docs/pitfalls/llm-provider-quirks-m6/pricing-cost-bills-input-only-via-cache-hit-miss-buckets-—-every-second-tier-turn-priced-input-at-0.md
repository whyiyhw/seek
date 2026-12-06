### pricing.Cost bills input ONLY via cache-hit/miss buckets — every second-tier turn priced input at $0
- **Saw**: GLM money stats only counted output — input $0 every turn, `cache hit 0/0 ratio n/a` — and the earlier "no cache metadata comes back" was unfalsifiable.
- **Why**: `streamUsage` didn't declare `prompt_tokens_details`, `llm.TurnDone` carried no cache field, `runTurnLLM` synthesised `deepseek.Usage` with hit/miss zero — and `pricing.Cost` prices input ONLY through those buckets (`PromptTokens` never read).
- **Fix**: `TurnDone.CachedInputTokens` + `streamUsage.prompt_tokens_details.cached_tokens` + `runTurnLLM` splitting hit/miss, plus `glm-5.3`'s `NoOffPeakDiscount`; fake-wire check (prompt 1000 / cached 600 / completion 12): `est. cost $0.0007`, jsonl `prompt_cache_hit_tokens: 600 / miss: 400`.
- **Lesson**: for "cost shows $0", read what the billing function consumes; an undeclared field makes "server didn't send it" and "client dropped it" identical.
- **Refs**: `internal/pricing/pricing.go:Cost`, `pkg/agent/agent.go:runTurnLLM`, `pkg/llm/provider/openai/client.go:streamUsage`, previous entry "GLM … reasoning_content", `docs/book/chapter-14.md`
