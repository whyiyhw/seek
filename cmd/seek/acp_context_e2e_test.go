package main

// Real-binary fixtures for the context-length select (acp_context.go) and
// the OpenCode Go lane's effort opt-in: one `seek acp` child against an
// httptest backend, SEEK_ACP_CONTEXT=300k as the host default and
// auto-compact disabled (the meter is the surface under test here; the
// trigger clamp is pinned in-process by acp_context_test.go).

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

func TestACPPaseoE2E_ContextLength(t *testing.T) {
	workDir := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: "+`{"choices":[{"delta":{"content":"ok"},"finish_reason":null}]}`+"\n\n")
		_, _ = fmt.Fprint(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":310000,"completion_tokens":2}}`+"\n\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	c := startACPChild(t, srv.URL, workDir,
		"SEEK_ACP_PROVIDER=deepseek", "SEEK_ACP_MODEL=",
		"DEEPSEEK_API_KEY=e2e-key", "DEEPSEEK_BASE_URL="+srv.URL,
		"GLM_API_KEY=", "SEEK_ACP_EFFORT=high",
		"SEEK_ACP_CONTEXT=300k", "SEEK_AUTO_COMPACT=0")

	c.rpc(t, 1, "initialize", map[string]any{"protocolVersion": 1})
	c.waitWhere(t, "initialize response", 60*time.Second, func(m map[string]json.RawMessage) bool { return rawEq(m["id"], "1") })
	c.rpc(t, 2, "session/new", map[string]any{"cwd": workDir})
	newRes := c.waitWhere(t, "session/new response", 60*time.Second, func(m map[string]json.RawMessage) bool { return rawEq(m["id"], "2") })
	var ns struct {
		SessionID     string `json:"sessionId"`
		ConfigOptions []struct {
			ID           string `json:"id"`
			Category     string `json:"category"`
			CurrentValue string `json:"currentValue"`
		} `json:"configOptions"`
	}
	if err := json.Unmarshal(newRes["result"], &ns); err != nil || ns.SessionID == "" {
		t.Fatalf("session/new = %s (%v)", newRes["result"], err)
	}
	ctxOpt := func(raw json.RawMessage) (string, string, bool) {
		var r struct {
			ConfigOptions []struct {
				ID, Category, CurrentValue string
			} `json:"configOptions"`
		}
		_ = json.Unmarshal(raw, &r)
		for _, o := range r.ConfigOptions {
			if o.ID == "context" {
				return o.CurrentValue, o.Category, true
			}
		}
		return "", "", false
	}
	if v, cat, ok := ctxOpt(newRes["result"]); !ok || v != "300k" || cat != "context" {
		t.Fatalf("session/new context = %q category=%q ok=%v, want 300k/context (SEEK_ACP_CONTEXT): %s", v, cat, ok, newRes["result"])
	}

	sid := ns.SessionID
	c.rpc(t, 3, "session/prompt", map[string]any{"sessionId": sid, "prompt": []map[string]string{{"type": "text", "text": "hello"}}})
	u1raw := c.waitWhere(t, "usage_update", 60*time.Second, isUpdate("usage_update"))
	used1, size1 := parseUsage(t, u1raw)
	if size1 != 300_000 || used1 != 310_002 {
		t.Fatalf("usage_update used/size = %d/%d, want 310002/300000 (the 300k cap, not the model's 1M)", used1, size1)
	}
	if reason := c.awaitTurnEndID(t, 3); reason != "end_turn" {
		t.Fatalf("stopReason = %q", reason)
	}

	// Switch back to the model window: the echo carries the new value and
	// the next turn's meter reads against 1M.
	c.rpc(t, 4, "session/set_config_option", map[string]any{"sessionId": sid, "configId": "context", "value": "default"})
	set := c.waitWhere(t, "set_config_option response", 30*time.Second, func(m map[string]json.RawMessage) bool { return rawEq(m["id"], "4") })
	if v, _, _ := ctxOpt(set["result"]); v != "default" {
		t.Fatalf("echo context = %q, want default: %s", v, set["result"])
	}
	if !strings.Contains(string(set["result"]), `"id":"model"`) || !strings.Contains(string(set["result"]), `"id":"effort"`) {
		t.Fatalf("echo must be the full set: %s", set["result"])
	}
	c.rpc(t, 5, "session/set_config_option", map[string]any{"sessionId": sid, "configId": "context", "value": "1m"})
	bad := c.waitWhere(t, "bad context response", 30*time.Second, func(m map[string]json.RawMessage) bool { return rawEq(m["id"], "5") })
	if !strings.Contains(string(bad["error"]), "-32000") {
		t.Fatalf("unknown context value must be refused with -32000, got %v", bad)
	}

	c.rpc(t, 6, "session/prompt", map[string]any{"sessionId": sid, "prompt": []map[string]string{{"type": "text", "text": "again"}}})
	// 310k on a 1M window is still under the warn line (0.60) — severity ok;
	// size is the model's own window again.
	u2raw := c.waitWhere(t, "usage_update after default", 60*time.Second, isUpdate("usage_update"))
	if _, size2 := parseUsage(t, u2raw); size2 != 1_000_000 {
		t.Fatalf("usage_update size after default = %d, want 1000000", size2)
	}
	if reason := c.awaitTurnEndID(t, 6); reason != "end_turn" {
		t.Fatalf("stopReason = %q", reason)
	}
}

// TestACPPaseoE2E_OpenCodeEffortWire: the OpenCode Go lane (the user's
// Paseo default) serves the effort select and forwards it as
// reasoning_effort. OPENCODE_BASE_URL points the compatible client at the
// fake gateway (one endpoint for OAuth and API-key constructors).
func TestACPPaseoE2E_OpenCodeEffortWire(t *testing.T) {
	workDir := t.TempDir()
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		if strings.Contains(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[]}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: "+`{"choices":[{"delta":{"content":"ok"},"finish_reason":null}]}`+"\n\n")
		_, _ = fmt.Fprint(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`+"\n\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	c := startACPChild(t, srv.URL, workDir,
		"SEEK_ACP_PROVIDER=opencode", "SEEK_ACP_MODEL=deepseek-v4.1-flash",
		"OPENCODE_API_KEY=e2e-key", "OPENCODE_BASE_URL="+srv.URL,
		"DEEPSEEK_API_KEY=", "GLM_API_KEY=", "ANTHROPIC_API_KEY=",
		"SEEK_AUTO_COMPACT=0", "SEEK_ACP_EFFORT=high")

	c.rpc(t, 1, "initialize", map[string]any{"protocolVersion": 1})
	c.waitWhere(t, "initialize response", 60*time.Second, func(m map[string]json.RawMessage) bool { return rawEq(m["id"], "1") })
	c.rpc(t, 2, "session/new", map[string]any{"cwd": workDir})
	newRes := c.waitWhere(t, "session/new response", 60*time.Second, func(m map[string]json.RawMessage) bool { return rawEq(m["id"], "2") })
	var ns struct {
		SessionID     string `json:"sessionId"`
		ConfigOptions []struct {
			ID, Category, CurrentValue string
		} `json:"configOptions"`
	}
	if err := json.Unmarshal(newRes["result"], &ns); err != nil || ns.SessionID == "" {
		t.Fatalf("session/new = %s (%v)", newRes["result"], err)
	}
	found := false
	for _, o := range ns.ConfigOptions {
		if o.ID == "effort" && o.Category == "thought_level" && o.CurrentValue == "high" {
			found = true
		}
	}
	if !found {
		t.Fatalf("opencode lane must serve effort at high: %s", newRes["result"])
	}
	// The model rows on this lane must not carry supportsReasoningEffort:false.
	if strings.Contains(string(newRes["result"]), `"supportsReasoningEffort":false`) {
		t.Fatalf("opencode model rows must not hide the thinking picker: %s", newRes["result"])
	}

	lastBody := func() map[string]json.RawMessage {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		for i := len(bodies) - 1; i >= 0; i-- {
			if strings.Contains(bodies[i], `"stream":true`) {
				var m map[string]json.RawMessage
				if json.Unmarshal([]byte(bodies[i]), &m) == nil {
					return m
				}
			}
		}
		t.Fatal("no streaming request recorded")
		return nil
	}

	c.rpc(t, 3, "session/prompt", map[string]any{"sessionId": ns.SessionID, "prompt": []map[string]string{{"type": "text", "text": "one"}}})
	if reason := c.awaitTurnEndID(t, 3); reason != "end_turn" {
		t.Fatalf("stopReason = %q", reason)
	}
	if got := reasoningEffortOf(lastBody()); got != "high" {
		t.Fatalf("opencode request reasoning_effort = %q, want high", got)
	}

	c.rpc(t, 4, "session/set_config_option", map[string]any{"sessionId": ns.SessionID, "configId": "effort", "value": "off"})
	set := c.waitWhere(t, "set_config_option response", 30*time.Second, func(m map[string]json.RawMessage) bool { return rawEq(m["id"], "4") })
	if !strings.Contains(string(set["result"]), `"currentValue":"off"`) {
		t.Fatalf("echo = %s, want effort off", set["result"])
	}
	c.rpc(t, 5, "session/prompt", map[string]any{"sessionId": ns.SessionID, "prompt": []map[string]string{{"type": "text", "text": "two"}}})
	if reason := c.awaitTurnEndID(t, 5); reason != "end_turn" {
		t.Fatalf("stopReason = %q", reason)
	}
	if body := lastBody(); body["reasoning_effort"] != nil {
		t.Fatalf("effort off must omit reasoning_effort on the opencode lane: %s", body["reasoning_effort"])
	}
}

// parseUsage extracts used/size from a usage_update frame.
func parseUsage(t *testing.T, m map[string]json.RawMessage) (int, int) {
	t.Helper()
	var frame struct {
		Update struct {
			Used int `json:"used"`
			Size int `json:"size"`
		} `json:"update"`
	}
	if err := json.Unmarshal(m["params"], &frame); err != nil {
		t.Fatalf("usage_update = %s (%v)", m["params"], err)
	}
	return frame.Update.Used, frame.Update.Size
}
