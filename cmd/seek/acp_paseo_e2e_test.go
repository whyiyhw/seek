package main

// c_zbxkgu — real-binary fixtures for the Paseo-facing surfaces:
//
//   - effort: one `seek acp` on the DeepSeek lane (DEEPSEEK_BASE_URL →
//     httptest), SEEK_ACP_EFFORT=high as the host default. session/new
//     serves the thought_level select at "high", the first request carries
//     reasoning_effort=high, set_config_option effort=off echoes the full
//     set and the next request carries no reasoning_effort, an unknown
//     value is refused; available_commands_update follows the session/new
//     response and the title follows the first turn.
//   - plan: the GLM-lane harness, no elicitation (Paseo's shape) — propose
//     is approved over session/request_permission, then the model drives
//     plan(start 1) / plan(complete 1); the client sees `plan` updates
//     pending → in_progress → completed.
//
// Sandbox-only: httptest backends, temp SEEK_HOME/HOME, no keys, no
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

// isUpdate matches a session/update frame whose params contain kind.
func isUpdate(kind string) func(map[string]json.RawMessage) bool {
	return func(m map[string]json.RawMessage) bool {
		return rawEq(m["method"], "session/update") && strings.Contains(string(m["params"]), `"sessionUpdate":"`+kind+`"`)
	}
}

// promptBodies keeps the chat requests whose last user message carries
// marker — side calls on the same endpoint (if any) never match.
type promptBodies struct {
	mu     sync.Mutex
	bodies []string
}

func (p *promptBodies) withMarker(marker string) []map[string]json.RawMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []map[string]json.RawMessage
	for _, b := range p.bodies {
		if !strings.Contains(lastUserContent([]byte(b)), marker) {
			continue
		}
		var m map[string]json.RawMessage
		if json.Unmarshal([]byte(b), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func TestACPPaseoE2E_EffortSwitch(t *testing.T) {
	workDir := t.TempDir()
	rec := &promptBodies{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		rec.mu.Lock()
		rec.bodies = append(rec.bodies, string(raw))
		rec.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"ok"},"finish_reason":null}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	c := startACPChild(t, srv.URL, workDir,
		"SEEK_ACP_PROVIDER=deepseek", "SEEK_ACP_MODEL=",
		"DEEPSEEK_API_KEY=e2e-key", "DEEPSEEK_BASE_URL="+srv.URL,
		"GLM_API_KEY=", "SEEK_ACP_EFFORT=high")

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
	effortOpt := func(raw json.RawMessage) string {
		var r struct {
			ConfigOptions []struct {
				ID, Category, CurrentValue string
			} `json:"configOptions"`
		}
		_ = json.Unmarshal(raw, &r)
		for _, o := range r.ConfigOptions {
			if o.ID == "effort" && o.Category == "thought_level" {
				return o.CurrentValue
			}
		}
		return "<absent>"
	}
	if got := effortOpt(newRes["result"]); got != "high" {
		t.Fatalf("session/new effort = %s, want high (SEEK_ACP_EFFORT); result %s", got, newRes["result"])
	}
	// The command inventory arrives AFTER the response that named the id.
	cmds := c.waitWhere(t, "available_commands_update", 30*time.Second, isUpdate("available_commands_update"))
	if !strings.Contains(string(cmds["params"]), `"sessionId":"`+ns.SessionID+`"`) {
		t.Fatalf("commands frame for the wrong session: %s", cmds["params"])
	}

	sid := ns.SessionID
	c.rpc(t, 3, "session/prompt", map[string]any{"sessionId": sid, "prompt": []map[string]string{{"type": "text", "text": "turn-one marker"}}})
	title := c.waitWhere(t, "session_info_update", 60*time.Second, isUpdate("session_info_update"))
	if !strings.Contains(string(title["params"]), `"title":"turn-one marker"`) {
		t.Fatalf("title frame = %s", title["params"])
	}
	c.awaitTurnEndID(t, 3)
	one := rec.withMarker("turn-one marker")
	if len(one) != 1 || reasoningEffortOf(one[0]) != "high" {
		t.Fatalf("turn one: want one request at reasoning_effort=high, got %d (%v)", len(one), one)
	}

	c.rpc(t, 4, "session/set_config_option", map[string]any{"sessionId": sid, "configId": "effort", "value": "off"})
	set := c.waitWhere(t, "set_config_option response", 30*time.Second, func(m map[string]json.RawMessage) bool { return rawEq(m["id"], "4") })
	if got := effortOpt(set["result"]); got != "off" {
		t.Fatalf("echo effort = %s, want off: %s", got, set["result"])
	}
	if !strings.Contains(string(set["result"]), `"id":"model"`) {
		t.Fatalf("echo must be the full set (model too): %s", set["result"])
	}

	c.rpc(t, 5, "session/set_config_option", map[string]any{"sessionId": sid, "configId": "effort", "value": "turbo"})
	bad := c.waitWhere(t, "bad effort response", 30*time.Second, func(m map[string]json.RawMessage) bool { return rawEq(m["id"], "5") })
	if !strings.Contains(string(bad["error"]), "-32000") {
		t.Fatalf("unknown effort must be refused with -32000, got %v", bad)
	}

	c.rpc(t, 6, "session/prompt", map[string]any{"sessionId": sid, "prompt": []map[string]string{{"type": "text", "text": "turn-two marker"}}})
	c.awaitTurnEndID(t, 6)
	two := rec.withMarker("turn-two marker")
	if len(two) != 1 {
		t.Fatalf("turn two requests = %d", len(two))
	}
	if _, has := two[0]["reasoning_effort"]; has {
		t.Fatalf("effort off must drop reasoning_effort, body keys carry %s", two[0]["reasoning_effort"])
	}
	// History is never rewritten by an effort change: turn two's messages
	// start with turn one's exact bytes.
	var m1, m2 []json.RawMessage
	_ = json.Unmarshal(one[0]["messages"], &m1)
	_ = json.Unmarshal(two[0]["messages"], &m2)
	if len(m2) <= len(m1) {
		t.Fatalf("turn two must extend turn one: %d vs %d messages", len(m2), len(m1))
	}
	for i := range m1 {
		if string(m1[i]) != string(m2[i]) {
			t.Fatalf("message %d changed across the effort switch:\n%s\n%s", i, m1[i], m2[i])
		}
	}
}

func TestACPPaseoE2E_PlanUpdates(t *testing.T) {
	workDir := t.TempDir()
	const proposeArgs = `{"problem":"Add a widget.","done_when":["go test ./... is green"],"steps":["Add the widget","Test it"]}`
	steps := []string{
		fmt.Sprintf(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"propose","arguments":%q}}]},"finish_reason":null}]}`, proposeArgs),
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c2","type":"function","function":{"name":"plan","arguments":"{\"action\":\"start\",\"index\":1}"}}]},"finish_reason":null}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c3","type":"function","function":{"name":"plan","arguments":"{\"action\":\"complete\",\"index\":1}"}}]},"finish_reason":null}]}`,
	}
	var mu sync.Mutex
	reqs := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		mu.Lock()
		n := reqs
		reqs++
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if n < len(steps) {
			_, _ = io.WriteString(w, "data: "+steps[n]+"\n\n")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`+"\n\n")
		} else {
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"done."},"finish_reason":null}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":30,"completion_tokens":3}}`+"\n\n")
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	c := startACPChild(t, srv.URL, workDir, "SEEK_ACP_PERMISSION_TIMEOUT=20", "SEEK_ACP_ASK_TIMEOUT=20")
	sid := c.handshake(t, workDir) // no elicitation: Paseo's shape

	c.rpc(t, 3, "session/prompt", map[string]any{"sessionId": sid, "prompt": []map[string]string{{"type": "text", "text": "plan it"}}})
	perm := c.waitWhere(t, "propose approval (request_permission)", 60*time.Second, isPermissionRequest)
	c.answerPermission(t, perm, "approve")

	type entry struct{ Content, Status string }
	readPlan := func(label string) []entry {
		m := c.waitWhere(t, label, 60*time.Second, isUpdate("plan"))
		var p struct {
			SessionID string `json:"sessionId"`
			Update    struct {
				Entries []struct {
					Content  string `json:"content"`
					Priority string `json:"priority"`
					Status   string `json:"status"`
				} `json:"entries"`
			} `json:"update"`
		}
		if err := json.Unmarshal(m["params"], &p); err != nil || p.SessionID != sid {
			t.Fatalf("%s: %s (%v)", label, m["params"], err)
		}
		var out []entry
		for _, e := range p.Update.Entries {
			if e.Priority == "" {
				t.Fatalf("%s: priority is schema-required: %s", label, m["params"])
			}
			out = append(out, entry{e.Content, e.Status})
		}
		return out
	}
	want := func(label string, got []entry, s1, s2 string) {
		t.Helper()
		if len(got) != 2 || got[0] != (entry{"Add the widget", s1}) || got[1] != (entry{"Test it", s2}) {
			t.Fatalf("%s = %+v, want [%s %s]", label, got, s1, s2)
		}
	}
	want("after approve", readPlan("plan after approve"), "pending", "pending")
	want("after start 1", readPlan("plan after start"), "in_progress", "pending")
	want("after complete 1", readPlan("plan after complete"), "completed", "pending")
	if reason := c.awaitTurnEndID(t, 3); reason != "end_turn" {
		t.Fatalf("stopReason = %q", reason)
	}
}
