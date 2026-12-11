### Injection-freshness is only self-limiting while injections can stop
- **Saw**: fast path injects EVERY non-stale M-index entry, refreshing `last_injected_at` per session → within the 1500-token budget nothing goes stale.
- **Why**: "injection is effective use" (c_ff4pcp) refreshes what `buildMIndex` injected; only born-stale exclusion (`Index()` skips stale), budget squeeze, project abandonment bound it.
- **Fix**: touched = injected (`injectSnapshot` touches exactly `buildMIndex`'s returned names); `TestLifecycle_InjectedEntrySurvivesDay21`, `TestHook_OnPrePrompt_TruncatedEntriesNotTouched`, `TestLifecycle_FreshnessExpiresWhenInjectionStops`.
- **Lesson**: freshness follows injected bytes, not the entry table: raising `maxMIndexTokens`, injecting outside `buildMIndex`, or delta-path touching all entries makes it permanent.
- **Refs**: `internal/memory/hook.go`, `internal/memory/score.go` `Score`, `internal/memory/active_memory_test.go`, `docs/prd/archive/feature-active-memory.md` §1.1–1.2
