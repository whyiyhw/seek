### DeepSeek's peak/off-peak window semantics flipped on 2026-08-16 — "off-peak is the default" inverts tier logic
- **Saw**: 2026-08-13 check: V4 from 08-16 16:00 UTC is peak 01:00–04:00 & 06:00–10:00 UTC (09:00–12:00 / 14:00–18:00 Beijing), else half price; seek held promo ($0.14/$0.28 flash) and a Beijing [00:30, 08:30) window. Placeholder tests failed silently: `noon()`'s 12:00 "standard" sample sat on the new boundary.
- **Why**: "one off-peak window, standard default" became "two peak windows, off-peak default"; old mid-window samples land on new boundaries, where answers flip.
- **Fix**: `internal/pricing` re-based on the 08-16 card (peak + 0.5 off-peak); `CurrentTier`/`NextTransition` a 4-segment switch; samples mid-peak (10:00), boundaries as own cases.
- **Lesson**: tag rate cards "verified-on" AND "effective-on"; keep sample times off boundaries; when the default flips, recheck every default branch and label.
- **Refs**: api-docs.deepseek.com/quick_start/pricing, `internal/pricing/pricing.go`, `internal/tui/placeholder_test.go:noon`
