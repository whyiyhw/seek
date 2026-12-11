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

## Debugging

Run seek with a prompt to see what loaded:

```
seek -p "list available tools"
```

MCP load errors appear on stderr before the first output line.
