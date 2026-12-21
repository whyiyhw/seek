<p align="center">
  <img src="examples/hero.svg" alt="seek — a local agent platform: one binary, every surface, self-distilling, multiple cost lanes" width="820">
</p>

<p align="center">
  <strong>Not an agent demo — a local agent platform: drive it from a terminal, browser, IDE, or a headless fleet; it distills its own sessions into skills; it routes work across multiple cost lanes.</strong>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/license-MIT-f5a623?style=flat-square" alt="MIT">
  <img src="https://img.shields.io/badge/CI-race--tested-2ea043?style=flat-square&logo=github&logoColor=white" alt="CI">
  <img src="https://img.shields.io/badge/release-v0.18.0-f5a623?style=flat-square" alt="release">
  <img src="https://img.shields.io/badge/platforms-macOS%20%C2%B7%20Linux%20%C2%B7%20Windows-2b2b32?style=flat-square" alt="Platforms">
  &nbsp;·&nbsp; <a href="README.zh.md">中文</a>
</p>

The whole platform is one **static Go binary** — a **~6 MB download**, **no daemon, no telemetry, no Python/Node runtime, no seek-operated backend** — and as of v0.11 it stands on three axes:

- **Every surface.** Native terminal TUI · browser chat (`seek serve --frontend=web` — embedded page, SSE streaming, token auth) · IDE (`seek acp` for Zed and other ACP clients, `seek -rpc` JSON-RPC 2.0) · headless lanes: unattended ACP where the dispatcher's `cwd` anchors every tool and `SEEK_ACP_YOLO=1` auto-approves local actions (remote mutations are lane-configurable: ACP allows by default, goal/autopilot still block — see the config guide) — seek itself runs as a dispatch lane under an ACP fleet manager (paseo).
- **Self-distilling skills.** `/distill` turns a finished session into a reviewable SKILL.md draft — `--dry-run` previews it, drafts sit in a directory no session loads, and installing one stays an explicit human action. Next month's agent carries this month's lessons.
- **Cost lanes.** Bring your own key: **DeepSeek-first** per-token (measured 95–97% prefix-cache hits) · **GLM** on its own pricing card (**Coding Plan** subscribers must point `providers.glm.base_url` at the `/api/coding/paas/v4` endpoint — Zhipu bills by URL, not by key, so the default `/api/paas/v4` charges the recharge balance; [guide](docs/guide-config.md)) · **OpenCode Go** — a flat $10/month subscription (request-window quotas over an open-weight pool; seek self-identifies with its own `User-Agent` + per-session `x-opencode-session`) · **OpenDesign Cloud** — a subscription allowance ($120/month on the Go tier, with 7-day and 5-hour windows; DeepSeek V4.1 Flash deducts at 0.5×) · OpenAI / Anthropic / Gemini and any OpenAI-compatible endpoint (KIMI, …) as the fallback lane — and sub-agents can ride a cheaper lane than their parent.

> **30-second version** — It's Claude Code / aider territory, but **DeepSeek-first**: the autonomous run that audited and fixed *these very docs* (33 files, 212 tool calls) cost **$0.17** at a **97.7% prefix-cache hit**. One binary, your own key, nothing phones home. Scroll down to watch that exact run ↓

---

## Why seek is different

The three behaviors that carry the platform, each backed by shipping code:

- **🧭 Plans before it acts** — `/plan` gates work behind `analyze → propose → you approve → execute`. Read-only until you approve a step-by-step task list; push back mid-run and it re-plans *without redoing finished work*. State rebuilds from the transcript, so `seek -resume` resumes the plan exactly where it left off.
- **👥 Spawns a team of sub-agents** — fans a task out to sub-agents that run **in parallel, each isolated in its own git worktree** so they never collide. Permissions narrow monotonically; cost aggregates to the parent's status bar. Watch live with `/agents` · `/worktrees`. → [guide](docs/guide-subagent.md)
- **🌙 Ships while you sleep** — **zero-daemon** scheduling on your OS (launchd / systemd / Task Scheduler). `seek cron` (one-shot `--max-runs 1` jobs included), or a CI trigger file runs unattended, commits, and **pushes the result to your phone** (ntfy / Slack / Discord / any URL). → [guide](docs/guide-cron.md)

---

## See it run — these docs were audited by seek itself

We handed seek one goal — *"audit the codebase docs for accuracy, fix them, and weave our pitfalls log into the book"* — and walked away. It decomposed the job itself, **fanned explorer sub-agents out over the codebase**, edited **33 files across all 24 book chapters**, and stopped only when a cheap judge confirmed the goal was met: **120 turns · 212 tool calls · clean build · 97.7% cache hit · $0.17.** Real run, unedited (just sped up), recorded on a v0.8 build — the `/goal` loop, sub-agent fan-out, and judge verdict are the same mechanics shipping today:

**1 · Decomposes the goal, then dispatches explorer sub-agents**
<p align="center"><img src="examples/demo-plan-agents.gif" alt="seek maps the repo structure, then dispatches an explorer sub-agent" width="820"></p>

**2 · Works autonomously across the codebase**
<p align="center"><img src="examples/demo-edit.gif" alt="seek edits doc comments and weaves pitfalls into book chapters" width="820"></p>

**3 · …until a cheap judge says the goal is met**
<p align="center"><img src="examples/demo-goalmet.gif" alt="goal judge: met after 3 passes — 120 turns, 212 tools, clean build, $0.17" width="820"></p>

All 33 file edits came from that single **$0.17** run. The recording recipe is [`examples/demo-fullrun.tape`](examples/demo-fullrun.tape).

---

## Install

```bash
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
ARCH=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
VER=$(curl -fsSL https://api.github.com/repos/whyiyhw/seek/releases/latest | sed -nE 's/.*"tag_name":[[:space:]]*"v([^"]+)".*/\1/p')
curl -fsSL "https://github.com/whyiyhw/seek/releases/download/v${VER}/seek_${VER}_${OS}_${ARCH}.tar.gz" \
  | sudo tar -xz -C /usr/local/bin seek
seek
```

First launch walks you through picking a provider + saving a key — that's it. **Windows**: [`docs/guide-windows.md`](docs/guide-windows.md). **Upgrade**: `seek -upgrade` (sha256-verified, atomic) or `/upgrade` in the TUI.

```bash
seek                                    # interactive TUI
seek -p "what does internal/agent do?"  # one-shot, pipeline-friendly
seek goal run "all tests in ./auth pass" # autonomous: work until the goal is met
```

---

## An order of magnitude cheaper

DeepSeek pricing (from [`internal/pricing/pricing.go`](internal/pricing/pricing.go)):

| Metric | DeepSeek V4.1-Flash | DeepSeek V4-Pro | Claude Sonnet 4 |
|---|---|---|---|
| Input (cache miss) | **$0.30** / $0.15¹ | **$1.32** / $0.66¹ | $3 / 1M |
| Input (cache hit) | **$0.006** / $0.003¹ | **$0.044** / $0.022¹ | $0.30 / 1M |
| Output | **$1.20** / $0.60¹ | **$3.96** / $1.98¹ | $15 / 1M |
| Off-peak² | **−50%** | **−50%** | — |

<sub>¹ Peak / off-peak rates (off-peak = half price) — V4.1-Flash rates effective 2026-09-10, V4-Pro unchanged; rate cards live in [`internal/pricing/pricing.go`](internal/pricing/pricing.go), and each model's verification date + source URL live in the [`verified-on ledger`](internal/pricing/ledger.go) — that is the file to check before trusting a number or bumping it. ² Peak hours are 01:00–04:00 and 06:00–10:00 UTC (09:00–12:00 / 14:00–18:00 Beijing); everything else is off-peak.</sub>

Measured **95–97% prefix-cache hit** — discipline, not luck: tool schemas are byte-stable `[]byte` constants, tool output is capped at write-time, and history is never rewritten before send. The status bar shows the live ratio + dollars saved.

---

## Features

| | |
|---|---|
| **Autopilot** | unattended end-to-end: decompose → parallel worktree fleet → commit → push. [📘](docs/guide-autopilot.md) |
| **`/goal`** | loop across turns until a cheap model judges a condition met — TUI / headless / cron. [📘](docs/guide-goal.md) |
| **OS sandbox** | seatbelt (macOS) / landlock (Linux) — kernel-level confinement, zero runtime deps. [📘](docs/guide-sandbox.md) |
| **ACP / Zed** | run seek as an editor agent via the Agent Client Protocol. [📘](docs/guide-zed.md) |
| **Remote control plane** | `seek serve` — one resident process; drive seek from a browser (bundled web workbench, rebuilt on a dsh-shaped shell: 280px sidebar → 56px icon rail, 768px reading column, composer card, centred settings modal, approval cards with y/n/a) or any chat channel via the `Frontend` port. Loopback by default; `serve.web_addr` binds a tailnet IP (loopback + CGNAT 100.64.0.0/10 only — 0.0.0.0 refused), or `tailscale serve --tcp=8790` forwards the loopback. [📘](docs/guide-serve.md) |
| **Portable skills** | Anthropic Agent Skills format — any Claude Code skill installs unmodified; `/distill` drafts new skills from your own sessions. [📘](docs/guide-skills.md) |
| **Three-tier memory** | session · project (decay-score GC) · cross-project "soul" (`seek -dream`). [📘](docs/guide-memory.md) |
| **Checkpoints** | per-turn git snapshot + file-level `/undo` `/redo` `/restore`. [📘](docs/guide-checkpoint.md) |
| **Background jobs** | detach long builds/servers → `bg-N`; `monitor` polls / waits / kills. [📘](docs/guide-background.md) |
| **Native vision input** | paste or `@img.png` → image bytes sent natively to any vision-capable model, on every lane (DeepSeek, GLM, OpenAI-compatible, Anthropic, Gemini, OpenCode Go). [📘](docs/guide-vision.md) |
| **Document input** | `@report.pdf` → parsed server-side via the DeepSeek Files API (`@rich:` for layout), or carried natively as PDF on every second-tier lane; the local asset library keeps the only copy. [📘](docs/guide-files.md) |
| **Code review** | effort-graded diff review with `--fix` and `--comment`. [📘](docs/guide-code-review.md) |
| **Batch judging** | `seek judge --rubric f.md` — JSONL in/out, bounded concurrency, `--max-cost` hard stop, exit codes 0/1/2/3 for program consumers. [📘](docs/guide-commands.md) |
| **MCP client** | pass through any MCP server's tools. [📘](docs/guide-mcp.md) |
| **Web search** | opt-in `web_search` tool over the DeepSeek Search API (`"web_search": true` in `~/.seek/config.json`) — fresh docs without leaving the loop. |
| **Per-agent model routing** | the `agent` tool takes `provider` / `model` — explore on the cheap lane, write on the strong one. |
| **Push to phone** | cron / autopilot / long-turn completions → webhook. [📘](docs/guide-webhooks.md) |
| **Dual-axis permissions** | Preference (Deny / Ask / Yolo) × Workflow (None / Plan-analyze / Plan-execute). |

Plus shell hooks, a JSON-RPC 2.0 server mode, and DeepSeek extras (off-peak countdown, per-model cost tracking).

---

## Commands

```bash
seek                       # interactive TUI
seek -p '<prompt>'         # one-shot print mode (pipeline-friendly)
seek -resume <sid>         # resume a session (-continue for the most recent)
seek -rpc                  # JSON-RPC 2.0 server (IDE integration)
seek acp                   # Agent Client Protocol server (Zed, …)
seek serve                 # remote control plane; --frontend=web serves the browser chat UI

seek goal       run "<condition>"          # autonomous loop until met
seek skill      install / list / stats / uninstall / update
seek memory     list / show / search / archive
seek cron       create / list / run / delete / tick   # --autopilot / --goal
seek worktree   list / gc
seek session    export <sid>               # transcript → markdown (-o <file> to save)
seek checkpoint list / clean               # + seek undo / seek redo
seek hooks      list / check / trust / audit
seek cua        status / setup / remove    # Computer Use via the dsh_cua MCP server
```

Every subcommand is also `/<name>` in the TUI. TUI-only: `/plan` `/goal` `/steer` `/agents` `/worktrees` `/distill` `/code-review`. Full list: `/help`.

**Interface language**: `/lang <en|zh>` switches the human-facing text (hints, notices, command feedback) and persists to `~/.seek/config.json`; `SEEK_LANG=zh seek` overrides per-launch; an unset config auto-detects from `LC_ALL`/`LANG`. Model-facing text and the status bar stay English by design — see [`docs/prd/feature-i18n.md`](docs/prd/feature-i18n.md).

---

## Built for real, not a weekend build

**~165k lines of Go** (~76k non-test) across **100 packages**, `-race` tested on macOS / Linux / Windows in CI. PRD-driven — [`docs/prd/`](docs/prd/) holds the v0–v7 design history; a [pitfalls log](docs/pitfalls.md) and a behavioral [eval harness](eval/) keep it honest. Zero external deps in the DeepSeek client; **stdlib-first** throughout. Current release: **v0.18.0**.

Docs: [`docs/`](docs/) · contributing: [`CONTRIBUTING.md`](CONTRIBUTING.md) / [`AGENTS.md`](AGENTS.md)

---

## Open source

[MIT](LICENSE). No region lock, no signup, no mandatory telemetry — builders anywhere are welcome. Inspired by [`earendil-works/pi`](https://github.com/earendil-works/pi) (MIT); attribution in [`NOTICE`](NOTICE).

---

## The author

Ask the author's **AI card** directly about his stack, projects, or collaboration: [ask.whyiyhw.com](https://ask.whyiyhw.com) · for programmatic access, its [Agent Card](https://ask.whyiyhw.com/.well-known/agent-card.json) is A2A-compatible. Blog: [blog.whyiyhw.com](https://blog.whyiyhw.com).
