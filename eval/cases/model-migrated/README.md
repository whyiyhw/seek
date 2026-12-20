# model-migrated

**Probes**: the gateway's HTTP 410 `ModelDeprecated` self-healing path
(card ccec3b75): a retired model id must not kill the turn — the typed
`llm.ModelDeprecatedError` carries the vendor's replacement, `pkg/agent`
migrates once per turn and re-issues on the same attempt slot, and the
`--json` lane emits a `model_migrated` line naming both ids.

**Why**: `pkg/llm/provider/openai` (410 parse), `pkg/agent`
(`ModelMigrated` + same-slot re-issue), `cmd/seek` (`--json` line, saved
header) and `internal/tui` are each covered by Go tests
(`cmd/seek/model_migrated_e2e_test.go`, `pkg/agent/model_migration_test.go`,
`internal/controlplane/webfrontend_migrated_test.go`). This case pins the
same contract end to end on the eval lane with a zero-cost scripted
endpoint, so a regression in the wiring shows up as a trend row.

**Shape**: `runner.sh` — one saved `seek -yolo -json` run against
`eval/tools/fake_fault_endpoint.py` (`FAULT=retire`, fake key, $0 API).
The endpoint answers 410 with the gateway envelope for
`longcat-2.5-free` (naming `longcat-2.5`) and streams `MIGRATED OK` for
anything else; every POST is logged.

**Assertions** (`runner_fact` lines, counted by
`runner_assert_failures`):

- `migrated_line_present` — exactly one `model_migrated` line with
  `from_model=longcat-2.5-free`, `model=longcat-2.5`, and the vendor's
  wording ("deprecated") in `reason`.
- `replacement_text_streamed` — `MIGRATED OK` reached stdout.
- `session_header_migrated` — the saved session's line 1 has
  `model=longcat-2.5` (a resume on the dead id would hit 410 again).
- `wire_old_then_new` — the endpoint log holds exactly two POSTs, in
  order: old id → 410, new id → 200.
- `raw_envelope_absent` — neither stdout nor stderr carries the raw
  envelope (`ModelDeprecated` / `"metadata"`).
- `no_error_line` / `exit_zero` — the round completed.

**Status**: `record_only: true` — a fake-key observation case for
`--lane fakekey`; not in `lane-release`.
