### `reasoning_effort` values are `high|max` on DeepSeek V4 — not OpenAI's `low|medium|high`
- **Saw**: the `ChatRequest.ReasoningEffort` comment claimed `"low"|"medium"|"high"` — a 3-rung picker would expose values DeepSeek may silently ignore or reject.
- **Why**: DeepSeek V4 documents only `high` and `max` alongside `thinking.type`.
- **Fix**: corrected `pkg/deepseek/types.go:103` to `high|max`; `/effort` exposes `off|high|max`. Pin: `TestAgent_EffortOverridesThinking`（`TestThink_BumpEffort` 已随 think 工具退役删除）。
- **Correction (2026-11-24, c_trrsn7)**: the reference also documents `none | low | high | max`; `low` is what a one-shot judge batch wants, so it went to the CLI's `--effort`; the TUI `/effort` picker stays `off|high|max`.
- **Lesson**: a Go field name matching a sibling provider's parameter does not make the enum match — re-read the vendor's doc for the value set.
- **Refs**: `pkg/deepseek/types.go`（`ReasoningEffort` 注释）、`internal/tui/commands.go:effortChoices`、`cmd/seek/main.go:effortLevels`、`pkg/agent/agent_test.go:TestAgent_EffortOverridesThinking`；旧 `think` 工具（`internal/tools/think`）已随 `3f8c6ba3` 退役，其 `bumpEffort` 符号勿再引用
