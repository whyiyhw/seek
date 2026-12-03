### V4.1 launch: retired model ids keep ANSWERING — client rate cards drift silently
- **Saw**: V4.1 Flash shipped 2026-09-10 (`deepseek-flash`); the V4 lineup retired, yet dead ids still answer, routed to V4.1 Flash at Flash prices (`deepseek-v4-pro` after 2026-09-14 12:00 CST). seek still carried v4-pro's $3.96/M output card → over-reports ~4.4×, no request fails.
- **Why**: retirement ≠ 400 — compat routing keeps dead ids live, so the pricing page is the only drift signal.
- **Fix**: registry swept — `deepseek-flash` the only constant, default and `IsVisionModel`; retired ids bill via the unknown-model fallback; `CurrentTier`/`NextTransition` weekend-aware.
- **Lesson**: on an id-routing notice, update cost/context tables the same day — routed ids never error. Delete retired ids; re-read window qualifiers.
- **Refs**: `pkg/deepseek/types.go`、`internal/pricing/pricing.go`、`internal/tui/commands.go:knownModelsForProvider`、`internal/budget/budget.go`、api-docs.deepseek.com/quick_start/pricing
