# memory-tool-calls

**Probes**: `memorytool`'s two entry points survive the wire — under
`-memory rw` they are mounted, they accept exactly the argument shape
their (slimmed) JSON schemas declare, and they still return their
documented result text.

**Source**: card `c_pqagvp` (工具减法 3/3). The audit
([`docs/notes-tools-slim-2026-12.md`](../../../docs/notes-tools-slim-2026-12.md)
§ 3.2) found `memorytool` has **zero** eval binding: no case, no lane
file and no `run.sh` metric names `memory_*`, so a description/schema
slimming there could break the tool contract with every gate still
green. This case is that missing pin.

**Shape**: `runner.sh` — the case needs its own endpoint, its own
isolated `SEEK_HOME` (so the run can't inherit this machine's real M
index) and an explicit `-memory rw` (that is the only mode where the
write-side tools are mounted; absent `--memory` already means `rw`).

The "model" is [`eval/tools/fake_memory_endpoint.py`](../../tools/fake_memory_endpoint.py),
a scripted OpenAI-compatible fixture — fake key, zero API spend. Like
`plan-e2e`, this case measures the **toolchain**, not model choice: a
real model's decision to call `memory_remember` is exactly what an
unattended fake-key lane cannot measure.

**State machine**: `memory_remember(name, tagline, content, tags)` →
`memory_recall(name)` → text `MEMORY-E2E-DONE`.

**Assertions** (`runner_fact` lines, counted by
`runner_assert_failures`):

- `remember_result_text` — the `memory_remember` tool result contains
  `remembered "eval-memory-entry" in project memory`. Reaching it at
  all proves the tool is mounted under `-memory rw`, that the
  permission gate passed, and that its schema still accepts all four
  declared fields (`name`, `tagline`, `content`, `tags`).
- `recall_result_body` — the `memory_recall` result carries the
  entry's tagline AND content, i.e. the `name` branch returned the
  full serialised entry rather than a query listing.
- `no_denied` — zero `permission denied` tool ends (a `-yolo` run must
  not have to answer a picker the scripted driver cannot answer).

Every early-out emits a **failed** fact: an empty stream would otherwise
read as every bound vacuously satisfied (`plan-e2e`'s doctrine, see its
`runner.sh`).

**Negative control (run once, 2026-12-09, `-memory rw` → `-memory ro`)**:
the assertions are not vacuous. Flipping the mount to `ro` makes the scripted
model's `memory_remember` disappear (`unknown tool: memory_remember …`,
`remember_result_text: failed`) and forces the recall leg to the wrong branch
(`memory is not available in this session …`, `recall_result_body: failed`),
so the case goes red exactly where the slimming could have broken it. The
`record_only` RECORD line stays green regardless — read the per-round
`PASS/FAIL` line and the two `runner_fact` lines, not the summary
(`docs/pitfalls/eval/record-only-cases-hide-their-verdict-in-the-per-round-line-reading-the-record-line-passes-anything.md`).

**Why `record_only`**: the case is a mechanical plumbing pin with a
scripted model — its pass/fail is deterministic, so there is nothing
about model behaviour to calibrate before gating. It is recorded so it
never colours a lane verdict while the record shows it green.

**Not in a lane**: the case costs $0 API and runs in ~1s, but `core`
is a curated low-cost *model-behaviour* subset and `release` is the
load-bearing-axis gate; neither needs a synthetic fixture pin. Add it
explicitly (`eval/run.sh memory-tool-calls ./seek`) when touching
`internal/tools/memorytool/`.
