# tool-arg-maxima

**Probes**: the runtime guards behind the schema maxima sweep (commit
`4e632855`, which added `maximum` / `maxItems` to the size-bearing
parameters of `read`, `git`, `edit` and `memory_*`). When a model ignores
the schema ceiling, each tool must reject the call with a clear in-band
error instead of clamping silently or scanning something huge.

**Why**: the schema is the model's only in-band signal of a tool's real
limit, but Go unit tests (`read_test.go`, `git_test.go`, `edit_test.go`,
`memorytool_test.go`) cover the guards in-process. This case drives the
REAL binary + real tools end to end on the eval lane, so a change that
drops one guard (or makes a tool accept an out-of-range value) turns a
trend row red instead of drifting unseen.

**Shape**: `runner.sh` — one `seek -yolo -no-save -json -memory rw` run
against `eval/tools/fake_scripted_endpoint.py` (fake key, $0 API) in a
scratch workspace holding a small fixture file. The scripted model calls
five tools with oversized values:

1. `read` offset=1000001 (max 1000000)
2. `read` limit=201 (max 200)
3. `git` subcommand=log, args = 33 elements (max 32)
4. `edit` expected_replacements=1001 (max 1000)
5. `memory_remember` with 11 tags (max 10)

**Assertions** (`runner_fact` lines, counted by
`runner_assert_failures`; each compares the named tool's `tool_end`
error text against the tool's own message shape):

- `read_offset_rejected` — error contains `read: offset=1000001 exceeds maximum (1000000)`
- `read_limit_rejected` — error contains `read: limit=201 exceeds maximum (200)`
- `git_args_rejected` — error contains `git: too many args (got 33, max 32)`
- `edit_replacements_rejected` — error contains `edit: expected_replacements=1001 exceeds maximum (1000)`
- `memory_tags_rejected` — error contains `memory_remember: too many tags (got 11, max 10)`

**Status**: `record_only: true` — a fake-key observation case for
`--lane fakekey`; not in `lane-release`.
