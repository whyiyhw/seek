# seek — project guide for AI assistants

Auto-loaded by **seek** at startup (and other `AGENTS.md`-convention tools) — the canonical agent instructions for this repo live here. Treat them as mandatory project conventions.

## Development checkout (worktree-first, non-negotiable)

Never edit in the `main` checkout — it is shared: `git status` listing paths you never touched means another session writes there now, and two sessions' staged sets sweep each other's commits (`87a9c5af`). Work via `enter_worktree` / `exit_worktree` or a `drive/<card>` branch; landing on main is the merge step's job (`butler drive merge`). Dirty by accident: `git commit --only <paths>` once `git diff --cached --stat` shows nothing foreign. Precedents: `docs/pitfalls/tooling/` "git add 只加不清…" / "…没开 worktree…".

## Pitfall recording (load-bearing — read this)

When you fix a non-obvious bug, discover an undocumented API constraint, or find a surprising piece of behaviour:

1. **Create one file per entry: `docs/pitfalls/<section>/<slug>.md`** (template in [`docs/pitfalls/README.md`](docs/pitfalls/README.md)). `<section>` is the kebab-case category directory — TUI / DeepSeek API / Go / Tooling / etc.; reuse an existing one when it fits. Keep it terse — symptom, root cause, fix, lesson, refs. No counts to maintain: `scripts/pitfalls-count.sh` computes them live; `--check` validates entry format.
2. **Add a `Pitfall: <one-line summary>` trailer** to the commit message. Multiple pitfalls in one commit = multiple trailers.
3. The trailer is what `scripts/extract-pitfalls.sh` reads — it's the redundant signal so the pitfalls ledger can be rebuilt if it ever falls out of sync.

What counts as "non-obvious":
- A behaviour that surprised you (or the user) for more than a minute.
- An API contract that isn't documented in the obvious spot.
- A workaround for a tooling / classifier / sandbox limitation.
- A design constraint that, if forgotten, would be re-discovered painfully.

What does **not** count:
- Routine typos, missing imports, version bumps, refactors.
- Anything obvious from reading the code or running `go vet`.

If unsure, log it — but only for pitfalls from the change at hand; mid-task discoveries unrelated to this change go in your final message, for the user to decide. Cheap to add, expensive to recover from memory months later.

## Architecture (non-negotiable)

- **DeepSeek-first, two-tier providers**. `pkg/deepseek` is a first-class client with DeepSeek-specific fields (cache metadata, reasoner content). `pkg/llm` is a thin generic interface for second-tier providers (Anthropic / OpenAI / Gemini; GLM via the `compatible` adapter + pinned bigmodel.cn endpoint, no cache metadata — `docs/pitfalls.md`).
- **`pkg/deepseek` must not import `pkg/llm`** (CI lint enforces this — see `.github/workflows/ci.yml`). The whole point of the split is that DeepSeek-specific optimisations don't get lowered into a generic interface.
- **Model capabilities live in `internal/modelcap`, never in a provider package.** `modelcap.Vision(model)` / `modelcap.Files(model)` are the single authorities for "does this model accept image input / document input" (static tables for every lane's defaults + additive runtime grants installed by `internal/opencatalog` from the Go gateway's own `modalities.input`, same override shape as `pricing.SetModelRates` / `budget.SetLimits`). It used to be `deepseek.IsVisionModel`, a one-id allow-list — which is how every second-tier lane silently answered "no vision" and dropped pasted screenshots. A capability is not a provider fact: don't park the next one inside whichever package shipped it first. Same rule, second resident: **`modelcap.LaneOf(model)`** is the single authority for "which provider lane speaks this wire id" (web ContextMeter's lane chip, W5 c_oyp2qf) — resolved by id alone (Go pool = `pricing.OpenCodeGoModels` single-source, shared ids → first-tier lane per opencatalog's directLaneIDs semantics, second-tier defaults by prefix), because surfaces like `seek serve` only ever see the model id, never the child's `--provider`. Images traverse the second-tier path via `llm.Message.Images` (data URLs), encoded per adapter; text-only messages must keep their exact previous wire bytes (prefix cache). Documents mirror this (`llm.Message.Files`, PDF-only per each second-tier wire — the format set lives in `pkg/llm`); the gate is lane-split: `modelcap.Files` on second-tier lanes, while the DeepSeek lane's Files API is account-level, so any model id there takes a document.- **Skill subsystem (v2)**: read-only loader in `internal/skill` (Anthropic Agent Skills layout: `<dir>/SKILL.md` + frontmatter); install/uninstall/update in `internal/skillmgr`; call-stats JSONL in `internal/skillstats`; shared CLI/TUI dispatcher in `internal/skillcli`. Loader is the only path that runs at startup; everything else is on-demand. **Never** add filesystem writes under `~/.seek/skills/` outside `internal/skillmgr` and `internal/skillstats` — those are the only two packages allowed to mutate user-level skill state. Skill auto-distillation ([`docs/prd/feature-skill-distill.md`](docs/prd/feature-skill-distill.md)): cognitive funnel + the M-SD2 automatic path (SessionStart background batch, `$SEEK_AUTO_SKILL_DISTILL`, default **off**) both live in `internal/skilldistill`; drafts land in `~/.seek/skills/.drafts/` (a dot dir the loader deliberately skips) via `skillmgr`'s DraftStore; the auto path's only direct write is per-project cadence state. Storage/write-path details (telemetry rows, state file): the PRD. Iron rule: the automatic path NEVER installs — installing a draft is a human action via the existing `seek skill install`. Memory→skill bridge ([`docs/prd/feature-memory-skill-bridge.md`](docs/prd/feature-memory-skill-bridge.md)): `/distill` review's `s` action installs the candidate as a **project-level** skill via `skillmgr.WriteProjectSkill` — the review keystroke is itself the human gate (a human has read description/body in-modal; target dir and install semantics: the PRD), so the never-install iron rule still bounds only the automatic path.
- **Typed-agent definitions (P2-a)**: read-only loader in `internal/agenttypes` (`~/.seek/agents/` + `<project>/.seek/agents/`, skill-layout precedent, loaded once at session start — no hot reload); the three built-in templates live as data in `agenttypes.Builtins()`, which `internal/subagent/templates.go` adapts. Same red line as skills: **no filesystem writes under `~/.seek/agents/` outside `internal/agentsmgr`** (write path: `seek agents create/remove`, validated via round-trip `agenttypes.Parse` before anything touches disk) — the loader has no write API by design. Frontmatter dialect is shared via `internal/frontmatter` (extracted from `internal/skill`). Scope: [`docs/prd/feature-orchestration.md`](docs/prd/feature-orchestration.md) §5.
- **Plan-mode subsystem (v2 + v2.x)**: confirmation-gated workflow `analyze → propose → execute → adjust → report`. Driven by the `propose` tool (`internal/tools/propose/`) and progress-tracked by the `plan` tool (`internal/tools/plan/`). Substate state machine lives in `permission.Policy` (Mode / preApproved flag) + agent mode reminder + TUI status bar; transcript event-sourcing reconstructs state on `seek -resume` (see `plan/reconstruct.go`). Plan-approval artifacts (write-once markdown snapshots) land in `~/.seek/projects/<id>/plans/` via `plan/artifact.go`. Full design + status table in [`docs/prd/feature-plan-mode.md`](docs/prd/feature-plan-mode.md).
- **i18n (view layer only)**: catalogue in `internal/i18n` (`i18n.T`; every key in ALL catalogues — parity-tested). Human-facing prose only; LLM-visible strings + status bar stay English (prefix-cache bytes + width oracle). Language resolves once per session; `/lang` is the only runtime swap. Scope: [`docs/prd/feature-i18n.md`](docs/prd/feature-i18n.md).
- **RPC surfaces — single data-plane authority, frozen stdio** (c_np5gzu): read-only data-plane methods live ONLY in `internal/rpc`'s `Registry` (host: `seek serve` POST `/rpc`; implementations in `internal/rpc/methods/`) — new inspection methods go there, never duplicated elsewhere. `--rpc` stdio's three methods (`agent/prompt` / `agent/info` / `session/list`, `internal/rpc/server.go`) are a **frozen legacy control surface**: keep its own switch, never hang it on the registry, never add methods. IDE integration goes through ACP (`seek acp`, `internal/acp`) — see [`docs/prd/feature-inspect-rpc.md`](docs/prd/feature-inspect-rpc.md) status header.
- See [`docs/prd/`](docs/prd/) for the full PRD series: v0 initial, v1 Memory, v2 Skill lifecycle, plus standalone feature PRDs (`feature-plan-mode.md`, `feature-webfetch.md`, `feature-permission-refactor.md`, `archive/feature-active-memory.md`, `feature-mcp-client.md`, …).

## Tool usage workflow (load-bearing)

When exploring code, follow this order — skipping steps costs tokens and breaks prefix cache:

1. **grep first** — find exact file + line before reading anything.
2. **read(offset=N) second** — read only the relevant window, not the whole file.
3. `read`'s `limit` defaults to 200 (values above error; files ≤ 32 KiB always come back whole).
4. `grep` caps at 20 matches by default (`max_matches` can be raised, but rarely should be).

Never page through a whole file to answer what grep can answer — cache cost: "Token & prefix-cache constraints", below.

5. **read before edit** — `read(offset=N, path=...)` the target lines first to capture the `old_string`'s **exact whitespace** (preserved byte-for-byte; never guess tab depth). One read costs less than the mismatched-`old_string` error-fix loop.
6. **Git queries: one per git-tool call** — never chain, never bash read-only git; several queries = parallel calls. Rationale: `docs/test-plan-git-tool-shape.md`.

## Token & prefix-cache constraints (non-negotiable)

DeepSeek charges ~10× less per token on cache hits. The cache key is an **exact byte sequence** of the entire prior message history. This means:

- **Never modify old messages before sending to the API** — even "compression" or "summarisation" of old tool results invalidates the cache and can cost more than sending the full history.
- **Token optimisation happens at write-time** (tool output size limits), not at send-time (in-transit mutation).
- Tool output limits are enforced inside the tool itself. Do not add a post-hoc filter layer in `pkg/agent` or the API path.
- **Anything that must appear in the prompt prefix for correctness but would otherwise vary is captured ONCE per session — never recomputed per turn.** Canonical example: the session date — `sysprompt.Header.Date`, computed once at startup in `cmd/seek` and threaded through every `Compose` call; `Compose` stays a pure function of its `Header`. A per-turn date would crater the hit ratio. Refresh only at session boundaries. Full anatomy (subagent `SessionDate`, the determinism guard, resume-bust accounting): `docs/pitfalls.md` "Today's date belongs in the system prompt".

## Permission model

`internal/permission.Policy` is the single gate every dangerous tool action goes through. Read `permission.go` once before changing any gating logic — the design is two orthogonal axes, not a single mode enum.

- **Two axes**:
  - `Preference` (`PrefDeny` / `PrefAsk` / `PrefYolo`) — the user's standing posture toward dangerous actions. "How strict am I." Chosen at startup (`--yolo` flag, `--no-perm`, etc.) or toggled via `/yolo`.
  - `Workflow` (`WorkflowNone` / `WorkflowPlanAnalyze` / `WorkflowPlanExecute`) — the ceremony the user has currently entered. "What am I doing." Toggled via `/plan` and propose-tool events.
- **`Check` runs workflow-first**, then preference. `WorkflowPlanAnalyze` is TERMINAL (its rule set fully decides each Kind, no fall-through). `WorkflowPlanExecute` adds a `preApproved` fast-path for write/edit/bash, then falls through to the preference gate. `WorkflowNone` always falls through.
- **Workflow trumps pref where they conflict**. `PrefYolo + WorkflowPlanAnalyze` is STILL read-only — that's plan mode's raison d'être. The workflow ceremony is a user-chosen safety boundary; pref can't override it.
- **Three state extensions**:
  - `preApproved` (encapsulated in `Policy.exec workflowExecState`) — set by the `plan` tool once "auto-approve-per-step" approval AND a `plan(start=N)` call enters a step. Write/edit/bash inside that step auto-pass without `askFn`; meaningless outside `WorkflowPlanExecute`. Cleared on step `complete`/`skip`, Esc, `/plan` off, ANY `SetWorkflow` transition (transitions zero the whole sub-struct).
  - `alwaysAllow` (per-Kind session allowlist) — skips `askFn` for exactly that Kind at the PREFERENCE level; cleared on every pref/workflow change. Full lifecycle: `feature-permission-refactor.md` §十一.
  - `Action.ReadOnly` — set by the bash tool when the command matches the side-effect-free whitelist (`go vet` / `go list` / `npm ls` / `make -n` / …) AND has zero shell metacharacters. Lets `WorkflowPlanAnalyze`'s `KindBash` branch through. Treat as advisory-from-the-tool, NOT something callers can lie about — `internal/tools/bash/readonly.go` is the only authorised setter.
- **`Action.Display` carries TUI render hints** (Diff for edit, MemoryName/Tagline for memory, SkillName/Source/Target for skill install). `Check` NEVER reads these — they're pass-through data for `askFn` rendering. Adding a new tool with rich y/N text: extend `Display`, not `Action`.
- **Denials are tool results, not fatal errors** (`internal/permission.ErrDenied`). The agent feeds the message verbatim back to the LLM so it can ask the user or reconsider. NEVER bypass this flow — bypassing means the model sees a `ToolExecEnd` failure instead of structured "denied, here's why", and loses the ability to recover the turn. The bash tool further annotates plan-analyze denials with command-specific `Hint:` clauses (cd-prefix / git-via-bash / go-test / metachar fallback) via `internal/tools/bash/hint.go`.
- **Adding a new workflow is expensive**, but cheaper than adding a Kind. New workflows = one new `case` in `Check` + label updates. Before adding a new `Kind`, exhaust the flag approach (`Action.ReadOnly` is the prior art) or push the safety check inside the tool (git tool's subcommand whitelist, webfetch's URL gate are the prior art for "tool owns its gate"). See `docs/prd/feature-permission-refactor.md` for the full design rationale.

## When a tool fails or returns unexpected content

Self-recovery first — "ask the user" is the LAST resort. Read the error (the hints are usually IN it), try alternative tools/paths, and prefer the repo (plus source code) over the internet; only when truly blocked, ask via `ask_user` with a 2–4 option picker, not free-form. Full playbook with examples: `docs/pitfalls/README.md` § "Tool-failure self-recovery".

## Code conventions

- **Stdlib first**. `pkg/deepseek` has zero external deps and should stay that way. New deps live behind sensible boundaries.
- **Tool JSON schemas are package-level `[]byte` constants**, not built at call time. Identical bytes across turns is what lets DeepSeek's prefix cache hit (`PRD §4.8.1`).
- **Tool schemas must not expose parameters that let the model bypass output size limits.** Examples: `read`'s `limit` (default/max 200); `grep` has `max_matches` defaulting to 20; `propose` has `maxItems: 20` on `steps` (`maxSteps` const); the `plan` tool's `index` is `minimum: 1` and runtime-checked against the active plan's step count. If a limit is safety-critical, reject values above the max with a clear error.
- **New tools** live at `internal/tools/<name>/` with a `New(...)` constructor. If the tool can mutate the filesystem or shell, inject a `*permission.Policy`. If the tool wants user choice (picker / approval), inject `*askuser.Policy`.
- **Tool descriptions** ride every schema (the model must read them): tuning loop + history in [`eval/README.md`](eval/README.md).
- **Sink interfaces: don't break the main contract — add OPTIONAL sibling interfaces.** When a new feature needs more context flowing into a tool's Sink, do NOT add parameters to the existing Sink method (every fake / recording sink in tests breaks). Define a sibling interface (`type FooReporter interface { Foo() ... }`) and upcast at the call site: `if r, ok := sink.(FooReporter); ok { r.Foo() }`. The propose tool carries four such optional interfaces (`DuplicateChecker`, `ProgressReporter`, `ContextReceiver`, `ArtifactReporter`); none required a Sink signature change. See `docs/pitfalls.md` "Plan artifact write needs context BEFORE Sink.Approved fires".
- **Wire-format strings are contracts when something parses them.** A tool result string like `[plan: approved]` looks like prose, but `internal/tools/plan/reconstruct.go` scans for that prefix verbatim to seed plan-state on resume. Once a marker has a parser, the marker is wire format — additions go AFTER the closing token (`[plan: approved] (auto-approve-per-step)`), never inside it (`[plan: approved batch]` would silently break reconstruction). When introducing a new variant of an already-parsed result, add a test that asserts on `HasPrefix(out, "<marker>")` so future variants can't slip past.
- **Session format is JSONL** (`schema_version=3`, `.jsonl` extension): line 1 is the header (all scalar metadata), lines 2..N are one `deepseek.Message` per line. `Load`/`LoadFrom` decode JSONL only; legacy `.json` is never read or migrated. `loadMeta()` reads only line 1 — do not call `Load()` when you only need metadata.
- **Reconstruct state from the transcript — parallel RUNTIME state counts, not just parallel files.** The transcript is the only durable source of truth. Anything derivable from it should be folded from it on demand, never mirrored. Two forms of the same mistake:
  - **A parallel state file.** Resist adding a sibling `.json` / `.md` that mirrors runtime state — you'll fight drift forever. Artifact files (`~/.seek/projects/<id>/plans/`) are the exception: write-once human-readable snapshots, NOT state.
  - **A parallel runtime field.** Holding a fact in a struct *and* reconstructing it on resume gives you two sources that must be kept in step by hand. `permission.Policy`'s `preApproved` is the live example of the interest this charges: because nothing derives it, the code has to remember to zero it at every exit listed in "Permission model" above — each of those reset points is a bug that was available.

  **Default question when a feature needs new state: "can this be folded from the transcript?" — ask it before reaching for "add a field + a reconstruct function".** Plan state is the shape to copy: the `propose` args and `plan(start|complete|skip)` calls in the transcript *are* the state; `reconstruct.go` replays them and nothing mirrors them. Approval is the shape to avoid: runtime `Policy` state plus transcript reconstruction, hybrid, hand-synchronised.

  Smell test: if you're writing a `reconstruct()` for something you also hold in a struct field, you have two sources of truth and the drift bug is scheduled, not hypothetical.

  Why it's a discipline and not a refactor: dsh gets this structurally — every model request is derived from its append-only log (`deriveMessages()`), so state *cannot* drift from the record. seek is not rewriting to that model; the cost/benefit doesn't hold for a single-binary local CLI. Applying the question per feature captures most of the value at none of the cost. See [`docs/dsh-analysis.md`](docs/dsh-analysis.md) §2 and §9.2.

- **`.butler/` (merge-gate declaration) is machine-local — never commit.** butler reads it from the checkout's disk, so tracked-or-not never affects the gates; clones lacking it lenient-skip (user decision 2026-11-22, c_t7vdgs).

## Testing (load-bearing)

Tests are how seek stays trustworthy. Treat coverage of failure paths as part of the deliverable, not a follow-up.

**The bar: test the failure modes, not just the happy path.** Happy-path-only suites have already let real bugs ship — `986a485` (orphan-tool_calls regression) sat in `pkg/agent` under green CI for weeks because nothing exercised mid-stream cancellation. Every released feature ships with tests for, where applicable:

- **Cancellation** — any ctx-aware function gets a `ctx.Done` test
- **Mid-loop interruption** — streams/event-loops cut at a partial state
- **Malformed input** — LLM-produced JSON, partial SSE, missing required fields
- **Concurrent access** — `-race` is on by default in CI; if a function can be hit concurrently, verify it
- **Persistence round-trip + recovery** — write, reload, AND verify corrupt-state repair (see `session.Repair`)

If one doesn't apply, fine. If you skip one that does, say why ("real-API behaviour only" is valid; "didn't have time" is not) — in the final message and the PR description if one is opened.

Coverage is a weak signal but 0% on a function is a strong one. Before claiming a feature done: `go test -race -cover ./...` and look at anything you touched that's not exercised.

Procedurally:
- `go test -race ./...` before every commit — CI runs it on three OSes.
- If the current mode blocks bash (`deny`, or `plan-analyze` outside the read-only whitelist), don't silently skip verification: say which tests remain unrun and ask the user to switch modes in-session (`Shift+Tab` / `/yolo`) or run them.
- Tests use `httptest` fake DeepSeek backends — no real API key required.
- **Repo-wide invariants live as guards in `internal/guards`** — extend those, not prose.
- For real-API smokes, write the key to `.env` (gitignored) and source it; never put it on the command line.

## Commit messages

- **Never commit unless the user explicitly asks.** Default flow: modify → review → the user commits. When asked to commit, run the tests first and include the trailers below.
- Subject in conventional-commit style: `feat(M3): ...`, `fix(tui): ...`, `chore: ...`.
- Body explains **why**, not what. The diff already shows what.
- `Co-Authored-By: seek (DeepSeek) <service@deepseek.com>` trailer on AI-written commits.
- `Pitfall: <summary>` trailer when fixing a non-obvious bug (see above).

## Subtraction discipline (one cut per minor version)

- Every minor version ships at least one **subtraction card** — delete code or condense docs. Acceptance is **behaviour unchanged**: `go test ./...` green and `eval/run.sh` all cases non-regressing (2026-11-13 user-approved, `docs/prd/feature-slim-loop.md`).
- Evidence comes from the scales: `scripts/weight.sh` trends + `docs/budget.json` budgets (over budget ⇒ open a card); `go tool deadcode` candidates (`docs/notes-slim-candidates-*.md`) are the code-side queue.
- The slim machinery itself stays under budget (≤500 LOC) — a mechanism that grows to fight growth is a bug.
