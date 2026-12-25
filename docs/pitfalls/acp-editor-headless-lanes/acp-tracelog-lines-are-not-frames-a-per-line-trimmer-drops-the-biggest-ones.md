### SEEK_ACP_LOG lines are not frames — a per-line trimmer drops the biggest frames
- **Saw**: c_n4p44k's "session/load starts from zero" evidence had no `session/load` frame, only a stray `current_mode_update(plan)`
- **Why**: `TraceLog.write` (internal/acp/tracelog.go) prefixes every **write(2) chunk**, not every JSON frame; batched writes split one frame across several `<ts> pid=<pid> <<|>> ` lines, so a per-line `json.loads` drops every frame bigger than one read — the judge-worthy ones (`session/load` + its `modes` result)
- **Fix**: `docs/evidence/c_n4p44k/scripts/extract-frames.py` accumulates per `(pid, dir)`, emits on a successful parse (stuck buffer dropped past 256 KiB); regenerating restored the load request + `RESULT-modes` (c_n4p44k)
- **Lesson**: reassemble, never line-parse. Count the two tags separately — `<<` inbound (client→seek), `>>` outbound (seek→client) — or a lane's own `terminal/create` / `session/update` read 0 even on a fixed client (c_zo7iao)
- **Refs**: `docs/evidence/c_zo7iao/evidence.md`, `docs/guide-zed.md` §6
