### DeepSeek pricing pages are single-currency per language — cross-currency diffs flag phantom rate changes
- **Saw**: app-api PRD §0 (2026-11-13) had flash repriced to ¥2/M peak-miss vs pricing.go's $0.30, yet EN still listed $0.30; only deepseek-v4-pro changed.
- **Why**: EN lists USD, ZH CNY only; DeepSeek implies ~6.67 CNY/USD (¥2=$0.30), pricing.go's GLM row assumes 7.0 → a phantom ~5% change.
- **Fix**: checked BOTH pages 2026-11-14: flash unchanged (comment re-dated); deepseek-v4-pro own entry ($1.32/$0.044/$3.96 peak; had silently left the Flash-routing legacy list → undercharged ~4×); searchPerCallUSD → natively-listed $0.75/1K.
- **Lesson**: compare same-currency (or at the page's implied rate); routing drifts too (v4-pro Flash-routed 2026-09-10, reversed two months later) ; re-read the legacy-id note.
- **Refs**: `internal/pricing/pricing.go`, `pkg/deepseek/types.go`, docs/prd/archive/feature-deepseek-app-api.md §0, api-docs.deepseek.com/quick_start/pricing (+ /zh-cn/)
