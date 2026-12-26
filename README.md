<p align="center">
  <img src="examples/hero.svg" alt="seek: a headless coding agent engine. One binary, driven over JSONL or ACP." width="820">
</p>

<p align="center">
  <strong>A headless coding agent engine. Start it from a script, a CI job, an editor or a dispatcher. It works in your repo and reports back in a stream your program can parse.</strong>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/license-MIT-f5a623?style=flat-square" alt="MIT">
  <img src="https://img.shields.io/badge/CI-race--tested-2ea043?style=flat-square&logo=github&logoColor=white" alt="CI">
  <img src="https://img.shields.io/badge/release-v0.18.0-f5a623?style=flat-square" alt="release">
  <img src="https://img.shields.io/badge/platforms-macOS%20%C2%B7%20Linux%20%C2%B7%20Windows-2b2b32?style=flat-square" alt="Platforms">
  &nbsp;·&nbsp; <a href="README.zh.md">中文</a>
</p>

seek is one static Go binary, about a 6 MB download. It starts when something calls it, does the job and exits. There is no daemon, no Python or Node runtime, no telemetry and no seek-operated backend. You bring your own model key; DeepSeek is the default and the best-tuned provider.

There are two ways to drive it:

| You have | Run | You get |
|---|---|---|
| A script, CI job or batch | `seek --json -p "<task>"` | One JSON event per line on stdout, plus an exit code |
| An editor or an agent dispatcher | `seek acp` | The [Agent Client Protocol](https://agentclientprotocol.com) over stdio |

---

## Quick start

```bash
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
ARCH=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
VER=$(curl -fsSL https://api.github.com/repos/whyiyhw/seek/releases/latest | sed -nE 's/.*"tag_name":[[:space:]]*"v([^"]+)".*/\1/p')
sudo mkdir -p /usr/local/bin
curl -fsSL "https://github.com/whyiyhw/seek/releases/download/v${VER}/seek_${VER}_${OS}_${ARCH}.tar.gz" \
  | sudo tar -xz -C /usr/local/bin seek

export DEEPSEEK_API_KEY=sk-...
cd your-project
seek --json -p "Find the flaky test in ./auth and explain why it fails"
```

That command can read the project and edit files in it. It can't run your tests or most other shell commands until you allow them ([permissions](#what-it-can-do-without-asking)).

In CI, set `VER` to a fixed version instead of looking up the latest. To save a key instead of exporting it, run `seek auth deepseek` once. Windows: [`docs/guide-windows.md`](docs/guide-windows.md). Upgrade: `seek --upgrade` (checksum-verified).

---

## Drive it from a script

`seek --json -p` writes events to stdout and diagnostics to stderr. Trimmed output:

```jsonl
{"type":"agent_start","model":"deepseek-flash"}
{"type":"tool_start","id":"call_1","name":"read","args":"{\"path\": \"auth/login_test.go\"}"}
{"type":"tool_end","id":"call_1","name":"read","result":"…","bytes":2114}
{"type":"text_delta","delta":"The test depends on…"}
{"type":"agent_end","prompt_tokens":…,"cache_hit_tokens":…,"finish_reason":"stop","turns":2,"session_id":"…"}
```

**Check two things when it exits.** The exit code is `0` when the run ended, `1` on an error and `2` for an unknown flag. Errors during the run also arrive as an `error` event; errors before it starts, such as a missing key, go to stderr only. Hitting a limit also exits `0`, so read `finish_reason` on the `agent_end` line as well: `stop` is a normal finish, while `max_turns`, `wall_clock` and `token_budget` mean a limit cut the run short.

Running tests needs shell access, so this example uses `--yolo`. That allows **any** command, access outside the project and `git push`. Run it in a disposable container or CI job, without credentials you wouldn't hand to a stranger's script.

```bash
seek --json --yolo --max-wall-clock 20m -p "Fix the failing tests in ./auth" > run.jsonl || exit 1
test "$(jq -r 'select(.type=="agent_end") | .finish_reason' run.jsonl)" = stop
```

| To do this | Use |
|---|---|
| Bound a run | `--max-turns` (default 200), `--max-wall-clock` (2h), `--max-total-tokens` (100M) |
| Continue an earlier run | `--resume <session_id>`. A run started with `--yolo` stays in `--yolo` when resumed |
| Keep local skills, MCP servers, `AGENTS.md` and memory out of the prompt | `--isolated` |
| Limit the tools | `--tools read,grep` |
| Approve actions from your own program | `--approval-stdin`: requests arrive as events, you answer on stdin |
| Send a long prompt | `seek --json < prompt.txt`. With `-p`, piped input is ignored |

Event types are a stable contract, listed in [`docs/guide-commands.md`](docs/guide-commands.md).

---

## Drive it from an editor or dispatcher

Any ACP client can launch `seek acp`. In [Zed](https://zed.dev), add this to `settings.json`, using the full path from `which seek`:

```json
{
  "agent_servers": {
    "seek": { "command": "/usr/local/bin/seek", "args": ["acp"], "env": { "DEEPSEEK_API_KEY": "sk-..." } }
  }
}
```

Apps started from the desktop don't see keys you exported in a terminal. If you saved the key with `seek auth deepseek`, leave `env` empty.

Agent dispatchers such as [Paseo](https://github.com/getpaseo/paseo) use the same command, arguments and environment. Start one process per project, in that project's directory.

| Area | What works |
|---|---|
| Sessions | Create, list, cancel, and load with full history replay. One process can hold several sessions and runs one turn at a time |
| Input | Text, images and embedded files. A message sent mid-turn steers the turn already running |
| Approvals | Risky actions go to the client as allow or reject, once or for the rest of the session. No answer within 10 minutes counts as a rejection |
| Controls | Plan mode (read-only until you approve the plan), model, reasoning effort, context size |
| Tools | MCP servers passed in by the client (stdio and HTTP). Shell commands run in the client's own terminal if it offers one |
| Ending a turn | Every turn reports why it stopped, so a dispatcher can tell a finished turn from one that hit a limit or failed |

`seek acp` takes no flags. Configure it through the environment:

| Variable | Effect |
|---|---|
| `SEEK_ACP_PROVIDER`, `SEEK_ACP_MODEL`, `SEEK_ACP_EFFORT` | Choose the provider, model and reasoning effort |
| `SEEK_ACP_MAX_TURNS` | Limit the number of steps in a turn |
| `SEEK_ACP_PERMISSION_TIMEOUT` | Seconds to wait for an approval before rejecting (default 600) |
| `SEEK_ACP_YOLO=1` | Never ask for approval. For unattended use on a machine you trust |
| `SEEK_ACP_ASK_TIMEOUT` | Seconds to wait when the model asks you a question (default 600). Set it low for unattended use: `SEEK_ACP_YOLO` doesn't skip questions |
| `SEEK_ACP_LOG` | Write the raw protocol traffic to a file for debugging |

Full guide: [`docs/guide-zed.md`](docs/guide-zed.md).

---

## What it can do without asking

seek can read and edit files inside the project (in plan mode, only read). Editing anything in a `.git` or `.hg` folder counts as outside the project. The rest depends on how you start it.

> **v0.18.0 and earlier are looser than the table below.** In those versions `grep` and `list_dir` read outside the project in every mode without asking, the `git` tool and the safe commands are filtered less strictly, edits in `.git` and `.hg` are allowed, and under `goal run` the push block doesn't cover sub-agents. All of this is fixed on `main` and will be in the next release.

| Started as | Shell commands | Files outside the project | `git push` |
|---|---|---|---|
| `seek -p` | Denied, except a short safe list such as `go vet` and `which` | Denied | Denied |
| `seek acp` | Asks the client, except for the same safe list | Asks the client | Asks the client |
| `seek -p --yolo`, or `seek acp` with `SEEK_ACP_YOLO=1` | Allowed | Reading and writing allowed | **Allowed** |
| `seek goal run`, `seek autopilot run` | Allowed | Reading and writing allowed | Refused, by text match |

A denied action doesn't end the run. The model is told why and carries on.

Before you leave it unattended:

- **These rules are guardrails, not a security boundary.** The file tools (`read`, `grep`, `list_dir`, `edit`, `write`) follow the table. The built-in `git` tool and the safe commands run without asking, are only filtered, and can reach outside the project and over the network. Don't count on `seek -p` or plan mode to contain a model that has been misled by hostile content. For code or prompts you don't trust, use a container with no secrets in it.
- **The sandbox is off by default, and it only covers shell writes.** Set `"sandbox": {"enabled": true}` in `~/.seek/config.json` and, in the modes that don't ask, the kernel confines writes by shell commands to the project and the system temp directory (Seatbelt on macOS, Landlock on Linux). seek can still read any file you can, use the network, and write outside the project with its own file tools. [Guide](docs/guide-sandbox.md)
- **Autopilot turns the sandbox on for its workers** on macOS and on Linux 5.13 or later. On macOS that also cuts off the network for their shell commands, so steps like `npm install` fail. On Windows there is no sandbox, so workers are separated only by their git worktrees.
- **The push block is a convenience, not a security boundary.** It matches the text of shell commands and nothing else, so it can be bypassed. If a push would do damage, don't give the process credentials that can push. [Configuration](docs/guide-config.md)

---

## Longer jobs

| Command | What it does |
|---|---|
| `seek goal run "<condition>"` | Keeps working until a model judges the condition met, or it hits a limit. DeepSeek only: `default_provider` in your config must not point to another provider. [Guide](docs/guide-goal.md) |
| `seek autopilot run "<goal>"` | Splits a goal into tasks, runs them in parallel git worktrees and commits locally. You review and push. [Guide](docs/guide-autopilot.md) |
| `seek cron create …` | Runs jobs on a schedule through launchd, systemd or Task Scheduler, after a one-time setup. [Guide](docs/guide-cron.md) |
| `seek judge --rubric <file>` | Scores a JSONL batch against your rubric, with a `--max-cost` stop. [Guide](docs/guide-commands.md) |

`goal run` and `autopilot run` exit `0` once they finish, **even if the goal was not met**. Check their output instead: `goal run` prints `goal met (…)` or `goal stopped (…)`, and `autopilot run` reports each task. `judge` does use its exit code: `0` every row judged, `1` some rows failed, `2` bad command, `3` cost limit reached.

---

## What it costs

An agent resends its whole history on every step, so most of the bill is repeated input. DeepSeek charges 30 to 50 times less for input it has already cached, but only if the bytes match exactly. seek is built around that: tool definitions never change during a session, tool output is trimmed when it is written, and history is not edited between steps unless you turn on auto-compaction. We measure 95–97% cache hits.

| DeepSeek, per 1M tokens | V4.1-Flash | V4-Pro |
|---|---|---|
| Input, not cached | $0.30 | $1.32 |
| Input, cached | $0.006 | $0.044 |
| Output | $1.20 | $3.96 |

<sub>Peak prices. Off-peak is half price: weekends, Chinese public holidays, and weekdays outside 01:00–04:00 and 06:00–10:00 UTC. Rates are in <a href="internal/pricing/pricing.go"><code>pricing.go</code></a>, with the date and source of each check in <a href="internal/pricing/ledger.go"><code>ledger.go</code></a>.</sub>

One real run: we asked seek to audit this repo's docs and fix them. It took 120 turns and 212 tool calls, edited 33 files and cost **$0.17** at a 97.7% cache hit rate. It was recorded on v0.8, using the interactive version of `goal`:

<p align="center"><img src="examples/demo-goalmet.gif" alt="Terminal recording: the goal is judged met after 120 turns and 212 tool calls, for $0.17" width="820"></p>

**Other providers:** OpenAI, Gemini, GLM, OpenCode Go, OpenDesign Cloud and, from the command line with `--base-url`, any OpenAI-compatible endpoint. Set the key and name the provider:

```bash
GLM_API_KEY=... seek --provider glm --json -p "..."
```

For ACP, set `SEEK_ACP_PROVIDER` instead. Provider names, keys and models are in the [configuration guide](docs/guide-config.md). Sub-agents can use a cheaper model than their parent. GLM Coding Plan subscribers need to [set a different base URL](docs/guide-config.md), or usage is billed to their prepaid balance.

---

## Also in the binary

The same engine sits behind two interfaces for people: a terminal UI (`seek`) and a browser UI (`seek serve --frontend=web`, [guide](docs/guide-serve.md)).

It also has [sub-agents](docs/guide-subagent.md), [skills](docs/guide-skills.md) in the Agent Skills format, [MCP](docs/guide-mcp.md), [hooks](docs/guide-hooks.md), [memory](docs/guide-memory.md), [checkpoints and undo](docs/guide-checkpoint.md), [background jobs](docs/guide-background.md), [image](docs/guide-vision.md) and [document](docs/guide-files.md) input, [code review](docs/guide-code-review.md) and [webhooks](docs/guide-webhooks.md). The main commands and flags are in [`docs/guide-commands.md`](docs/guide-commands.md).

---

## Current limits

- **Anthropic models can't use tools yet.** The provider is there, but a run stops with an error at the first tool call.
- **No SDK.** You integrate with the process, over JSONL or ACP.
- **ACP has no `session/close` yet.** Close the process's stdin to end its sessions.
- **One turn at a time per ACP process.** Start more processes to work in parallel.
- **No sandbox on Windows.** If you turn it on there, seek refuses to start rather than run without it.

---

## Project

CI runs the tests with the race detector on macOS, Linux and Windows. Behavior is checked by an [eval suite](eval/), and hard-won lessons go in the [pitfalls log](docs/pitfalls.md). Direction: [`docs/prd/vision.md`](docs/prd/vision.md). Contributing: [`CONTRIBUTING.md`](CONTRIBUTING.md) and [`AGENTS.md`](AGENTS.md).

[MIT](LICENSE) licensed. Inspired by [`earendil-works/pi`](https://github.com/earendil-works/pi) (MIT); attribution in [`NOTICE`](NOTICE).

**Author:** ask the [AI card](https://ask.whyiyhw.com) about the author's work or collaboration ([A2A agent card](https://ask.whyiyhw.com/.well-known/agent-card.json)), or read the [blog](https://blog.whyiyhw.com).
