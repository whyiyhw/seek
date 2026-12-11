### A literal date in a memory fixture is a time bomb — GC decay turns it stale weeks later
- **Saw**: on 2026-12-10, with no code change, `TestMemoryFlagE2E_DefaultIsByteIdenticalAndRW` and `…ModeTable/rw_is_the_baseline` went red: `memory.index` block missing. The `ro` row of the same table stayed green.
- **Why**: the seeded `memory.jsonl` entry had `created_at`/`last_recalled_at` hard-coded to `2026-11-20`. An rw startup runs `Project.RunGC`; score `(recall_count+1)·exp(−age/30d)` drops under `stalenessThreshold` 0.5 at age ≈ 30·ln2 ≈ 20.8 days, so the entry was marked stale and left out of the index. `ro` skips GC, which is why only rw failed.
- **Fix**: the fixture now stamps `time.Now()−1h`, inside the 7-day `gracePeriod`, so GC skips the entry whatever the date.
- **Lesson**: any fixture fed to age-based logic (decay, grace, TTL, archive) must use time relative to now, or inject a clock. A literal date passes CI on the day it is written and fails on a date nobody chose.
- **Refs**: `cmd/seek/memory_isolated_e2e_test.go` `seedProjectMemory`; `internal/memory/score.go` `Score`/`RunGC`.
