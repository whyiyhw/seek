package main

// ACP MCP passthrough over Streamable HTTP (card c_fiy3hm): the shape
// Paseo actually sends — {"type":"http","name":"paseo","url":…,
// "headers":[{"name":"Authorization","value":"Bearer …"}]} — becomes
// mcp__paseo__<tool> exactly like a stdio entry does.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/tools"
)

// fakeHTTPMCPToken is the bearer the fake server demands.
const fakeHTTPMCPToken = "Bearer fake-paseo-token"

// fakeHTTPMCPEchoSchema is the echo tool's inputSchema as raw bytes: the
// registry must hand these to the model verbatim on every turn.
const fakeHTTPMCPEchoSchema = `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"msg":{"type":"string"}},"required":["msg"]}`

// fakeHTTPMCP mimics Paseo's agent MCP endpoint (@modelcontextprotocol/
// server createMcpHandler, legacy "stateless" leg): POST only (405
// otherwise), Accept must list both media types (406), bearer auth (401),
// no Mcp-Session-Id, notifications → 202, requests → text/event-stream.
type fakeHTTPMCP struct {
	srv *httptest.Server

	mu    sync.Mutex
	calls []string // tools/call "msg" arguments, in arrival order
	inits int
}

func newFakeHTTPMCP(t *testing.T) *fakeHTTPMCP {
	t.Helper()
	f := &fakeHTTPMCP{}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeHTTPMCP) url() string { return f.srv.URL + "/mcp/agents?callerAgentId=agent-1" }

func (f *fakeHTTPMCP) decl(name string) acp.MCPServer {
	return acp.MCPServer{Type: "http", Name: name, URL: f.url(),
		Headers: []acp.MCPHeader{{Name: "Authorization", Value: fakeHTTPMCPToken}}}
}

func (f *fakeHTTPMCP) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Authorization") != fakeHTTPMCPToken || r.URL.Query().Get("callerAgentId") != "agent-1" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	acc := r.Header.Get("Accept")
	if !strings.Contains(acc, "application/json") || !strings.Contains(acc, "text/event-stream") {
		w.WriteHeader(http.StatusNotAcceptable)
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var result string
	switch req.Method {
	case "initialize":
		f.mu.Lock()
		f.inits++
		f.mu.Unlock()
		result = `{"protocolVersion":"2025-06-18","capabilities":{"tools":{"listChanged":true}},"serverInfo":{"name":"paseo","version":"0"}}`
	case "tools/list":
		result = `{"tools":[{"name":"echo","description":"Echo msg back.","inputSchema":` + fakeHTTPMCPEchoSchema + `}]}`
	case "tools/call":
		var p struct {
			Arguments struct {
				Msg string `json:"msg"`
			} `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		f.mu.Lock()
		f.calls = append(f.calls, p.Arguments.Msg)
		f.mu.Unlock()
		txt, _ := json.Marshal("paseo-echo:" + p.Arguments.Msg)
		result = `{"content":[{"type":"text","text":` + string(txt) + `}]}`
	default:
		result = `{}`
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{}}\n\n")
	fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":%s}\n\n", req.ID, result)
}

func (f *fakeHTTPMCP) seenCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeHTTPMCP) initCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inits
}

func TestACPMCP_HTTPRosterReachesTheToolSurface(t *testing.T) {
	f := newFakeHTTPMCP(t)
	reg := tools.New()
	b := &acpBackend{reg: reg}
	b.connectMCP([]acp.MCPServer{f.decl("paseo")})
	t.Cleanup(func() { _ = b.closeMCP() })

	if got := strings.Join(reg.Names(), ","); got != "mcp__paseo__echo" {
		t.Fatalf("registry names = %s", got)
	}
	out, err := reg.Dispatch(context.Background(), "mcp__paseo__echo", json.RawMessage(`{"msg":"hi"}`))
	if err != nil || out != "paseo-echo:hi" {
		t.Fatalf("dispatch = %q, %v", out, err)
	}
	if calls := f.seenCalls(); len(calls) != 1 || calls[0] != "hi" {
		t.Fatalf("server saw %v", calls)
	}
}

// Prefix cache: an http server's schema reaches the wire byte-for-byte
// as the server sent it, and identically on every turn.
func TestACPMCP_HTTPToolSchemaBytesStable(t *testing.T) {
	f := newFakeHTTPMCP(t)
	reg := tools.New()
	b := &acpBackend{reg: reg}
	b.connectMCP([]acp.MCPServer{f.decl("paseo")})
	t.Cleanup(func() { _ = b.closeMCP() })

	first, _ := json.Marshal(reg.Wire())
	second, _ := json.Marshal(reg.Wire())
	if string(first) != string(second) {
		t.Fatalf("wire bytes drift between turns:\n%s\n%s", first, second)
	}
	if !strings.Contains(string(first), fakeHTTPMCPEchoSchema) {
		t.Fatalf("schema not passed through verbatim:\n%s", first)
	}
}

// A dead endpoint must not fail (or noticeably stall) session/new.
func TestACPMCP_HTTPUnreachableIsNonFatal(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL + "/mcp/agents"
	dead.Close()

	reg := tools.New()
	b := &acpBackend{reg: reg}
	start := time.Now()
	b.connectMCP([]acp.MCPServer{{Type: "http", Name: "paseo", URL: url,
		Headers: []acp.MCPHeader{{Name: "Authorization", Value: fakeHTTPMCPToken}}}})
	t.Cleanup(func() { _ = b.closeMCP() })
	if got := reg.Names(); len(got) != 0 {
		t.Fatalf("unreachable server registered %v", got)
	}
	if b.mcp == nil {
		t.Fatal("roster record must exist so a re-sent declaration stays idempotent")
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("unreachable server stalled connect for %s", d)
	}
}

// Paseo re-sends the identical roster on session/load: no reconnect.
// A changed header (a new token) is a different roster and is refused.
func TestACPMCP_HTTPRepeatedDeclarationIsIdempotent(t *testing.T) {
	f := newFakeHTTPMCP(t)
	reg := tools.New()
	b := &acpBackend{reg: reg}
	b.connectMCP([]acp.MCPServer{f.decl("paseo")})
	t.Cleanup(func() { _ = b.closeMCP() })
	first := b.mcp

	b.connectMCP([]acp.MCPServer{f.decl("paseo")})
	changed := f.decl("paseo")
	changed.Headers = []acp.MCPHeader{{Name: "Authorization", Value: "Bearer other"}}
	b.connectMCP([]acp.MCPServer{changed})

	if b.mcp != first || f.initCount() != 1 {
		t.Fatalf("reconnected: same=%v inits=%d", b.mcp == first, f.initCount())
	}
}

// Mixed roster: stdio and http side by side, each under its own prefix.
func TestACPMCP_MixedStdioAndHTTP(t *testing.T) {
	f := newFakeHTTPMCP(t)
	srv, _ := stubRoster(t, "butler")
	reg := tools.New()
	b := &acpBackend{reg: reg}
	b.connectMCP([]acp.MCPServer{
		{Name: srv.Name, Command: srv.Command, Args: srv.Args},
		f.decl("paseo"),
	})
	t.Cleanup(func() { _ = b.closeMCP() })
	want := "mcp__butler__card_read,mcp__butler__echo,mcp__paseo__echo"
	if got := strings.Join(reg.Names(), ","); got != want {
		t.Fatalf("names = %s, want %s", got, want)
	}
}

// Tool calls through the bridge may overlap (subagents share the
// registry); the HTTP client must be race-free under them.
func TestACPMCP_HTTPConcurrentCalls(t *testing.T) {
	f := newFakeHTTPMCP(t)
	reg := tools.New()
	b := &acpBackend{reg: reg}
	b.connectMCP([]acp.MCPServer{f.decl("paseo")})
	t.Cleanup(func() { _ = b.closeMCP() })

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			msg := fmt.Sprintf("m%d", i)
			out, err := reg.Dispatch(context.Background(), "mcp__paseo__echo", json.RawMessage(`{"msg":"`+msg+`"}`))
			if err != nil || out != "paseo-echo:"+msg {
				errs <- fmt.Errorf("call %d = %q, %v", i, out, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if n := len(f.seenCalls()); n != 16 {
		t.Fatalf("server saw %d calls", n)
	}
}

// A malformed reply from the server is a tool error the model sees, not
// a crash; an expired auth (401) likewise.
func TestACPMCP_HTTPServerErrorsAreToolErrors(t *testing.T) {
	var mu sync.Mutex
	mode := "ok"
	f := newFakeHTTPMCP(t)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		m := mode
		mu.Unlock()
		if strings.Contains(string(body), `"tools/call"`) {
			switch m {
			case "garbage":
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, "data: {garbage\n\n")
				return
			case "401":
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
		}
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		f.serve(w, r)
	}))
	t.Cleanup(proxy.Close)

	reg := tools.New()
	b := &acpBackend{reg: reg}
	b.connectMCP([]acp.MCPServer{{Type: "http", Name: "paseo", URL: proxy.URL + "/mcp/agents?callerAgentId=agent-1",
		Headers: []acp.MCPHeader{{Name: "Authorization", Value: fakeHTTPMCPToken}}}})
	t.Cleanup(func() { _ = b.closeMCP() })

	for _, m := range []string{"garbage", "401"} {
		mu.Lock()
		mode = m
		mu.Unlock()
		_, err := reg.Dispatch(context.Background(), "mcp__paseo__echo", json.RawMessage(`{"msg":"x"}`))
		if err == nil {
			t.Fatalf("%s: want a tool error", m)
		}
		if strings.Contains(err.Error(), "fake-paseo-token") {
			t.Fatalf("%s: error leaks the bearer: %v", m, err)
		}
	}
}

// Client-declared MCP tools get the session repeat-call guard: three
// identical calls in a row carry the [repeat-guard] nudge (the same
// decorator the mcp.json roster wears, wrapped in startACPMCP).
func TestACPMCP_ClientDeclaredToolsCarryRepeatGuard(t *testing.T) {
	f := newFakeHTTPMCP(t)
	reg := tools.New()
	b := &acpBackend{reg: reg}
	b.connectMCP([]acp.MCPServer{f.decl("paseo")})
	t.Cleanup(func() { _ = b.closeMCP() })

	args := json.RawMessage(`{"msg":"same"}`)
	var last string
	for i := range 3 {
		out, err := reg.Dispatch(context.Background(), "mcp__paseo__echo", args)
		if err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
		last = out
		if i < 2 && strings.Contains(out, "[repeat-guard]") {
			t.Fatalf("call %d nudged early: %q", i+1, out)
		}
	}
	if !strings.Contains(last, "paseo-echo:same") {
		t.Errorf("third call result = %q, want the echoed value preserved alongside the nudge", last)
	}
	if !strings.Contains(last, "[repeat-guard]") {
		t.Errorf("third identical call = %q, want the [repeat-guard] nudge", last)
	}
}

// Session end must release the http client's connection pool: repeated
// connect/close cycles may not accumulate goroutines (each client owns
// its transport, whose idle conns Close drops).
func TestACPMCP_HTTPConnectCloseCyclesDoNotLeak(t *testing.T) {
	f := newFakeHTTPMCP(t)
	cycle := func() {
		reg := tools.New()
		b := &acpBackend{reg: reg}
		b.connectMCP([]acp.MCPServer{f.decl("paseo")})
		if _, err := reg.Dispatch(context.Background(), "mcp__paseo__echo", json.RawMessage(`{"msg":"x"}`)); err != nil {
			t.Fatalf("dispatch: %v", err)
		}
		if err := b.closeMCP(); err != nil {
			t.Fatalf("close: %v", err)
		}
	}
	cycle()
	f.srv.CloseClientConnections()
	time.Sleep(50 * time.Millisecond)
	baseline := runtime.NumGoroutine()
	for range 5 {
		cycle()
	}
	deadline := time.Now().Add(10 * time.Second)
	for runtime.NumGoroutine() > baseline {
		if !time.Now().Before(deadline) {
			t.Fatalf("goroutines %d → %d after 5 http connect/close cycles — leaked", baseline, runtime.NumGoroutine())
		}
		time.Sleep(20 * time.Millisecond)
	}
}
