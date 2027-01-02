### After /compact the status bar kept showing the summariser's full-history ctx% until the next turn
- **Saw**: after compacting a ~510K-token session (1M window), the status bar still read `ctx 51%` — the summariser re-read the entire old history and stuck as "the most recent turn".
- **Why**: `Tracker.Record` logs the summariser's usage and the bar's ctx% reads `Last()`, so ctx% kept the pre-compact value after history became the summary pair.
- **Fix**: `Tracker.Seal()` folds turns into the cumulative base and empties `Last()`/`LastCost()`; `handleCompactDone` calls it after Record (ctx% → 0%); pinned by `TestTracker_Seal_*`.
- **Lesson**: after replacing the live window, "most recent turn" is stale — rebasing needs a Seal primitive, not a plain Record.
- **Refs**: `internal/cache/cache.go:Seal`, `internal/tui/update_agent.go:handleCompactDone`, `internal/cache/cache_test.go`
