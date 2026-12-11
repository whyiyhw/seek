### The plan tool is process-level — a multi-session ACP switch must reseed it from the switched-in transcript
- **Saw**: with two ACP sessions (or after `session/load`), `plan(start|complete)` in one session mutated the plan approved in another, and a reloaded session's plan answered "no active plan".
- **Why**: `plantool.Tool` (and the planBridge batch flag) is one per process; `activate` / `LoadSession` swapped history, lane and policy axes but never the plan tool, which only the TUI startup resume reseeded.
- **Fix**: c_zbxkgu — `acpBackend.restorePlan` runs the TUI resume fold (`ReconstructFromTranscript` → `RestoreApprovalMode` + `Restore`) on load and on every session switch; load also replays the folded plan as one ACP `plan` update.
- **Lesson**: when time-multiplexing a shared machine across sessions, list every piece of per-conversation state a tool holds — the four named axes were not the whole set.
- **Refs**: `cmd/seek/main.go` activate / LoadSession, `cmd/seek/acp_plan.go`, `TestACPBackend_SwitchRestoresPlanPerSession`.
