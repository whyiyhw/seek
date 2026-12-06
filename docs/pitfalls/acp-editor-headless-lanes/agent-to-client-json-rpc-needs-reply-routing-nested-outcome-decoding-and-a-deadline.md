### Agent→client JSON-RPC asks for three things the request direction never needed: reply routing, nested outcomes, a deadline
- **Saw**: adding `session/request_permission`: a client REPLY frame (`id` set, no `method`) hit dispatch's default and got `-32601 "method not handled"`; v1's response is nested `{"outcome":{"outcome":"selected","optionId":…}}` vs the docs page's bare `{"outcome":"allow_once"}`; an alive-but-silent client hangs forever.
- **Why**: the read loop had only seen requests (every frame dispatched by method); JSON-RPC gives a server no deadline.
- **Fix**: route `Method==""`+`ID!=nil` → waiter map; decoder accepts both nested v1 and legacy bare string; every `Call` carries a deadline (600s default, `SEEK_ACP_PERMISSION_TIMEOUT`); read-loop exit resolves waiters (disconnect ⇒ deny). c_7xsfsa.
- **Lesson**: with both directions on one decoder, route on frame SHAPE before method dispatch; trust the bundled SDK's schema over the docs page.
- **Refs**: `internal/acp/server.go` (frame routing + `Call`), `internal/acp/permission.go` (outcome decode), `scripts/acp-smoke-test.sh` §3b, sibling `acp-configoptions-the-dropdown-exists-only-if-session-new-returns-it…`
