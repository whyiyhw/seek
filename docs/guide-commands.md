# seek 命令参考 / Commands Reference

All slash commands, key bindings, and CLI flags.

---

## 1. TUI 斜杠命令 / Slash Commands

| Command | Alias | Usage |
|---------|-------|-------|
| `/help` | `/help`, `/?` | Show help topic picker; pass a topic (all, commands, keys, about) |
| `/hooks` | | List active shell hooks (user + project) |
| `/clear` | `/new` | Start a fresh conversation (saves current session, opens new one, clears screen). Ctrl+L clears display only |
| `/model` | `/model [id]` | Switch model — no arg opens a picker |
| `/effort` | `/effort [off\|high\|max]` | Set DeepSeek reasoning effort; under the default `--max-tokens`, `max` also raises the per-call completion cap to 64k, clamped to the model's own output ceiling |
| `/yolo` | | Toggle --yolo (bypass permission prompts) |
| `/plan` | | Toggle plan mode (read-only exploration → propose → execute) |
| `/review` | `/review [branch]` | Code review working-tree changes (shorthand for /code-review quick) |
| `/code-review` | `/code-review [quick\|thorough] [--fix] [--comment] [branch]` | Code-review at chosen effort level; --fix proposes fixes, --comment posts inline PR comments |
| `/branch` | | Fork this session (new ID, parent link) |
| `/compact` | | Summarise prior history to free up context (also accepted as a prompt prefix on the ACP lane — no model turn) |
| `/checkpoints` | | List git checkpoints for current session |
| `/distill` | | /distill [--dry-run] — extract project decisions into M memory (per-candidate y/n/e); --dry-run previews the skill-draft funnel, nothing written |
| `/skills` | | List loaded skills with source paths |
| `/skill` | `/skill <verb> [args]` | Manage skill packages (install, uninstall, list, drafts, …) |
| `/memory` | `/memory <verb> [args]` | Inspect project memory (list, show, search, archive) |
| `/setup` | | Re-run the API-key configuration wizard |
| `/upgrade` | `/upgrade [--force] [--dry-run]` | Download latest release and replace binary |
| `/exit` | `/exit`, `/quit`, `/q` | Quit seek |
| `/steer` | `/steer`, `/s` | Interrupt and send new instructions |
| `/undo` | `/undo [path]` | Undo the last write or edit |
| `/redo` | `/redo [path]` | Redo a previously undone write or edit |
| `/restore` | `/restore [turn]` | Restore entire working tree from a git checkpoint |
| `/goal` | `/goal [<condition> \| clear]` | Work autonomously until a condition is met. No args shows status; `clear` stops |
| `/agents` | `/agents [--all\|types]` | List subagents for this project (spawn time, type, status, turns, tokens, description); `types` lists defined agent types (built-in + `.seek/agents`) |
| `/worktrees` | | List seek-managed git worktrees (id, branch, path) |
| `/diagnose` | | Print a diagnostic report (version, OS, provider, config, session metadata) |
| `/lang` | `/lang [en\|zh]` | Switch the interface language and save it to `~/.seek/config.json`. `SEEK_LANG=zh seek` overrides it for one launch; with neither set, seek follows `LC_ALL` / `LANG`. Model-facing text and the status bar stay English |
| `/keys` | | Show the active keymap (incl. any ~/.seek/keybindings.toml overrides) |

---

## 2. 关键绑定 / Key Bindings

| Key | Action |
|-----|--------|
| `Enter` | Send message |
| `Shift+Enter` | New line (in textarea) |
| `Esc` | Cancel current response / interrupt generation |
| `Ctrl+C` | Quit seek |
| `Ctrl+L` | Clear screen (display only, keeps session) |
| `Up/Down` | Navigate history / picker items |
| `Tab` | Auto-complete file paths in textarea |
| `?` | Open help overlay (when not in textarea) |

---

## 3. CLI 参数 / CLI Flags

```bash
seek                        # Start TUI (interactive)
seek -p "question"          # One-shot prompt (non-interactive)
seek -json                  # JSON output mode (for piping)
seek --rpc                  # JSON-RPC 2.0 server mode (frozen legacy: 3 methods; for IDE use `seek acp` — see guide-zed.md; for data queries use `seek serve` /rpc)
seek --resume <id>          # Resume a saved session by ID (see seek -list)
seek --continue             # Resume the most-recently-updated session
seek --model <name>         # Override model selection
seek --provider <name>      # Override provider (deepseek/anthropic/openai/gemini/glm/opencode/opendesign/compatible)
seek --base-url <url>       # Endpoint override (always for --provider=compatible; configurable default for glm/opencode/opendesign)
seek --effort off|low|high|max   # Reasoning effort for this session (default: max; `none` = alias of off). `off` = no reasoning_effort override and the 16k completion cap; `low` is the cheapest documented reasoning rung (batch/judge lane); `max` raises the derived cap to 64k (clamped to the model). An explicit --max-tokens still wins
seek --temperature <0..2>   # Sampling temperature (absent = provider default, NO key on the wire). 0 is the determinism pin the judge lane wants
seek --max-turns <n>        # Safety bound on agent-loop iterations (default 200). A planned stop: finish_reason=max_turns when every iteration ended in a tool round, no error event, exit 0 (ACP lane: env SEEK_ACP_MAX_TURNS)
seek --max-total-tokens <n> # Safety bound on cumulative tokens one prompt round may spend (0 = default 100M). A planned stop: finish_reason=token_budget, no error event, exit 0
seek --max-wall-clock <dur> # Safety bound on wall-clock duration of one prompt round (0 = default 2h, e.g. 90m). A planned stop: finish_reason=wall_clock, no error event, exit 0
seek --auto-continue        # Inject an '[auto-continue]' nudge on text-only turns so the model resumes mid-task without user input
seek --yolo                 # Bypass permission prompts
seek --plan                 # Start in plan mode
seek --list                 # List saved sessions (ID / UPDATED / MODEL / TURNS / TOOLS / PARENT / TITLE) and exit
seek --no-save              # Ephemeral session — owns the TRANSCRIPT only; memory/skills/MCP are unaffected (see --memory, --isolated)
seek --no-title             # Disable automatic session naming (one cheap Flash call after the first turn); same as auto_title=false in config
seek --no-suggest           # Disable the predicted next-reply (predictor + placeholder + calibration); same as suggest_reply=false
seek --no-project-md        # Do not auto-load AGENTS.md from the project tree
seek --memory off|ro|rw     # Memory axis for this session (default rw = historical behaviour; ro = load + inject + memory_recall only, zero write-back; off = no memory at all). Orthogonal to --no-save — the judge lane is `--no-save --memory=ro`
seek --isolated             # Reproducibility switch: no skills, no MCP servers, no project AGENTS.md, implies --memory=off — same command, byte-identical prompt on any machine
seek --tools read,grep      # Freeze the tool surface to a whitelist (v8·T1 bare-core lane)
seek --tools none           # Zero tools: empty registry, the request carries no `tools` field at all (judge/pipe isolation)
seek --approval-stdin       # Print mode (--json) only: emit approval_request lines on stdout, read decisions from stdin (the control plane's channel)
seek --no-cron-tick         # Skip the startup cron auto-tick (jobs still fire via `seek cron tick` or the OS scheduler)
seek --dream [--dream-write]  # Read-only M→L candidate scan; --dream-write appends the candidates to soul.md
seek --theme auto|dark|light  # Color theme (default auto)
seek --keep-checkpoints     # Preserve checkpoint blobs across session end
seek --install              # Add seek to PATH (Windows)
seek --upgrade              # Download latest release and replace binary
seek --version              # Print version and exit
```

### `--json` 事件流契约 / `--json` event stream contract

`seek -p … --json` writes one JSON object per line to stdout (JSONL; human-readable diagnostics go to stderr). Event types are a stable contract — adding a type or a field is a minor change, removing or repurposing one is a major break.

| `type` | Extra fields | Meaning |
|---|---|---|
| `agent_start` | `model` | Run begins; the model bound to it |
| `turn_start` | `index` | One LLM call begins |
| `text_delta` / `reasoning_delta` | `delta` | Incremental assistant text (`reasoning_delta` = CoT from thinking-mode responses) |
| `tool_start` / `tool_delta` / `tool_end` | `id`, `name`, `args` / `delta` / `result` \| `error`, `bytes` | Tool lifecycle |
| `tool_image` | `id`, `name`, `path`, `attached`, `asset`, `width`, `height`, `bytes` \| `reason` | read-vision verdict on an image a tool read: `attached:true` when it rides the next request, else `reason` ([guide-vision.md](guide-vision.md)). `tool_end` is unchanged |
| `turn_end` | `index`, `prompt_tokens`, `completion_tokens`, `cache_hit_tokens`, `tool_calls`, `finish_reason` | One LLM call settled |
| `agent_end` | `turns`, `tool_calls`, token totals, `session_id`, `finish_reason` | Run complete. `finish_reason` is the round's overall outcome — the final turn's upstream finish reason, or `token_budget` / `wall_clock` / `max_turns` when a round-level bound (`--max-total-tokens` / `--max-wall-clock` / `--max-turns`) stopped the loop (planned stop: no `error` line, exit 0), or `canceled` when Ctrl-C or SIGTERM cut the run short (exit 130) |
| `compact` | `trigger`, `prompt_tokens`, `completion_tokens`, `session_id`, `snapshot_id` | Auto-compaction ran, mid-run or at process end (`auto_compact` crossed). After a mid-run one, `agent_end` counts `turns` and `tool_calls` from the compaction on. `session_id` names the forked **child** the conversation continues on; `snapshot_id` holds the full pre-compact history. Additive — the stream's outcome is still `agent_end` |
| `model_migrated` | `model`, `from_model`, `reason` | The provider retired the requested model and the run moved to its replacement |
| `error` | `error` | Fatal error |
| `approval_request` / `approval_cancel` | `req_id`, `kind`, `summary`, `command`, `diff` | `--approval-stdin` only |

**Empty completions are a machine-checkable signal, not prose.** When the upstream burns its whole completion budget without producing content (e.g. reasoning-only, reproducible with a small `--max-tokens`), seek self-heals: it books an in-band placeholder marker as the assistant text and keeps the run alive. That marker (`[empty: …]`) also rides the stream as an ordinary `text_delta`, so a consumer that just concatenates deltas would report it as the answer. Branch on `turn_end.finish_reason` instead:

- normally the upstream finish reason (`stop`, `tool_calls`, `length`, `refusal`, …);
- **`empty_response`** — the turn produced no content; any `text_delta` on that turn is the placeholder marker, not an answer.

`finish_reason` is optional (`omitempty`): on lines that carry no classification the key is absent, so existing parsers are unaffected.

```bash
seek -p '…' --json | jq -c 'select(.type=="turn_end" and .finish_reason=="empty_response")'
```

### Subcommands

```bash
seek goal run "<condition>"       # Unattended multi-turn task
seek autopilot run "<goal>"        # Multi-agent parallel orchestration
seek judge --rubric <file>         # Judge a JSONL batch against a caller-owned rubric (exit 0/1/2/3)
seek serve                         # Remote control plane (--frontend=web ships)
seek acp                           # Agent Client Protocol server (Zed, …)
seek cron create ...               # Schedule a recurring job
seek cron list                     # List scheduled jobs
seek cron tick                     # Manually trigger due jobs
seek skill install <path|url>      # Install a skill
seek skill list                    # List installed skills
seek skill drafts                  # Review distilled skill drafts (list/preview/approve)
seek agents list                   # Typed-agent registry (project > user > config > builtin)
seek auth                          # Which lane has a credential, and from where (env / config / login)
seek auth opencode                 # Browser login for the OpenCode Go lane (--status / --logout / --org)
seek auth opendesign               # Paste/replace a key for any key lane (deepseek … opendesign, glm)
seek auth help                     # Its own help page: usage, key lanes, opencode flag surface
seek session export [id] [-o f]    # Render a transcript as markdown (source file untouched)
seek checkpoint list               # List git checkpoints
seek checkpoint restore <turn>     # Restore working tree
seek undo                          # Undo last file write/edit (CLI)
seek redo                          # Redo last undone change (CLI)
seek memory list                   # List project memory entries
seek memory search <query>         # Search memory entries
seek hooks list                    # Merged user+project hooks, avg durations, active [deny] rules
seek hooks trust [--reset[=<path>]] # Manage project hooks.toml trust store (sha256)
seek ui-trace                      # Folded summary of local interaction trace (~/.seek/ui-trace.jsonl)
seek ui-trace --rows --since 24h   # Raw rows (newest first) from the last day
seek keys list                     # Show active keybindings
seek worktree gc                   # Garbage-collect stale worktrees
seek task run "<command>"          # Start a task that outlives this seek process
seek ps                            # List task processes (alias: seek task ps)
seek attach <id>                   # Follow a task's output until it ends
seek kill <id>                     # SIGTERM a task's process group, then SIGKILL
```

### `seek judge` — batch judging for program consumers

`seek judge` judges a JSONL batch against a rubric **you** own, and is the only verb lane that forks nothing: no agent runtime, no session store, no tool registry, no MCP load. That is deliberate — a judge run must not depend on `~/.seek` being warm.

```bash
seek judge --rubric rubric.md --in rows.jsonl --out verdicts.jsonl --parallel 8
seek judge --rubric rubric.md --max-cost 2.50 < rows.jsonl > verdicts.jsonl
seek judge help                     # the full contract
```

- **`--rubric` is required**; its sha256 is echoed in the trailing `_meta` line so a consumer can prove which rubric produced a file.
- **Input** is one `{"id","text","meta"}` per line; **output** is a row per input line in input order, then `_meta`. `--in` / `--out` default to `-` (stdin / stdout) and input is read line by line, never buffered whole.
- **`--parallel N`** bounds entries in flight (default 4, max 16). Output rows keep INPUT order (the ordered emitter is the only writer — pinned by a `-race` test), but the caller contract is still `id`: join on `id`, not on position.
- **Exit codes** are the machine contract: `0` every entry judged · `1` the file is complete but at least one row carries `"error"` · `2` usage/configuration error (fix the command, do not retry) · `3` `--max-cost` reached (the output file is still complete — collect it and resume next batch).
- **`--max-cost <USD>`** stops dispatching new entries once accumulated cost reaches the cap; in-flight entries finish. `<=0` or non-numeric is a usage error, never a silent "no cap".
- **Zero state**: a run writes no file under `~/.seek` at all (no session, no memory, no stats) — the seam this lane shares with nothing else, pinned by an e2e test against a seeded home.
- **`--isolated`** is accepted and is a **no-op by construction**: the judge lane never loads skills, MCP servers, project AGENTS.md or memory in the first place, so its request bytes are already identical on every machine. Pass it to declare the guarantee (PRD §4 D2); it changes nothing on the wire.
- The lane owns its own FlagSet and rejects leftovers, so `seek judge positional --rubric x` exits 2 instead of silently swallowing the flag.

---

## 4. 环境变量 / Environment Variables

| Variable | Purpose |
|----------|---------|
| `DEEPSEEK_API_KEY` | DeepSeek API key |
| `ANTHROPIC_API_KEY` | Anthropic API key |
| `OPENAI_API_KEY` | OpenAI API key |
| `GEMINI_API_KEY` | Gemini API key |
| `GLM_API_KEY` | Zhipu bigmodel.cn API key (glm provider) |
| `GLM_BASE_URL` | GLM endpoint override — Coding Plan subscriptions must use `https://open.bigmodel.cn/api/coding/paas/v4/chat/completions` (see [guide-config.md](guide-config.md) §3) |
| `OPENCODE_API_KEY` | OpenCode Go subscription lane (opencode provider); a `seek auth opencode` login also works and a key always wins |
| `OPENCODE_BASE_URL` | opencode endpoint override (env · config `providers.opencode.base_url` > `--base-url`) |
| `OPENDESIGN_API_KEY` | OpenDesign Cloud subscription lane (opendesign provider) |
| `OPENDESIGN_BASE_URL` | opendesign endpoint override (same precedence shape) |
| `SEEK_MEMORY_BASE_URL` / `SEEK_MEMORY_MODEL` | Background memory lane (dream / distill / skill-distill) endpoint + model; default is the OpenDesign gateway with `deepseek-v4.1-flash-eco`. See [guide-config.md](guide-config.md) §3「后台记忆车道」 |
| `SEEK_GUIDANCE=0` | Opt out of turn-boundary guidance hints (retry-loop / failure-run). On by default |
| `SEEK_AUTOPILOT_ALLOW_METERED` | Approver name that unlocks metered-key usage for cron-fired autopilot; unset = refuse (unattended runs ride subscription lanes) |
| `SEEK_ACP_*` | ACP lane knobs (`SEEK_ACP_YOLO` / `SEEK_ACP_PROVIDER` / `SEEK_ACP_MODEL` / `SEEK_ACP_EFFORT` / `SEEK_ACP_CONTEXT` / `SEEK_ACP_PERMISSION_TIMEOUT` / `SEEK_ACP_ASK_TIMEOUT` / `SEEK_ACP_MAX_TURNS` / `SEEK_ACP_CTX_ALERT` / `SEEK_ACP_LOG`) — see [guide-zed.md](guide-zed.md) §5 |
| `SEEK_REMOTE_GUARD` | One-launch override of the no-remote guard's per-lane switches: `<lane>=<on\|off>`, comma-separated (e.g. `acp=on,autopilot=off`). Beats `remote_guard.lanes` in config.json; see [guide-config.md](guide-config.md)「No-remote 守卫」 |
| `SEEK_HOME` | Override `~/.seek/` location |
| `SEEK_WEBFETCH_ALLOW_HTTP=1` | Allow http:// URLs in webfetch (dev only) |
| `SEEK_LLM_TRACE=1` | One stderr line per stream retry, on every lane (openai/opencode/glm/opendesign/compatible + first-tier deepseek). Silent recovery is undebuggable otherwise; off by default so the wire stays byte-identical. The ladder's shape is in [guide-architecture.md](guide-architecture.md) §5 |
