### SEEK_ACP_LOG lines are not frames — a per-line trimmer drops the biggest frames
- **Saw**: c_n4p44k's "session/load starts from zero" evidence had no `session/load` frame at all, just a stray `current_mode_update(plan)` — reads as "load never ran"
- **Why**: `TraceLog.write` (internal/acp/tracelog.go) prefixes every **write(2) chunk**, not every JSON frame; client writes can arrive batched, so one frame spans several `<ts> pid=<pid> <<|>> ` lines. A trimmer that `json.loads` each line discards every frame bigger than one read — i.e. the judge-worthy ones (`session/load` + its `modes` result)
- **Fix**: `docs/evidence/c_n4p44k/scripts/extract-frames.py` accumulates per `(pid, dir)` and emits only on a successful parse (stuck buffer dropped past 256 KiB); regenerating restored the load request + `RESULT-modes {currentModeId:default}` (c_n4p44k)
- **Lesson**: consumers of the trace log must reassemble, never line-parse. Before claiming "the client never sent X", grep the **raw** log for the method
- **Refs**: `docs/evidence/c_n4p44k/evidence.md` §F1, `docs/guide-zed.md` §6
