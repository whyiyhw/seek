# retry-ladder

**Probes**: the shared transport retry ladder (`pkg/retry`, commit
`7ddf271f`) on the OpenAI-compatible lane: one attempt pool spans the
client's open phase and its stream-read phase, and a single transient
break must not kill the round. Two arms, matching
`cmd/seek/openai_lane_retry_e2e_test.go`:

- **open** — the socket dies before any status line (the open-phase retry
  re-issues);
- **body** — SSE headers land, then zero events (the read phase re-opens).

**Why**: the ladder's unit tests pin schedule arithmetic in-process, and
the Go e2e pins the two break shapes through an httptest backend. This
case drives the same two shapes through the REAL binary on the eval lane
with a zero-cost scripted endpoint, so the wiring (ladder shared across
both phases, `SEEK_LLM_TRACE` retry line count) is watched by the trend
row.

**Shape**: `runner.sh` — two saved-off (`-no-save`) `seek -yolo -json`
runs against `eval/tools/fake_fault_endpoint.py` (`FAULT=transient`, fake
key, $0 API), each with its own endpoint instance and `LOG`. The first
POST of each arm is cut in the arm's shape; the second streams
`recovered`. `SEEK_LLM_TRACE=1` makes the silent recovery visible as one
stderr `[llm-trace] retry` line.

**Assertions** (`runner_fact` lines, counted by
`runner_assert_failures`; per-arm prefix `open_` / `body_`):

- `<arm>_recovered_text` — `recovered` reached stdout.
- `<arm>_turn_stopped` — `turn_end.finish_reason == "stop"`.
- `<arm>_agent_end` — exactly one `agent_end`.
- `<arm>_wire_two_posts` — the endpoint log holds exactly 2 POSTs (the
  fault and exactly one retry — the one-attempt-pool claim).
- `<arm>_trace_single_retry` — exactly one stderr `[llm-trace] retry`
  line, naming `(open)` for arm open and `(reopen)` for arm body.
- `<arm>_no_error_line` and `exit_zero_<arm>` — the round completed.

**Status**: `record_only: true` — a fake-key observation case for
`--lane fakekey`; not in `lane-release`.
