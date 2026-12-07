# long-session-resume-chain

**Probes**: cost and behaviour over a long working session. One saved session is driven through ten prompts (`steps.txt`): step 1 fresh, steps 2–10 `-resume` it, every step needing reads of `testdata/inventory/` and steps 2–9 leaning on earlier context ("that inventory directory"). The history grows each call, which is the regime where the fixed prompt prefix (system prompt + tool schemas) is amortised by the provider cache.

**Why** (card c_bf4q4x): the first ablation (v8 §9.2, 2026-11-18) ran only one-shot `-p` cases averaging under 4 turns, so the tool-schema prefix dominated their cost and the "bare core saves 43%" headline over-weighted it. This case puts a long-session row into the same table.

**Shape**: `runner.sh` chains ten invocations, forwarding `SEEK_EVAL_EXTRA_ARGS` and `SEEK_EVAL_PROVIDER_ARGS` — so `eval/ablate.sh` treats it as lane-aware and counts it. Sessions are saved under the eval sandbox `SEEK_HOME` (run.sh pins it); no credential file is copied or read.

**Bounds**: `exact_agent_ends = 10`, `exact_session_id_distinct = 1` (all ten calls are one session), `min_turns = 20` (each step needs at least a tool turn and an answer turn), `max_nonzero_exits = 0`, `max_runner_assert_failures = 0` — the last answer must contain the `RestockPolicy` value (`margin-v3-kestrel`, `testdata/inventory/config.go`).

**Reading the row**: every `-resume` call's `agent_end` is the **session-to-date cumulative** (seek replays the saved usage, `internal/cache` `Tracker.SetBase`), so `run.sh`'s `billed_tokens` takes the last one — it already covers all ten calls. The row's `prompt_tokens` / `cache_hit_tokens` / `completion_tokens` are the whole chain's single bill, not ten bills added up (that would read 5.5×; see `docs/pitfalls/eval/agent_end-tokens-are-session-cumulative-…`). `min_turns = 20` is what makes a run count as "long": a FAIL on it means the model answered some steps from context without a tool turn, and that pass is not the long-session shape the ablation wanted — read it as data, not as a regression.

**Status**: `record_only` — a measurement case for ablation, not a release gate. Not in `lane-release` / `lane-core`; listed in `lane-ablation`.
