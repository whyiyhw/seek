### `cache.Tracker.AdoptChild` had no resume-double-count guard — informal contract was load-bearing
- **Saw**: v5 柱 G audit: `AdoptChild` documented "never adopt a child already folded into `baseUsage`", enforced nothing — resume re-adopting restored Trackers post-`SetBase` silently double-counts `Cumulative()`/`CumulativeCost()`.
- **Why**: `SetBase` seeds `baseUsage` with last-session cumulative INCLUDING children, so `children` re-adds a re-adopted child; dormant today (children die with their session).
- **Fix**: `hasBase bool` (set by `SetBase`); `AdoptChild` reads `childHasUsage` under `child.mu`, pointer-dedups first (spawn-retry), then panics on `t.hasBase && childHasUsage`; tests pin panic + both pass-throughs.
- **Lesson**: doc-only contract = deferred regression; silent mis-pricing earns a runtime guard (precedent: nested-children panic).
- **Refs**: `internal/cache/cache.go:AdoptChild`; `docs/prd/archive/feature-subagent.md §8 risk "resume cost 双重计数"`; `TestTracker_AdoptChild_DoubleCountAfterResumePanics`, `TestTracker_AdoptChild_DoubleCountGuardCoversChildBase`, `TestTracker_AdoptChild_FreshChildAfterResumeOK`, `TestTracker_AdoptChild_NonFreshChildWithoutResumeOK`
