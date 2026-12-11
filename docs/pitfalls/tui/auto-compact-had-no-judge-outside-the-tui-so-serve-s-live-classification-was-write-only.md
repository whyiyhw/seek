### auto_compact was a config key whose only judge was the TUI — serve's child never reached it
- **Saw**: with `auto_compact` set via `settings/set` (classified `live`), a `seek serve` web conversation never compacted — the next message read the key, nothing acted on it.
- **Why**: the trigger was judged at a TURN END at rest (`maybeAutoCompact`, TUI only); serve spawns `seek -p <msg> --json` per message and that lane had no judgement point. `live` was right about the WRITE, wrong about the EFFECT.
- **Fix** (c_to53xf): the print/json lane judges at PROCESS END; fork mechanics moved into `internal/compact` (one implementation for both lanes); it emits an additive `compact` JSONL line and `agent_end.session_id` names the forked child, which the control plane re-binds.
- **Lesson**: "does the write take effect" ≠ "does the feature have a judge on this lane" — a child re-reading the file is no evidence it acts on it.
- **Refs**: `cmd/seek/compact_lane.go`, `internal/compact/compact.go`, `internal/tui/update_agent.go:handleCompactDone`, `docs/guide-budget.md` §2.5
