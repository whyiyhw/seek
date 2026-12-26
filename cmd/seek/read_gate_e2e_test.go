package main

// grep and list_dir used to hold no permission.Policy, so they read any
// path on the machine while `read` was confined to the project. These
// tests go through the REAL binary because the hole was in the registry
// wiring: the tools' own tests could not see it.
//
// Sandbox-only: httptest backend + temp SEEK_HOME/HOME, no keys, no
// network.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// scriptedToolBackend asks for whatever tool call next returns for the
// conversation it is shown; "" ends the turn. Unlike a request counter
// this stays correct when a parent and a child agent interleave.
type scriptedToolBackend struct {
	autopilotBackend // bodies + toolResults()
	next             func(req reqEnvelope) (tool string, args any)
}

func newScriptedToolBackend(t *testing.T, next func(reqEnvelope) (string, any)) *scriptedToolBackend {
	t.Helper()
	b := &scriptedToolBackend{next: next}
	b.srv = httptest.NewServer(http.HandlerFunc(b.handleScripted))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *scriptedToolBackend) handleScripted(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	b.mu.Lock()
	b.bodies = append(b.bodies, body)
	b.mu.Unlock()

	var req reqEnvelope
	_ = json.Unmarshal(body, &req)
	var mode struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(body, &mode)
	if !mode.Stream { // the goal judge is the only non-streaming caller
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"{\"met\":true,\"reason\":\"ok\"}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":5}}`)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	tool, args := b.next(req)
	if tool == "" {
		writeSSE(w, contentChunk("DONE"))
		return
	}
	raw, _ := json.Marshal(args)
	tc, _ := json.Marshal(map[string]any{
		"index": 0, "id": "c1", "type": "function",
		"function": map[string]string{"name": tool, "arguments": string(raw)},
	})
	writeSSERaw(w,
		`{"choices":[{"index":0,"delta":{"tool_calls":[`+string(tc)+`]},"finish_reason":null}]}`,
		`{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`)
}

// callOnce scripts a single tool call followed by the end of the turn.
func callOnce(tool string, args any) func(reqEnvelope) (string, any) {
	return func(req reqEnvelope) (string, any) {
		for _, m := range req.Messages {
			if m.Role == "tool" {
				return "", nil
			}
		}
		return tool, args
	}
}

const outsideSecret = "outside-the-project-7f3a"

// outsideDir is a sibling of the project holding one file whose NAME and
// CONTENT are both recognisable, so either kind of leak is caught.
func outsideDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "leaked-name.txt"), []byte(outsideSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func assertNoLeak(t *testing.T, results []string) {
	t.Helper()
	for _, r := range results {
		if strings.Contains(r, outsideSecret) || strings.Contains(r, "leaked-name.txt") {
			t.Fatalf("a path outside the project was read without approval: %q", r)
		}
	}
}

// `seek -p` has nobody to ask, so a search or listing outside the project
// must come back as a refusal — the answer `read` already gave.
func TestReadGateE2E_PrintModeRefusesOutside(t *testing.T) {
	outside := outsideDir(t)
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"grep", map[string]any{"pattern": "outside", "path": outside}},
		{"list_dir", map[string]any{"path": outside}},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			home, work := t.TempDir(), t.TempDir()
			b := newScriptedToolBackend(t, callOnce(tc.tool, tc.args))
			stdout, stderr, code := runAutopilotE2E(t, b.srv.URL, home, work, "--no-save", "-p", "look around")
			if code != 0 {
				t.Fatalf("exit = %d: a refusal is a tool result, not a crash\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
			results := b.toolResults()
			assertNoLeak(t, results)
			if len(results) == 0 || !strings.Contains(results[0], "permission denied") {
				t.Fatalf("tool results = %q, want a permission refusal", results)
			}
		})
	}
}

// On the editor lane the same call asks the client, once, as a read — and
// the user's answer decides.
func TestReadGateE2E_ACPAsksForOutside(t *testing.T) {
	for _, tc := range []struct{ answer, want string }{
		{"allow_once", outsideSecret},
		{"reject_once", "permission denied"},
	} {
		t.Run(tc.answer, func(t *testing.T) {
			outside, work := outsideDir(t), t.TempDir()
			b := newScriptedToolBackend(t, callOnce("grep", map[string]any{"pattern": "outside", "path": outside}))
			c := startACPChild(t, b.srv.URL, work)
			sid := c.handshake(t, work)
			c.rpc(t, 3, "session/prompt", map[string]any{
				"sessionId": sid,
				"prompt":    []map[string]string{{"type": "text", "text": "look around"}},
			})
			frame := c.waitWhere(t, "session/request_permission", 60*time.Second, isPermissionRequest)
			var p struct {
				ToolCall struct {
					Kind string `json:"kind"`
				} `json:"toolCall"`
			}
			if err := json.Unmarshal(frame["params"], &p); err != nil || p.ToolCall.Kind != "read" {
				t.Fatalf("permission params = %s (%v), want kind read", frame["params"], err)
			}
			assertNoLeak(t, b.toolResults())
			c.answerPermission(t, frame, tc.answer)
			if reason := c.awaitTurnEnd(t); reason != "end_turn" {
				t.Fatalf("stopReason = %q, want end_turn", reason)
			}
			if got := strings.Join(b.toolResults(), "\n"); !strings.Contains(got, tc.want) {
				t.Fatalf("after %s the tool result = %q, want it to contain %q", tc.answer, got, tc.want)
			}
		})
	}
}
