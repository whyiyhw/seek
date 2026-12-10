### A hand-built empty error carries the sentinel's TEXT but not its identity — the self-heal gate can never match it
- **Saw**: `opencode:deepseek-v4.1-flash` repeatedly died with `agent: model returned an empty response (no content and no tool calls)` (11-20 → 11-25, c_trrsn7).
- **Why**: `streamDelta` lacks `reasoning_content`; the 2nd-tier budget used `a.cfg.MaxTokens` not `a.turnMaxTokens()`, so thinking burned all 16384 (`finish_reason="length"`); then an inline `errors.New` copied the sentinel's text, not its identity — `errors.Is(err, errEmptyResponse)` missed and `ErrorEvent` killed the session.
- **Fix**: `errBudgetExhaustedEmpty` sentinel + `budgetExhaustedMarker` wired into `Prompt`'s gate; `runTurnLLM` calls `isSafetyRefusal` (`refusal` had been booked as empty); the openai assembler keeps tool calls past index holes.
- **Lesson**: a value recovered via `errors.Is` must be built in one place — never inline `errors.New` under a sentinel.
- **Refs**: `pkg/agent/agent.go`, `pkg/agent/agent_test.go` (`TestRunTurnLLM_BudgetExhaustedEmpty_SelfHeals`), `pkg/llm/provider/openai/client_test.go` (`TestChatStream_SparseToolCallIndices`); c_lh6tlq
