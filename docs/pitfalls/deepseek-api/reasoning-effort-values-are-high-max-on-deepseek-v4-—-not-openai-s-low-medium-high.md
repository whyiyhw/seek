### `reasoning_effort` values are `high|max` on DeepSeek V4 — not OpenAI's `low|medium|high`
- **Saw**: the `ChatRequest.ReasoningEffort` comment claimed `"low"|"medium"|"high"` — a 3-rung picker would expose values DeepSeek may silently ignore or reject.
- **Why**: DeepSeek V4 documents only `high` and `max` alongside `thinking.type`.
- **Fix**: corrected `pkg/deepseek/types.go:103` to `high|max`; `/effort` exposes `off|high|max`; pins: `TestAgent_EffortOverridesThinking`, `TestThink_BumpEffort` (the latter deleted with the retired `think` tool).
- **Correction (2026-11-24, c_trrsn7)**: the reference also documents `none | low | high | max`; `low` is what a one-shot judge batch wants, so it went to the CLI's `--effort`; the TUI `/effort` picker stays `off|high|max`.
- **Lesson**: a Go field name matching a sibling provider's parameter does not make the enum match — re-read the vendor's doc for the value set.
- **Refs**: `pkg/deepseek/types.go` (`ReasoningEffort` comment), `internal/tui/commands.go:effortChoices`, `cmd/seek/main.go:effortLevels`, `pkg/agent/agent_test.go:TestAgent_EffortOverridesThinking`; the old `think` tool (`internal/tools/think`) retired in `3f8c6ba3` — its `bumpEffort` symbol is gone for good.
