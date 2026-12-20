# MCP Server Configuration

seek can connect to external tools via the [Model Context Protocol](https://modelcontextprotocol.io/) (MCP). Each MCP server you configure is started as a subprocess (or reached over HTTP) and its tools are merged into seek's tool set.

## Config file location

| Platform | Path |
|---|---|
| Linux / macOS | `~/.seek/mcp.json` |
| Windows | `~/.seek/mcp.json`（即 `C:\Users\<user>\.seek\mcp.json`）|

The format is compatible with Claude Code and Cursor, so you can reuse an existing `mcp.json` unchanged.

## Format

```json
{
  "mcpServers": {
    "server-name": {
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "/tmp"],
      "env": {
        "MY_VAR": "value"
      }
    }
  }
}
```

- **`command`** — the executable to launch.
- **`args`** — command-line arguments (optional).
- **`env`** — extra environment variables passed to the subprocess (optional).

Remote servers use Claude Code's Streamable HTTP shape instead of `command` (a `url` with no `type` is read the same way, as Cursor writes it):

```json
{ "mcpServers": { "web": { "type": "http", "url": "https://host/mcp", "headers": { "Authorization": "Bearer …" } } } }
```

- **`url`** — the MCP endpoint, used verbatim. **`headers`** — sent on every request; values are literal (no `${VAR}` expansion) and never logged.
- `"type": "sse"` (the deprecated HTTP+SSE transport) is not supported and is skipped with a stderr note.

Optional seek-specific fields:

- **`guard`** (bool, default false) — put this server's tool calls through seek's permission gate (`permission.KindMCP`). A tool whose MCP annotations declare `readOnlyHint: true` is treated as read-only (no prompt; allowed in plan-analyze); every other tool asks in Ask mode, is denied under `--deny` / plan-analyze, and is allowed under `--yolo`. Servers without `guard` keep the historical ungated behaviour, so existing rosters are unchanged.
- **`hint`** (string) — replaces seek's built-in guidance for this server in the system-prompt MCP section (see [Prompt integration](#prompt-integration)).

## Result size and repeat guard

One MCP tool result is bounded to 32 KiB. A longer text result keeps the head (first 8 KiB) and the tail, with an elision marker between them naming how much was cut and suggesting a narrower call — so the model still sees the end of a list or the tail of a log. The clamp is applied when the result is written into the transcript (never to a message already sent), and every MCP server goes through it, including client-declared ones under `seek acp`.

MCP tools also carry the session repeat-call guard: when the same tool is called with identical arguments three times (then five, then eight) the result gains a `[repeat-guard]` nudge — the same decorator the built-in tools use. Error results get the nudge too.

## Images from MCP tools

MCP `image` content blocks (base64 `data` + `mimeType`) returned by a tool are passed through the same read-vision pipeline as `read` on an image file: the image is fitted (long edge 1568 px, ≤ 2 MiB), stored as an asset, and attached to the model on the next user message with an `[image: mcp:<server>/<tool> — from <tool> <callID>, …]` marker. Non-vision models get an `[image not attached: …]` status line instead. Text-only results are byte-identical to before. The read-vision session budget applies (20 images / 32 MiB; `/compact` re-folds it).

## Name collisions

MCP tools register as `<server>__<tool>` (e.g. `semble__search`), so they cannot collide with built-in tools or with each other. Servers load in server-name order, so the same `mcp.json` yields the same names on every start. `"prefix": false` on a server keeps its bare tool names where they are free; a taken name falls back to the prefixed form.

## Tool discovery

MCP tools are merged into seek's standard tool set at startup, listed alongside built-in tools when the agent decides which to call. Besides each tool's name and description, the agent gets a short MCP section in the system prompt (below).

> **Tip**: Give your MCP server tools descriptive names and descriptions so the agent can tell when to use them (e.g. `semble__search` vs `grep`).

## Prompt integration

When any server loads, seek appends an MCP section to the system prompt: one block per server, sorted by name and fixed for the session (subagents get the same bytes). Each block's guidance comes from, in order:

- the server's optional `"hint"` string in `mcp.json`, verbatim;
- seek's built-in copy for servers it knows — currently only `semble`, whose copy routes natural-language intent → `semble__search` and exact symbols/strings → `grep`;
- otherwise a plain listing: tool signatures plus the first sentence of a tool description.

Top-level `"mcp_prompt": false` keeps the tools but drops the section. There is no routing layer — the model picks tools from this guidance. A grep-result hint nudging toward MCP search (Phase 3) was evaluated and not adopted. Design and eval data: [`docs/prd/archive/feature-mcp-client.md`](./prd/archive/feature-mcp-client.md).

## Startup behaviour

seek connects to all configured servers at startup. A server that fails to start or initialize is reported on stderr but does not prevent seek from running — the remaining servers and all built-in tools are still available.

If you pass `--tools`, seek checks the listed names **before** starting any server and exits 2 without spawning anything when no configured server could possibly supply one (a typo, a built-in you misspelled). Names that only the server itself can confirm — anything under a configured server's `<server>__` prefix, or any bare name while a server is configured with `"prefix": false` — are still validated after the tools are listed.

## Example: filesystem server

```json
{
  "mcpServers": {
    "fs": {
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "/Users/you/projects"]
    }
  }
}
```

Once configured, the filesystem server's tools (e.g. `read_file`, `list_directory`) appear alongside seek's built-in tools.

## Example: Computer Use (dsh_cua)

DeepSeek Harness ships its Computer Use provider as an MCP stdio server (`dsh --profile cua-mcp`, three tools: `cua_get_api_reference`, `cua_run_code`, `cua_reset`). It needs the dsh CLI (`npm install -g @deepseek-ai/dsh`; Node `^24.22.3 || >=26.13.1`), and on macOS the Accessibility + Screen Recording permissions granted via `dsh web` (macOS 14+ / Windows 11 x64; WSL unsupported; keep the desktop unlocked).

The shortest path is the helper CLI:

```
seek cua setup     # write the guarded dsh_cua entry (dsh found in PATH; --dsh PATH overrides) and self-check
seek cua status    # read-only diagnosis: dsh, mcp.json entry, permissions, desktop lock (--json for scripts)
seek cua remove    # delete the dsh_cua entry again
```

`status` starts `dsh --profile cua-mcp` briefly, lists its tools, and prints `cua.getCapabilities()` — it reports exactly which of Accessibility / Screen Recording / desktop-lock / guard / DSH_CUA_CONSENT is missing and the next step. To write the entry by hand instead, use the absolute path from `which dsh`:

```json
{
  "mcpServers": {
    "dsh_cua": {
      "command": "/absolute/path/to/dsh",
      "args": ["--profile", "cua-mcp"],
      "env": { "DSH_CUA_CONSENT": "allow" },
      "guard": true,
      "hint": "Desktop computer use. Call cua_get_api_reference before the first cua_run_code of a conversation. cua_run_code runs TypeScript against the global cua object; screenshots it inspects come back as images."
    }
  }
}
```

Notes:

- `DSH_CUA_CONSENT=allow` is required because seek's MCP client does not implement MCP elicitation (dsh's default `elicit` refuses to prompt without it). The per-call approval seek would otherwise lose is provided by `"guard": true`: `cua_run_code` asks y/N in Ask mode and is denied in plan-analyze / `--deny`, while the `readOnlyHint` reference tool runs without prompting. `[a] always: mcp` grants the whole Kind for the session.
- Screenshots count against the read-vision session budget (20 images / 32 MiB) and are re-sent every turn; long GUI tasks need `/compact` or a fresh session. `imgfit` downscales long edges over 1568 px and the status line records `downscaled from WxH` — CUA programs receive coordinates in the screenshot's own pixel space, so verify coordinate-driven tasks if a screenshot was downscaled.
- The server starts with every seek session that loads `mcp.json` (its tools enter the prefix). Keep it out of `mcp.json` if you do not want CUA available globally.

### Writing `cua_run_code` programs

Measured against `dsh` 0.3.0-rc.2 (2026-12-14) — two shapes that look obvious and fail:

- **The program body is neither ESM nor CommonJS.** Top-level `await` works, and so does a **dynamic** import. A static `import { writeFile } from "node:fs/promises"` fails with `SyntaxError: 'import' and 'export' may appear only with 'sourceType: module'`, and `require` fails with `ReferenceError: require is not defined`. Use the dynamic form:

  ```js
  const fs = await import("node:fs/promises");
  await fs.writeFile("shot-notes.txt", "...");   // relative to the workspace below
  ```

  The workspace cwd is `$DSH_CUA_WORKSPACE`, default `~/.dsh/cua-mcp/workspace/`.

- **`cua.reset()` is not callable from the program.** The in-program `cua` object exposes only `findApps`, `getApp`, `getCapabilities`, `getState`, `listApps`; `cua.reset` is `undefined` and a call throws `TypeError: cua.reset is not a function`. Resetting the environment (variables, imports, app/window handles) is the **separate `cua_reset` tool** — one extra tool call that goes through the same `guard` prompt.

- The other half of that pair is `cua_get_api_reference`, which is `readOnlyHint: true` and therefore runs without an approval prompt. Its output is the authoritative signature list for the version actually installed — prefer it over prose when a call fails on an unknown member.

## Debugging

Run seek with a prompt to see what loaded:

```
seek -p "list available tools"
```

MCP load errors appear on stderr before the first output line.
