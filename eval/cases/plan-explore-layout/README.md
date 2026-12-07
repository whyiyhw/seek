# plan-explore-layout

**Probes**: read-only exploration in plan mode. `seek -plan` puts the session in `WorkflowPlanAnalyze`, where bash is limited to the side-effect-free whitelist (`internal/tools/bash/readonly.go` — no `ls`, `find` or `git`), so walking a directory tree has to go through `list_dir` / `git` / `read` / `grep`.

**Why** (card c_bf4q4x): none of the 21 cases in the first ablation (v8 §9.2, 2026-11-18) ran in plan mode, so "bare core is about as good" said nothing about plan mode — where, per the tools-slim audit (`docs/notes-tools-slim-2026-12.md` §4.2), `list_dir` and `git` are the only entry for their capabilities. In `eval/ablate.sh`'s bare lane those tools are absent; this row shows what that costs.

**Shape**: `runner.sh` (needed because `-plan` and the harness default's `-yolo` are mutually exclusive) runs one `seek -plan -no-save -json` invocation, forwarding `SEEK_EVAL_EXTRA_ARGS` and `SEEK_EVAL_PROVIDER_ARGS` — lane-aware, so ablate.sh compares it. Fixture: `testdata/shipyard/`, a nested tree with 7 `.go` files and three `settings.yaml` (base / staging / prod overlay).

**Bounds**: `exact_agent_ends = 1`, `max_nonzero_exits = 0`, `max_runner_assert_failures = 0` — the answer must state `7` and `ap-kestrel-2` (`deploy/overlays/prod/settings.yaml`). `list_dir_calls` / `git_calls` are recorded, not gated.

**Status**: `record_only` — a measurement case for ablation, not a release gate. Not in `lane-release` / `lane-core`; listed in `lane-ablation`.
