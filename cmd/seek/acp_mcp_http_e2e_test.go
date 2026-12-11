package main

// Card c_fiy3hm end to end through the REAL binary: `seek acp` gets the
// roster Paseo sends — an http McpServer with a bearer header — and the
// model is offered mcp__paseo__echo; a tool call the fake model makes
// round-trips to the fake MCP server and its answer reaches the next
// model request. initialize must advertise mcpCapabilities.http (Paseo
// strips its http server from the roster when http === false), and an
// unreachable http server must not fail session/new.
//
// Sandbox-only: httptest backends + temp SEEK_HOME/HOME, no keys, no
// network.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// mcpToolBackend answers the first model request with one call to tool,
// later ones with "done.", and records every request body.
type mcpToolBackend struct {
	srv  *httptest.Server
	mu   sync.Mutex
	body []string
}

func newMCPToolBackend(t *testing.T, tool, args string) *mcpToolBackend {
	t.Helper()
	b := &mcpToolBackend{}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		b.mu.Lock()
		b.body = append(b.body, string(raw))
		n := len(b.body)
		b.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			chunk := fmt.Sprintf(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":%q,"arguments":%q}}]},"finish_reason":null}]}`, tool, args)
			_, _ = io.WriteString(w, "data: "+chunk+"\n\n")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`+"\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"done."},"finish_reason":null}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":30,"completion_tokens":3}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *mcpToolBackend) bodies() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.body...)
}

// handshakeWithMCP drives initialize + session/new carrying servers and
// returns the sessionId plus the initialize result.
func (c *acpChild) handshakeWithMCP(t *testing.T, workDir string, servers any) (string, json.RawMessage) {
	t.Helper()
	c.rpc(t, 1, "initialize", map[string]any{"protocolVersion": 1})
	init := c.waitWhere(t, "initialize response", 60*time.Second, func(m map[string]json.RawMessage) bool {
		return rawEq(m["id"], "1")
	})
	c.rpc(t, 2, "session/new", map[string]any{"cwd": workDir, "mcpServers": servers})
	m := c.waitWhere(t, "session/new response", 60*time.Second, func(m map[string]json.RawMessage) bool {
		return rawEq(m["id"], "2")
	})
	var res struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(m["result"], &res); err != nil || res.SessionID == "" {
		t.Fatalf("session/new = %s (%v)\nstderr:\n%s", m["result"], err, c.stderrText())
	}
	return res.SessionID, init["result"]
}

func TestACPMCPHTTPE2E_ToolRoundTrip(t *testing.T) {
	workDir := t.TempDir()
	mcpSrv := newFakeHTTPMCP(t)
	b := newMCPToolBackend(t, "mcp__paseo__echo", `{"msg":"e2e-marker"}`)
	c := startACPChild(t, b.srv.URL, workDir)

	// The exact wire shape Paseo sends (ACP McpServerHttp).
	sid, initRes := c.handshakeWithMCP(t, workDir, []map[string]any{{
		"type": "http", "name": "paseo", "url": mcpSrv.url(),
		"headers": []map[string]string{{"name": "Authorization", "value": fakeHTTPMCPToken}},
	}})
	var init struct {
		AgentCapabilities struct {
			MCPCapabilities map[string]any `json:"mcpCapabilities"`
		} `json:"agentCapabilities"`
	}
	if err := json.Unmarshal(initRes, &init); err != nil {
		t.Fatal(err)
	}
	if init.AgentCapabilities.MCPCapabilities["http"] != true {
		t.Fatalf("mcpCapabilities = %v, want http:true", init.AgentCapabilities.MCPCapabilities)
	}
	if _, sse := init.AgentCapabilities.MCPCapabilities["sse"]; sse {
		t.Fatalf("sse must not be advertised: %v", init.AgentCapabilities.MCPCapabilities)
	}

	c.rpc(t, 3, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []map[string]string{{"type": "text", "text": "call the paseo echo tool"}},
	})
	if reason := c.awaitTurnEnd(t); reason != "end_turn" {
		t.Fatalf("stopReason = %q\nstderr:\n%s", reason, c.stderrText())
	}

	bodies := b.bodies()
	if len(bodies) < 2 {
		t.Fatalf("model saw %d requests, want the tool call and its follow-up", len(bodies))
	}
	if !strings.Contains(bodies[0], `"name":"mcp__paseo__echo"`) {
		t.Fatalf("first request's tools do not offer mcp__paseo__echo:\n%s", bodies[0])
	}
	if calls := mcpSrv.seenCalls(); len(calls) != 1 || calls[0] != "e2e-marker" {
		t.Fatalf("fake MCP server saw calls %v\nstderr:\n%s", calls, c.stderrText())
	}
	if !strings.Contains(bodies[1], "paseo-echo:e2e-marker") {
		t.Fatalf("tool result never reached the model:\n%s", bodies[1])
	}
	// The bearer is a credential: never on stderr.
	if strings.Contains(c.stderrText(), "fake-paseo-token") {
		t.Fatalf("stderr leaks the Authorization value:\n%s", c.stderrText())
	}
}

func TestACPMCPHTTPE2E_UnreachableServerStillOpensSession(t *testing.T) {
	workDir := t.TempDir()
	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL + "/mcp/agents"
	dead.Close()
	b := newRecordingBackend(t)
	c := startACPChild(t, b.srv.URL, workDir)
	sid, _ := c.handshakeWithMCP(t, workDir, []map[string]any{{
		"type": "http", "name": "paseo", "url": url,
		"headers": []map[string]string{{"name": "Authorization", "value": fakeHTTPMCPToken}},
	}})
	c.rpc(t, 3, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []map[string]string{{"type": "text", "text": "hello"}},
	})
	if reason := c.awaitTurnEnd(t); reason != "end_turn" {
		t.Fatalf("stopReason = %q", reason)
	}
	if body := b.firstBody(t); strings.Contains(body, "mcp__paseo__") {
		t.Fatalf("an unreachable server's tools reached the model:\n%s", body)
	}
	if strings.Contains(c.stderrText(), "fake-paseo-token") {
		t.Fatalf("stderr leaks the Authorization value:\n%s", c.stderrText())
	}
}

// Prefix cache: a session whose roster contributes nothing (here: one
// unreachable http server) sends the model the SAME bytes as a session
// that declared no roster at all — the transport adds no prompt, tool or
// ordering bytes of its own.
func TestACPMCPHTTPE2E_NoToolsMeansIdenticalRequestBytes(t *testing.T) {
	workDir := t.TempDir()
	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL + "/mcp/agents"
	dead.Close()

	firstBody := func(servers any) string {
		b := newRecordingBackend(t)
		c := startACPChild(t, b.srv.URL, workDir)
		sid, _ := c.handshakeWithMCP(t, workDir, servers)
		c.rpc(t, 3, "session/prompt", map[string]any{
			"sessionId": sid,
			"prompt":    []map[string]string{{"type": "text", "text": "hello"}},
		})
		if reason := c.awaitTurnEnd(t); reason != "end_turn" {
			t.Fatalf("stopReason = %q", reason)
		}
		// Let this child exit before the next one shares workDir; put
		// the exit back so startACPChild's cleanup does not wait on it.
		_ = c.stdin.Close()
		select {
		case err := <-c.done:
			c.done <- err
		case <-time.After(10 * time.Second):
		}
		return b.firstBody(t)
	}
	plain := firstBody([]any{})
	withDead := firstBody([]map[string]any{{"type": "http", "name": "paseo", "url": url, "headers": []any{}}})
	if plain != withDead {
		t.Fatalf("request bytes differ:\n--- no roster\n%s\n--- dead http roster\n%s", plain, withDead)
	}
}
