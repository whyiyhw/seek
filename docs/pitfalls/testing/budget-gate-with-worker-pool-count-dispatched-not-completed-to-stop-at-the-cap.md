### Budget gate over a worker pool: flip the flag from the emitter (completion), but stop the feeder on DISPATCH — select on a done channel, not just an atomic Load
- **Saw**: `seek judge --max-cost --parallel 4` ran past the cap (a test asserting "exactly 4 in flight" saw 7–8).
- **Why**: the emitter folds outcomes while the feeder may be parked on a send; a bare `atomic.Bool` check can't unblock it (the gate may close between `Load()` and `jobs <- …`); `select` with two ready cases picks randomly.
- **Fix**: emitter closes `budgetDone` once (`atomic.Bool.Swap`-guarded) when folded cost crosses the cap; feeder non-blocking-checks `<-budgetDone`, then `select { case jobs <- job; case <-budgetDone }`; in-flight drains, only NEW dispatches stop.
- **Lesson**: the stop is producer-side but driven by consumer accounting, an edge-triggered close checked on both sides of the send; test the CONTRACT, not an exact count.
- **Refs**: `cmd/seek/judge.go:judgeStream`,`cmd/seek/judge_test.go` (`TestJudgeE2E_MaxCostStopsEarlyExitsThree`/`_MaxCostDrainsInFlight`),`internal/judge/parallel.go`,`docs/prd/feature-judge-engine.md` §3.4/§6 item 7 (c_qjuags)
