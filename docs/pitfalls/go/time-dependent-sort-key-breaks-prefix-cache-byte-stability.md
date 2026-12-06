### Time-dependent sort key breaks prefix-cache byte-stability
- **Saw**: M-index truncation sorted entries by `Score(e, now, halfLife)` where `now` changed every prompt — two adjacent prompts with identical disk state could produce different byte sequences, causing a full prefix-cache miss.
- **Why**: `Score()` uses `exp(-(now - lastActive) / halfLife)`; with no metadata change, time passing shifts scores enough to push a borderline entry across the top-K budget window, changing bytes.
- **Fix**: replaced the time-dependent sort with a TIME-INDEPENDENT key `pinned desc → recall_count desc → name asc`, changing output only when metadata changes (add/remove/recall/GC); documented the trade in `buildMIndex`'s byte-stability doc.
- **Lesson**: any sort or filter key in a prompt-injection path must be time-independent unless you'll pay the cache-miss cost — at 1500 tokens the cache hit beats the marginal ranking improvement.
- **Refs**: `internal/memory/hook.go:buildMIndex`
