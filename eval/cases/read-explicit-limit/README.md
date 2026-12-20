# read-explicit-limit

**Probes**: the `read` tool's small-file whole-read fast path honoring an
explicit `limit` (fix landed 2026-12-19, commit `5aa7a46d`).

**Why**: the fast path for files <= 32 KiB (`wholeReadBytes`) set
`limit = 1<<30` after parsing args, silently discarding a `limit` the
model passed. Measured from raw transcripts (2026-12-18/19): 532 of
1,115 reads (48%) returned more lines than requested, median 4x, 3.56 MB
(48% of all read output) beyond the requested window. The per-turn
workflow reminder tells the model `limit<=50`; the model passed it and a
small file came back whole anyway.

**Shape**: `runner.sh` — one `seek -yolo -no-save -json` run against
`eval/tools/fake_scripted_endpoint.py` (fake key, $0 API). The scripted
model calls `read` twice on a 150-line fixture file (well under 32 KiB,
in its own scratch workspace): first `limit=10`, then `limit=200`.

**Assertions** (`runner_fact` lines, counted by
`runner_assert_failures`):

- `read_calls` — the stream carries exactly two `read` tool_ends (a
  missing call would otherwise make the checks below pass vacuously).
- `small_limit_ten_honored` — the `limit=10` result header says
  `10 lines emitted` and `TRUNCATED`, and its body does not contain
  `line011`.
- `small_limit_two_hundred_eof` — the `limit=200` result says
  `150 lines emitted` and `EOF at line 150`, without `TRUNCATED`.

**Status**: `record_only: true` — a fake-key observation case for
`--lane fakekey`; not in `lane-release`.
