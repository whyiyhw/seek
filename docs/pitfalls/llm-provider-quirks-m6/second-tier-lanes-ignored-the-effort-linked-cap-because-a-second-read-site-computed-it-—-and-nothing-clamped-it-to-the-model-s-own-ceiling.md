### A second-tier lane silently ignored the effort-linked completion cap — and nobody clamped it to the model either
- **Saw**: `/effort max` was a no-op on `llm.Provider` lanes: wire body kept `max_tokens: 16384`.
- **Why**: `runTurnDeepSeek` read `a.turnMaxTokens()`, `runTurnLLM` `a.cfg.MaxTokens`; budget owned the context window, not the cap; the 64K effort base exceeds gpt-4o's 16K / gemini's 8K, so an unclamped link turns the no-op into a hard 400.
- **Fix**: budget grows `OutputLimit(model) (int, bool)` + `SetOutputLimits`; opencatalog parses per-row `limit.output` (incl. `directLaneIDs`); `Agent.turnMaxTokens` is the sole authority for both lanes, clamping the derived base; explicit `--max-tokens` wins verbatim.
- **Lesson**: one concept on two paths needs one authority — grep for a second read site; ceilings are tri-state (value/absent/unknown), so a bare-`int` lookup clamps to zero.
- **Refs**: `pkg/agent/agent.go`, `internal/budget/budget.go`, `internal/opencatalog/opencatalog.go`, `TestTurnMaxTokens_EffortLinkage_SecondTier`, `TestTurnMaxTokens_UnknownModelNotClamped`, `TestOutputLimit_Table`, `TestOutputLimit_OverrideWins`, `TestInstall_OutputLimits`, c_rnhce7
