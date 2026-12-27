### Paseo's http MCP server 406s a JSON-only Accept and answers every request as SSE — and seek never even tried, because it skipped http entries
- **Saw**: all 93 logged `session/new`s carried an http `paseo` server entry; stdio-only `pkg/mcp` skipped it, so no Paseo tools. A JSON-only client 406s on Accept, and can't parse the `200 text/event-stream` reply even to `initialize`.
- **Why**: `createMcpHandler(…, {legacy:"stateless"})` (`@modelcontextprotocol/server` 2.4): per-POST transport, `enableJsonResponse=false` — Accept needs BOTH types, replies are SSE, no session id, GET/DELETE 405. Paseo drops the entry only on `mcpCapabilities.http === false`.
- **Fix**: stdlib `pkg/mcp/http.go`: both Accept types, JSON or SSE, echo any session id, `MCP-Protocol-Version` after initialize, no redirects (bearer stays on origin); ACP advertises `mcpCapabilities.http` (c_fiy3hm).
- **Lesson**: Streamable HTTP: send `Accept: application/json, text/event-stream`, handle both framings, session id and GET stream optional; read the server's dist first.
- **Refs**: Paseo `@getpaseo/server` `dist/…/bootstrap.js` + `runtime-mcp-config.js`; `cmd/seek/acp_mcp_http_test.go`; `docs/guide-zed.md` §5.5
