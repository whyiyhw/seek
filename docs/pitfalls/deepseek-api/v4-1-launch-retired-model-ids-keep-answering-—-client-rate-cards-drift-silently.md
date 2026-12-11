### V4.1 launch: retired model ids keep ANSWERING — client rate cards drift silently
- **Saw**: V4.1 Flash (`deepseek-flash`) shipped 2026-09-10; retired V4 ids answer at Flash prices (`deepseek-v4-pro` after 2026-09-14 12:00 CST); seek billed v4-pro's $3.96/M output → ~4.4× over, no error.
- **Why**: retirement ≠ 400 — compat routing keeps dead ids live; only the pricing page shows drift (also peak Mon–Fri; thinking default on both tiers per docs).
- **Fix**: `deepseek-flash` = sole constant/default/`IsVisionModel`; retired ids/old-id sessions → unknown-model handling (no Thinking, 128K budget, Flash card); picker one live id; `CurrentTier`/`NextTransition` weekend-aware (next = Monday 09:00).
- **Lesson**: routing notice → fix cost/context tables same day; drop retired ids; re-read window qualifiers.
- **Refs**: `pkg/deepseek/types.go`, `internal/pricing/pricing.go`, `internal/tui/commands.go:knownModelsForProvider`, `internal/budget/budget.go`, api-docs.deepseek.com/quick_start/pricing
