# seek — project guide for AI assistants

Auto-loaded by **seek** at startup (and other `AGENTS.md`-convention tools) — the canonical agent instructions for this repo live here. Treat them as mandatory project conventions.

## Development checkout (worktree-first, non-negotiable)

Never edit in the `main` checkout — it is shared: `git status` listing paths you never touched means another session writes there now, and two sessions' staged sets sweep each other's commits (`87a9c5af`). Work via `enter_worktree` / `exit_worktree` or a `drive/<card>` branch; landing on main is the merge step's job (`butler drive merge`). Dirty by accident: `git commit --only <paths>` once `git diff --cached --stat` shows nothing foreign. Precedents: `docs/pitfalls/tooling/` "git add 只加不清…" / "…没开 worktree…".

## Pitfall recording (load-bearing — read this)

When you fix a non-obvious bug, discover an undocumented API constraint, or hit surprising behaviour — anything that cost you more than a minute, a contract not documented where you'd look, a tooling/classifier/sandbox workaround, or a design constraint that would be rediscovered painfully:

1. **Create one file per entry: `docs/pitfalls/<section>/<slug>.md`** (template and sections: [`docs/pitfalls/README.md`](docs/pitfalls/README.md)). Terse — symptom, root cause, fix, lesson, refs. `scripts/pitfalls-count.sh --check` validates the format; the ledger's byte budget is a merge gate (`scripts/weight.sh --check docs/pitfalls`), so condense to pay for growth.
2. **Add a `Pitfall: <one-line summary>` trailer** to the commit message, one per pitfall — `scripts/extract-pitfalls.sh` rebuilds the ledger from them.

Not pitfalls: typos, missing imports, version bumps, refactors, anything `go vet` or reading the code shows. If unsure, log it — but only pitfalls from the change at hand; unrelated discoveries go in your final message for the user to decide.

## Architecture (non-negotiable)

- **DeepSeek-first, two-tier providers.** `pkg/deepseek` is a first-class client (cache metadata, reasoner content); `pkg/llm` is a thin interface for second-tier providers (Anthropic / OpenAI / Gemini; GLM via `compatible`). **`pkg/deepseek` must not import `pkg/llm`** (CI lint enforces it).
- **Model capabilities live in `internal/modelcap`, never in a provider package**: `modelcap.Vision` / `modelcap.Files` (does this model take images / documents) and `modelcap.LaneOf` (which lane speaks this wire id). Second-tier images and documents ride `llm.Message.Images` / `.Files`; text-only messages must keep their exact previous wire bytes (prefix cache).
- **Skills**: loader `internal/skill` (read-only, runs at startup), install `internal/skillmgr`, call stats `internal/skillstats`, CLI/TUI `internal/skillcli`. **Only `skillmgr` and `skillstats` may write under `~/.seek/skills/`.** Auto-distillation (`internal/skilldistill`, default off) drafts into `~/.seek/skills/.drafts/` and **never installs** — installing is a human action (`seek skill install`, or the `/distill` review's `s` key).
- **Typed agents**: loader `internal/agenttypes` (read-only); **only `internal/agentsmgr` may write under `~/.seek/agents/`**.
- **Plan mode**: the `propose` and `plan` tools; state is folded from the transcript (`plan/reconstruct.go`); approval snapshots in `~/.seek/projects/<id>/plans/` are write-once artifacts, not state.
- **i18n is view-layer only** (`internal/i18n`; every key in all catalogues). LLM-visible strings and the status bar stay English.
- **RPC**: read-only data-plane methods live only in `internal/rpc`'s `Registry` (`seek serve` `/rpc`). `--rpc` stdio's three methods are a frozen legacy surface — never add methods. IDE integration goes through ACP (`seek acp`).
- Design detail and history: [`docs/agents-detail.md`](docs/agents-detail.md) § Architecture and the PRDs in [`docs/prd/`](docs/prd/).

## Tool usage workflow (load-bearing)

When exploring code, follow this order — skipping steps costs tokens and breaks prefix cache:

1. **grep first** — find exact file + line before reading anything.
2. **read(offset=N) second** — read only the relevant window, not the whole file.
3. `read`'s `limit` defaults to 200 (values above error; an explicit limit is always honored; files ≤ 32 KiB come back whole only when limit is omitted).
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

`internal/permission.Policy` is the single gate every dangerous tool action goes through. Read `permission.go` before changing any gating logic.

- **Two orthogonal axes**: `Preference` (`PrefDeny` / `PrefAsk` / `PrefYolo` — how strict) and `Workflow` (`WorkflowNone` / `WorkflowPlanAnalyze` / `WorkflowPlanExecute` — which ceremony). `Check` runs workflow first; `WorkflowPlanAnalyze` is terminal and stays read-only **even under yolo**.
- **State extensions**: `preApproved` (plan-execute step fast-path, cleared on every exit), `alwaysAllow` / `alwaysDeny` (per-Kind session allow/deny lists, last answer wins, both cleared on any pref/workflow change; deny refuses only where Ask would prompt), `Action.ReadOnly` (set only by `internal/tools/bash/readonly.go`).
- `Action.Display` is render data — the gate reads only its identity fields, pinned in `internal/guards` (`DisplayReads`). Need richer y/N text? Extend `Display`, not `Action`.
- **Denials are tool results (`permission.ErrDenied`), never fatal errors** — the model must see "denied, here's why" to recover the turn.
- Prefer a flag (`Action.ReadOnly`) or a tool-owned gate (git subcommand whitelist, webfetch URL gate) over a new `Kind`; a new workflow is one `case` in `Check`.
- Full lifecycle and rationale: [`docs/agents-detail.md`](docs/agents-detail.md) § Permission model and `docs/prd/feature-permission-refactor.md`.

## When a tool fails or returns unexpected content

Self-recovery first — "ask the user" is the LAST resort. Read the error (the hints are usually IN it), try alternative tools/paths, and prefer the repo (plus source code) over the internet; only when truly blocked, ask via `ask_user` with a 2–4 option picker, not free-form. Full playbook with examples: `docs/pitfalls/README.md` § "Tool-failure self-recovery".

## Code conventions

- **Stdlib first.** `pkg/deepseek` has zero external deps.
- **Tool JSON schemas are package-level `[]byte` constants** — identical bytes across turns are what let the prefix cache hit.
- **Tool schemas must not expose parameters that let the model bypass output size limits** (`read` limit ≤ 200, `grep` `max_matches` default 20, `propose` ≤ 20 steps). Every `integer` carries `maximum`, every `array` `maxItems`, runtime-checked (`guards.SchemaMaximaViolations`). Reject values above a safety-critical max with a clear error.
- **New tools** live at `internal/tools/<name>/` with a `New(...)` constructor; inject `*permission.Policy` if the tool can mutate the filesystem or shell, or takes a path to read, `*askuser.Policy` if it wants user choice. Descriptions are tuned through [`eval/README.md`](eval/README.md).
- **Sink interfaces: don't break the main contract — add OPTIONAL sibling interfaces** and upcast at the call site (`if r, ok := sink.(FooReporter); ok { … }`).
- **Wire-format strings are contracts when something parses them**: additions go AFTER the closing token (`[plan: approved] (auto-approve-per-step)`), and a new variant gets a `HasPrefix` test.
- **Session format is JSONL** (`schema_version=3`): line 1 is the header, then one `deepseek.Message` per line; `loadMeta()` reads only line 1. Legacy `.json` is never read.
- **Reconstruct state from the transcript.** Before adding state, ask "can this be folded from the transcript?" No parallel state file, and no parallel runtime field kept in step by a `reconstruct()` — that is two sources of truth. Plan state is the shape to copy; `Policy.preApproved` is the one to avoid. Rationale: [`docs/agents-detail.md`](docs/agents-detail.md) § Code conventions, [`docs/dsh-analysis.md`](docs/dsh-analysis.md) §2 / §9.2.
- **`.butler/` (merge-gate declaration) is machine-local — never commit.**

## Testing (load-bearing)

**Test the failure modes, not just the happy path** — `986a485` shipped under green CI because nothing exercised mid-stream cancellation. Where applicable, every feature ships tests for **cancellation** (`ctx.Done`), **mid-loop interruption**, **malformed input** (LLM JSON, partial SSE), **concurrent access** (`-race`), and **persistence round-trip plus corrupt-state recovery** (`session.Repair`). Skipping one that applies needs a stated reason in the final message and PR ("real-API behaviour only" is valid; "didn't have time" is not).

- `go test -race ./...` before every commit (CI runs it on three OSes); check `go test -race -cover` for anything you touched at 0%.
- If the mode blocks bash, say which tests remain unrun and ask the user to switch modes or run them — never skip silently.
- Tests use `httptest` fake backends — no real key. For real-API smokes, put the key in `.env` (gitignored), never on the command line.
- Repo-wide invariants live as guards in `internal/guards` — extend those, not prose. Detail: [`docs/agents-detail.md`](docs/agents-detail.md) § Testing.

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
