package main

// acp_planexec_e2e_test.go — propose's outcome drives the workflow on the
// ACP lane, end to end through the REAL binary
// (docs/design/acp-plan-execute.md §6).
//
// One scripted model per turn: propose → write → "done.". The only
// variable is the human's answer to the propose form:
//
//	approve        → plan-execute: the write LANDS, the client is told
//	                 current_mode_update(default), the next turn carries
//	                 the plan-execute reminder.
//	cancel         → exits plan: current_mode_update(default), write lands.
//	adjust / bogus → stays plan-analyze: no mode update, write denied.
//
// Before the fix, approve left the policy in plan-analyze — the write was
// denied while the tool result told the model to execute.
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
	"sync"
	"testing"
	"time"
)

const planExecProposeArgs = `{"problem":"Add a widget.","done_when":["file exists"],"steps":["Write plan-e2e.txt"]}`

// planExecBackend scripts by how many tool results follow the request's
// last user message: 0 → propose, 1 → write, more → "done.".
type planExecBackend struct {
	srv    *httptest.Server
	mu     sync.Mutex
	bodies []string
}

func (b *planExecBackend) body(i int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.bodies[i]
}

func (b *planExecBackend) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.bodies)
}

func toolsSinceLastUser(body []byte) int {
	var req struct {
		Messages []struct {
			Role string `json:"role"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return 0
	}
	n := 0
	for i := len(req.Messages) - 1; i >= 0; i-- {
		switch req.Messages[i].Role {
		case "user":
			return n
		case "tool":
			n++
		}
	}
	return n
}

func newPlanExecBackend(t *testing.T) *planExecBackend {
	t.Helper()
	b := &planExecBackend{}
	call := func(w io.Writer, id, name, args string) {
		chunk, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
			"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": id, "type": "function",
				"function": map[string]any{"name": name, "arguments": args},
			}}},
			"finish_reason": nil,
		}}})
		_, _ = io.WriteString(w, "data: "+string(chunk)+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		b.mu.Lock()
		b.bodies = append(b.bodies, string(raw))
		b.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		switch toolsSinceLastUser(raw) {
		case 0:
			call(w, "p1", "propose", planExecProposeArgs)
		case 1:
			call(w, "w1", "write", `{"path":"plan-e2e.txt","content":"written-by-e2e"}`)
		default:
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"done."},"finish_reason":null}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":30,"completion_tokens":3}}`+"\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
		}
	}))
	t.Cleanup(b.srv.Close)
	return b
}

// planExecTurn is what one prompt turn put on the wire.
type planExecTurn struct {
	modeUpdates []string // currentModeId of each current_mode_update, in order
	toolUpdates []string // raw params of every tool_call_update
	stopReason  string
}

func (tr planExecTurn) toolOutcome(marker string) bool {
	for _, u := range tr.toolUpdates {
		if strings.Contains(u, marker) {
			return true
		}
	}
	return false
}

// drivePlanExecTurn sends one prompt (id), answers the propose question
// with answer via answerFn when it appears, and records every frame up to
// the prompt's response. answerFn nil = no question is expected (a
// duplicate propose short-circuits the picker).
func (c *acpChild) drivePlanExecTurn(t *testing.T, id int, sid string, answerFn func(frame map[string]json.RawMessage) bool) planExecTurn {
	t.Helper()
	c.rpc(t, id, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []map[string]string{{"type": "text", "text": "按计划写文件"}},
	})
	var tr planExecTurn
	resp := c.waitWhere(t, "prompt response", 90*time.Second, func(m map[string]json.RawMessage) bool {
		if answerFn != nil && answerFn(m) {
			return false
		}
		if isElicitationCreate(m) || isPermissionRequest(m) {
			t.Fatalf("unexpected question frame: %s", m["params"])
		}
		if rawEq(m["method"], "session/update") {
			var p struct {
				Update struct {
					Kind string `json:"sessionUpdate"`
					Mode string `json:"currentModeId"`
				} `json:"update"`
			}
			_ = json.Unmarshal(m["params"], &p)
			switch p.Update.Kind {
			case "current_mode_update":
				tr.modeUpdates = append(tr.modeUpdates, p.Update.Mode)
			case "tool_call_update":
				tr.toolUpdates = append(tr.toolUpdates, string(m["params"]))
			}
		}
		return rawEq(m["id"], itoa(id))
	})
	var res struct {
		StopReason string `json:"stopReason"`
	}
	if err := json.Unmarshal(resp["result"], &res); err != nil {
		t.Fatalf("prompt response = %s (%v)", resp["result"], err)
	}
	tr.stopReason = res.StopReason
	return tr
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

// answerFormWith answers the first elicitation/create with q1=value.
func (c *acpChild) answerFormWith(t *testing.T, value string) func(map[string]json.RawMessage) bool {
	answered := false
	return func(m map[string]json.RawMessage) bool {
		if !isElicitationCreate(m) {
			return false
		}
		if answered {
			t.Fatalf("second propose form in one turn: %s", m["params"])
		}
		answered = true
		c.answerElicitation(t, m, map[string]any{"q1": value})
		return true
	}
}

// planExecSetup starts a child, handshakes (form elicitation unless
// fallback), and enters plan mode. Returns the session id and the target
// file path.
func planExecSetup(t *testing.T, form bool) (*acpChild, *planExecBackend, string, string) {
	t.Helper()
	workDir := t.TempDir()
	b := newPlanExecBackend(t)
	c := startACPChild(t, b.srv.URL, workDir, "SEEK_ACP_PERMISSION_TIMEOUT=5")
	var sid string
	if form {
		sid = c.handshakeWithFormElicitation(t, workDir)
	} else {
		sid = c.handshake(t, workDir)
	}
	c.setMode(t, 3, sid, "plan")
	return c, b, sid, filepath.Join(workDir, "plan-e2e.txt")
}

func TestACPPlanExecE2E_ApproveUnlocksWrites(t *testing.T) {
	c, b, sid, target := planExecSetup(t, true)

	tr := c.drivePlanExecTurn(t, 4, sid, c.answerFormWith(t, "approve"))
	if tr.stopReason != "end_turn" {
		t.Fatalf("stopReason = %q, want end_turn", tr.stopReason)
	}
	if !tr.toolOutcome("wrote 14 bytes") {
		t.Fatalf("approved plan's write did not land; tool updates:\n%s", strings.Join(tr.toolUpdates, "\n"))
	}
	if strings.Join(tr.modeUpdates, ",") != "default" {
		t.Fatalf("mode updates = %v, want exactly [default] (plan → plan-execute reads as default)", tr.modeUpdates)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "written-by-e2e" {
		t.Fatalf("file after approve: %q err=%v", got, err)
	}

	// Next turn: the plan-execute reminder rides the new user message,
	// the identical propose short-circuits (no form), the write lands.
	turn2 := b.count()
	tr2 := c.drivePlanExecTurn(t, 5, sid, nil)
	if tr2.stopReason != "end_turn" || len(tr2.modeUpdates) != 0 {
		t.Fatalf("turn 2: stop=%q modeUpdates=%v, want end_turn and none", tr2.stopReason, tr2.modeUpdates)
	}
	if uc := lastUserContent([]byte(b.body(turn2))); !strings.Contains(uc, "[Mode: plan-execute") {
		t.Fatalf("turn 2's user message lacks the plan-execute reminder:\n%.400s", uc)
	}
	if !tr2.toolOutcome("wrote 14 bytes") {
		t.Fatalf("turn 2 write did not land:\n%s", strings.Join(tr2.toolUpdates, "\n"))
	}
}

func TestACPPlanExecE2E_CancelExitsPlan(t *testing.T) {
	c, _, sid, target := planExecSetup(t, true)
	tr := c.drivePlanExecTurn(t, 4, sid, c.answerFormWith(t, "cancel"))
	if strings.Join(tr.modeUpdates, ",") != "default" {
		t.Fatalf("mode updates = %v, want [default]", tr.modeUpdates)
	}
	if !tr.toolOutcome("wrote 14 bytes") {
		t.Fatalf("write after cancel (default mode) did not land:\n%s", strings.Join(tr.toolUpdates, "\n"))
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("file after cancel: %v", err)
	}
}

func TestACPPlanExecE2E_AdjustStaysReadOnly(t *testing.T) {
	c, _, sid, target := planExecSetup(t, true)
	tr := c.drivePlanExecTurn(t, 4, sid, c.answerFormWith(t, "adjust"))
	if tr.stopReason != "end_turn" {
		t.Fatalf("stopReason = %q", tr.stopReason)
	}
	if len(tr.modeUpdates) != 0 {
		t.Fatalf("mode updates = %v, want none (still plan)", tr.modeUpdates)
	}
	if !tr.toolOutcome("plan mode: write is not allowed") {
		t.Fatalf("write was not denied:\n%s", strings.Join(tr.toolUpdates, "\n"))
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("plan state wrote to disk (err=%v)", err)
	}
}

// A malformed answer (an id the menu never offered) is a non-answer;
// acp_askuser.go turns every non-answer into a CANCELLED one, and
// propose's cancel exits plan — the TUI's Esc semantics. What must hold:
// the model is told "[plan: cancelled]" (never "approved") and the client
// is told the mode it is now in.
func TestACPPlanExecE2E_MalformedAnswerIsCancel(t *testing.T) {
	c, _, sid, _ := planExecSetup(t, true)
	tr := c.drivePlanExecTurn(t, 4, sid, c.answerFormWith(t, "bogus-id"))
	if tr.toolOutcome("[plan: approved]") || !tr.toolOutcome("[plan: cancelled]") {
		t.Fatalf("malformed answer outcome:\n%s", strings.Join(tr.toolUpdates, "\n"))
	}
	if strings.Join(tr.modeUpdates, ",") != "default" {
		t.Fatalf("mode updates = %v, want [default]", tr.modeUpdates)
	}
}

// A client without form elicitation approves through the
// session/request_permission fallback — same outcome as the form.
func TestACPPlanExecE2E_PermissionFallbackApprove(t *testing.T) {
	c, _, sid, target := planExecSetup(t, false)
	answered := false
	tr := c.drivePlanExecTurn(t, 4, sid, func(m map[string]json.RawMessage) bool {
		if !isPermissionRequest(m) || answered {
			return false
		}
		answered = true
		c.answerPermission(t, m, "approve")
		return true
	})
	if !answered {
		t.Fatal("no request_permission question for propose")
	}
	if strings.Join(tr.modeUpdates, ",") != "default" || !tr.toolOutcome("wrote 14 bytes") {
		t.Fatalf("fallback approve: modes=%v updates:\n%s", tr.modeUpdates, strings.Join(tr.toolUpdates, "\n"))
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("file after fallback approve: %v", err)
	}
}
