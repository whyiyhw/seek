### Cumulative cost re-priced retroactively when model or tier changed mid-session
- **Saw**: mid-session `deepseek-v4-flash` → `deepseek-v4-pro` jumped `cost $X` ~3.1× though prior turns billed at Flash; the 00:30/08:30 Beijing off-peak flip halved/doubled it.
- **Why**: statusbar rendered `pricing.Cost(s.Model, s.Tier, s.Usage)` — cumulative tokens × CURRENT (model, tier); `cache.Tracker` kept only `[]deepseek.Usage`.
- **Fix**: `cache.Tracker` stores `[]turnRecord{Usage, Model, Tier, Cost}`, `Cost = pricing.Cost(model, tier, usage)` fixed at `Record`; `CumulativeCost()`/`LastCost()` sum; renders `StatusSnapshot.CumulativeCost float64`; all 7 `Tracker.Record` sites pass `(model, tier)`; `TestTracker_TierTransitionDoesNotRePrice`.
- **Lesson**: re-deriving aggregates at current dimensions mutates the past; store at write time.
- **Refs**: `internal/cache/cache.go:Tracker`, `internal/tui/statusbar.go:rightSegments`, `internal/cache/cache_test.go:TestTracker_CumulativeCostLockedInAtRecord`
