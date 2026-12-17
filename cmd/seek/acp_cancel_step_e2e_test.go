package main

// acp_cancel_step_e2e_test.go — c_ypfwjz, through the REAL binary: what a
// session/cancel does to a tool call that is still running, and to the
// plan list that step belonged to.
//
// Reproduced by hand in c_n4p44k run13 (docs/evidence/c_n4p44k/evidence.md
// §F4): approve_batch → plan(start,1) → bash `sleep 90`, cancelled
// mid-command. Two defects, one wire each:
//
//	① the closing tool_call_update said status:"completed" with
//	   rawOutput {"exitCode":-1,"output":"$ sleep 90\n(exit=-1, …)"} —
//	   indistinguishable from a command that ran and failed, and the word
//	   "cancelled" appeared nowhere the model or the card could read.
//	② the `plan` list stayed on in_progress and no plan frame followed,
//	   so the client's task row spun until the NEXT turn happened to call
//	   plan(start) and reset it incidentally.
//
// ACP v1's ToolCallStatus has no "cancelled" member, so the fix takes the
// only honest pair available: status failed (it did not finish) plus the
// model-visible ", CANCELLED — the user cancelled the turn" annotation
// inside the result header. The plan side gets a real `plan` frame with
// the step back to pending.
//
// Sandbox-only: real binary + httptest backend + temp SEEK_HOME/HOME, no
// keys, no network.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	cancelStepProposeArgs = `{"problem":"Run a long sleep so the user can cancel it.","done_when":["cancel is observable"],"steps":["run bash sleep 60"]}`
	cancelStepPlanArgs    = `{"action":"start","index":1}`
	cancelStepBashArgs    = `{"command":"sleep 60","timeout_ms":120000}`
)

// cancelStepBackend scripts the one turn this card needs, keyed on how
// many tool results follow the request's last user message:
//
//	0 → propose;  1 → plan(start,1);  2 → bash `sleep 60`;  more → text
//
// Same discrimination toolsSinceLastUser gives the plan-exec batch, so
// one fake serves the whole turn.
type cancelStepBackend struct {
	srv *httptest.Server
	mu  sync.Mutex
	n   int // requests seen, for diagnostics
}

func newCancelStepBackend(t *testing.T) *cancelStepBackend {
	t.Helper()
	b := &cancelStepBackend{}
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
		b.n++
		b.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		switch toolsSinceLastUser(raw) {
		case 0:
			call(w, "p1", "propose", cancelStepProposeArgs)
		case 1:
			call(w, "s1", "plan", cancelStepPlanArgs)
		case 2:
			call(w, "c3", "bash", cancelStepBashArgs)
		default:
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"done."},"finish_reason":null}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":30,"completion_tokens":3}}`+"\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
		}
	}))
	t.Cleanup(b.srv.Close)
	return b
}

// handshakeFormNoTerminal declares form elicitation (so propose answers as
// a form) but NOT the terminal channel — bash then runs locally, which is
// the path this test needs to cancel deterministically.
func (c *acpChild) handshakeFormNoTerminal(t *testing.T, workDir string) string {
	t.Helper()
	c.rpc(t, 1, "initialize", map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"fs":          map[string]any{"readTextFile": false, "writeTextFile": false},
			"terminal":    false,
			"elicitation": map[string]any{"form": map[string]any{}},
		},
		"clientInfo": map[string]string{"name": "seek-e2e", "version": "test"},
	})
	c.waitWhere(t, "initialize response", 60*time.Second, func(m map[string]json.RawMessage) bool {
		return rawEq(m["id"], "1")
	})
	c.rpc(t, 2, "session/new", map[string]any{"cwd": workDir})
	m := c.waitWhere(t, "session/new response", 60*time.Second, func(m map[string]json.RawMessage) bool {
		return rawEq(m["id"], "2")
	})
	var res struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(m["result"], &res); err != nil || res.SessionID == "" {
		t.Fatalf("session/new result = %s (%v)", m["result"], err)
	}
	return res.SessionID
}

// planEntries is one `plan` session/update reduced to what this test reads.
type planEntries []struct {
	Content string `json:"content"`
	Status  string `json:"status"`
}

func (p planEntries) inProgress() string {
	for _, e := range p {
		if e.Status == "in_progress" {
			return e.Content
		}
	}
	return ""
}

// TestACPPlanExecE2E_CancelMarksToolCallAndReleasesPlanStep is the whole
// acceptance for c_ypfwjz: cancel a running bash inside an approved step,
// and assert BOTH wire facts — the tool call is distinguishable as
// interrupted, and no in_progress step is left in the plan.
func TestACPPlanExecE2E_CancelMarksToolCallAndReleasesPlanStep(t *testing.T) {
	workDir := t.TempDir()
	b := newCancelStepBackend(t)
	c := startACPChild(t, b.srv.URL, workDir)
	sid := c.handshakeFormNoTerminal(t, workDir)

	const promptID = 4
	c.rpc(t, promptID, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []map[string]string{{"type": "text", "text": "按计划跑 sleep，然后我取消"}},
	})

	var (
		plans       []planEntries
		plansAfter  int    // plan frames seen after the cancel
		cancelled   bool   // the human hit stop
		bashStarted bool   // the sleep reached the wire
		bashEnd     string // closing status of call c3
		bashEndRaw  string // its rawOutput
		toolUpdates int
	)
	resp := c.waitWhere(t, "cancelled prompt response", 90*time.Second, func(m map[string]json.RawMessage) bool {
		if isElicitationCreate(m) && !cancelled {
			// approve_batch arms the per-step gate, so the sleep below
			// runs without a permission frame.
			c.answerElicitation(t, m, map[string]any{"q1": "approve_batch"})
			return false
		}
		if rawEq(m["method"], "session/update") {
			var p struct {
				Update json.RawMessage `json:"update"`
			}
			if err := json.Unmarshal(m["params"], &p); err != nil {
				return false
			}
			var u map[string]json.RawMessage
			if json.Unmarshal(p.Update, &u) != nil {
				return false
			}
			var kind string
			_ = json.Unmarshal(u["sessionUpdate"], &kind)
			switch kind {
			case "plan":
				var pe planEntries
				if err := json.Unmarshal(u["entries"], &pe); err == nil {
					plans = append(plans, pe)
					if cancelled {
						plansAfter++
					}
				}
			case "tool_call":
				var tc struct {
					ToolCallID string `json:"toolCallId"`
					Status     string `json:"status"`
				}
				body, _ := json.Marshal(u)
				_ = json.Unmarshal(body, &tc)
				if tc.ToolCallID == "c3" && tc.Status == "in_progress" && !cancelled {
					// The sleep is running: this is the moment the human
					// hits stop in the client.
					bashStarted = true
					cancelled = true
					c.notify(t, "session/cancel", map[string]any{"sessionId": sid})
				}
			case "tool_call_update":
				toolUpdates++
				var tu struct {
					ToolCallID string          `json:"toolCallId"`
					Status     string          `json:"status"`
					RawOutput  json.RawMessage `json:"rawOutput"`
				}
				body, _ := json.Marshal(u)
				_ = json.Unmarshal(body, &tu)
				if tu.ToolCallID == "c3" {
					bashEnd = tu.Status
					bashEndRaw = string(tu.RawOutput)
				}
			}
		}
		return rawEq(m["id"], itoa(promptID))
	})
	var res struct {
		StopReason string `json:"stopReason"`
	}
	if err := json.Unmarshal(resp["result"], &res); err != nil {
		t.Fatalf("prompt response = %s (%v)", resp["result"], err)
	}
	if !bashStarted {
		t.Fatalf("the cancelled bash call never reached the wire; backend requests=%d, tool updates=%d\nstderr:\n%s",
			b.n, toolUpdates, c.stderrText())
	}
	if res.StopReason != "cancelled" {
		t.Fatalf("stopReason = %q, want cancelled", res.StopReason)
	}

	// ① the tool call is distinguishable as interrupted.
	if bashEnd == "" {
		t.Fatalf("no closing tool_call_update for the cancelled call (the card would spin forever)")
	}
	if bashEnd != "failed" {
		t.Fatalf("closing status = %q, want failed — ACP v1 has no cancelled member, and completed reads as \"the command ran\" (c_n4p44k §F4)", bashEnd)
	}
	if !strings.Contains(bashEndRaw, "CANCELLED") {
		t.Fatalf("rawOutput carries no cancellation marker, so an interruption is indistinguishable from a failure: %s", bashEndRaw)
	}
	if strings.Contains(bashEndRaw, "TIMED OUT") {
		t.Fatalf("a cancelled command must not be reported as a timeout: %s", bashEndRaw)
	}

	// ② no in_progress step survives the cancel, and the frame that says
	// so was sent on the cancel path (after the human's cancel).
	if len(plans) < 3 {
		t.Fatalf("plan frames = %d, want ≥3 (approval seed, plan(start), cancel reset): %+v", len(plans), plans)
	}
	if plansAfter == 0 {
		t.Fatalf("no plan frame was sent after the cancel — the client's task list keeps spinning on in_progress: %+v", plans)
	}
	last := plans[len(plans)-1]
	if step := last.inProgress(); step != "" {
		t.Fatalf("the last plan frame still shows in_progress: %q", step)
	}
	if len(last) != 1 || last[0].Status != "pending" {
		t.Fatalf("last plan frame = %+v, want the abandoned step back to pending", last)
	}
}
