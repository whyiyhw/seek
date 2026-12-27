// ACP session/new mcpServers become live tools named mcp__<server>__<tool>.
// They live only as long as the transport: the client can hang up, so Close
// reaps the child processes.
package main

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/internal/tools/mcptool"
	"github.com/whyiyhw/seek/pkg/mcp"
)

// acpMCP is one connected passthrough roster.
type acpMCP struct {
	result  mcptool.LoadResult
	servers []acp.MCPTarget
	tools   []string // registered names, sorted, for logging only
	closed  bool
}

// Absent or empty declaration is a strict no-op. Connecting is synchronous and
// never changes the system prompt (prefix cache), so a stdio server that never
// answers initialize stalls the lane.
func (b *acpBackend) connectMCP(decl []acp.MCPServer) {
	if len(decl) == 0 {
		return
	}
	servers, skipped := acp.MCPTargets(decl)
	for _, s := range skipped {
		fmt.Fprintf(os.Stderr, "acp: mcp: skipped %s\n", s)
	}
	if len(servers) == 0 {
		return
	}
	if b.mcp != nil {
		// One process serves one roster: an identical re-send is a silent
		// no-op, a different one is refused because the registry cannot forget
		// the first roster's tools.
		if sameRoster(b.mcp.servers, servers) {
			return
		}
		fmt.Fprintf(os.Stderr, "acp: mcp: roster change ignored — this process already serves %d connected server(s) (one process = one session; restart seek acp for a new roster)\n", len(b.mcp.servers))
		return
	}
	// The tools array freezes on the session's first turn
	// (tools.Registry.Wire). A roster arriving after that point could register
	// tools the model is never offered — refuse it loudly rather than spawn
	// children nothing can call.
	if b.reg != nil && b.reg.Wired() {
		fmt.Fprintln(os.Stderr, "acp: mcp: roster ignored — this session's first turn already froze its tool list, so the declared servers could not reach the model (restart seek acp to get them)")
		return
	}
	guard := b.repeats
	if guard == nil {
		guard = tools.NewRepeatGuard()
	}
	// The children are bound to the transport's own lifecycle ctx: if the
	// process is signalled or the lane tears down without reaching the defer,
	// ctx cancellation still KILLS every child (exec.CommandContext), so
	// nothing keeps running against the project. Reaping (cmd.Wait) is still
	// Close's job — a cancelled child the process never waits for is a zombie
	// until seek exits, not a live orphan.
	b.mcp = startACPMCP(b.lifecycleCtx(), b.reg, servers, guard)
}

// lifecycleCtx is the ctx new MCP children are bound to: the ACP lane's
// run ctx when the backend was built by runACP, Background otherwise
// (tests). Never nil.
func (b *acpBackend) lifecycleCtx() context.Context {
	if b.runCtx != nil {
		return b.runCtx
	}
	return context.Background()
}

// closeMCP tears down the live roster (child processes included) and
// forgets it. Called on replacement and from runACP's deferred cleanup —
// the session-end half of acceptance ③.
func (b *acpBackend) closeMCP() error {
	if b.mcp == nil {
		return nil
	}
	err := b.mcp.Close()
	b.mcp = nil
	return err
}

// Errors never fail the session: a third-party server that will not start is a
// config problem, and session/new must still give the client a working
// conversation (same non-fatal posture as mcp.json's startup load).
func startACPMCP(ctx context.Context, reg *tools.Registry, roster []acp.MCPTarget, guard *tools.RepeatGuard) *acpMCP {
	m := &acpMCP{servers: roster}
	if reg == nil || len(roster) == 0 {
		return m
	}
	if guard == nil {
		guard = tools.NewRepeatGuard()
	}
	guardT := func(t tools.Tool) tools.Tool { return tools.WithRepeatGuard(t, guard) }
	cfg := make(map[string]mcptool.ServerConfig, len(roster))
	for _, s := range roster {
		if _, dup := cfg[s.Name]; dup {
			fmt.Fprintf(os.Stderr, "acp: mcp server %q declared twice — keeping the first\n", s.Name)
			continue
		}
		var headers []mcp.Header
		for _, h := range s.Headers {
			headers = append(headers, mcp.Header{Name: h.Name, Value: h.Value})
		}
		cfg[s.Name] = mcptool.ServerConfig{
			Command: s.Command,
			Args:    s.Args,
			Env:     s.Env,
			URL:     s.URL,
			Headers: headers,
			// The "mcp__<server>__" prefix keeps injected servers apart from
			// mcp.json's; ToolPrefix sanitises the name because a raw dot
			// would 400 the first request.
			NamePrefix: s.ToolPrefix(),
		}
	}

	existing := make(map[string]bool, len(reg.Names()))
	for _, n := range reg.Names() {
		existing[n] = true
	}

	m.result = mcptool.LoadServers(ctx, cfg, existing)
	for _, e := range m.result.Errors {
		fmt.Fprintf(os.Stderr, "acp: %v\n", e)
	}

	registered := 0
	for _, b := range m.result.Bridges {
		// A collision here would panic inside reg.Add (duplicate names are
		// programming errors there). Client-declared names are DATA, not
		// our own code, so a clash is a skipped tool plus a note instead.
		if reg.Lookup(b.Name()) != nil {
			fmt.Fprintf(os.Stderr, "acp: mcp tool %q skipped: name already registered\n", b.Name())
			continue
		}
		reg.Add(guardT(b))
		m.tools = append(m.tools, b.Name())
		registered++
	}
	sort.Strings(m.tools)
	if registered > 0 {
		// Names are logged, not just counted: they ARE the session's tool
		// surface, and the operator (or the lane smoke) needs to see the
		// form the model will call — "mcp__<server>__<tool>".
		fmt.Fprintf(os.Stderr, "acp: mcp: registered %d tool(s) from %d server(s): %s\n",
			registered, len(m.result.Clients), strings.Join(m.tools, " "))
	}
	return m
}

// Idempotent — runACP defers it, and an explicit close (a future session-end
// hook) must not double-reap.
func (m *acpMCP) Close() error {
	if m == nil || m.closed {
		return nil
	}
	m.closed = true
	if len(m.result.Clients) == 0 {
		return nil
	}
	err := m.result.Close()
	if err != nil {
		fmt.Fprintf(os.Stderr, "acp: mcp close: %v\n", err)
	}
	fmt.Fprintf(os.Stderr, "acp: mcp closed %d server(s)\n", len(m.result.Clients))
	return err
}

func sameRoster(a, b []acp.MCPTarget) bool {
	if len(a) != len(b) {
		return false
	}
	key := func(s acp.MCPTarget) string {
		k := s.Name + "\x00" + s.Command + "\x00" + strings.Join(s.Args, "\x00") + "\x00" + strings.Join(s.Env, "\x00") + "\x00" + s.URL
		for _, h := range s.Headers {
			k += "\x00" + h.Name + "=" + h.Value
		}
		return k
	}
	as := make([]string, len(a))
	bs := make([]string, len(b))
	for i := range a {
		as[i], bs[i] = key(a[i]), key(b[i])
	}
	sort.Strings(as)
	sort.Strings(bs)
	for i := range as {
		if as[i] != bs[i] {
			return false
		}
	}
	return true
}
