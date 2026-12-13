package main

// acp_planexec_followup_e2e_test.go — the three edges the first
// plan-exec batch (acp_planexec_e2e_test.go) left unpinned, from the
// web-Gemini red-team of docs/design/acp-plan-execute.md (card
// c_c3g5np; each finding was verified against the code before this
// test was written — two of the three "P0"s it reported were wrong,
// and these tests exist precisely to pin the correct behaviour):
//
//  1. adjust from DEFAULT mode: the hook moves the workflow to
//     plan-analyze synchronously (planbridge.go substate("analyze"))
//     and the wire moves default → plan (acpModeAfterPlanEvent
//     announces on AdjustRequested too). The design doc's §3 diagram
//     only drew the adjust-inside-plan case.
//  2. set_mode default while a plan is executing: SetMode stores
//     WorkflowNone unconditionally (main.go, the ModeDefault case)
//     and SetWorkflow clears exec state — the plan-execute reminder
//     dies with it. There IS an exit from plan-execute, and this
//     pins it (the reminder is the observable: in-cwd writes are
//     prefGate-safe under every pref, so no permission question
//     marks the transition).
//  3. session/cancel while the propose form is pending in plan mode:
//     the design promises the client is told the mode it landed in
//     (§5: non-answers "回到 default 模式，并通知客户端"). Whether the
//     queued current_mode_update survives the prompt loop's ctx exit
//     is exactly what this test checks empirically.
//
// Same sandbox rules as the first batch: real binary, httptest
// backend, temp SEEK_HOME/HOME, no keys, no network.

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// planExecSetupDefault is planExecSetup without the set_mode(plan):
// the session stays in default mode, so propose runs from the D3 path
// (default-mode propose).
func planExecSetupDefault(t *testing.T) (*acpChild, string, string) {
	t.Helper()
	workDir := t.TempDir()
	b := newPlanExecBackend(t)
	c := startACPChild(t, b.srv.URL, workDir, "SEEK_ACP_PERMISSION_TIMEOUT=5")
	sid := c.handshakeWithFormElicitation(t, workDir)
	return c, sid, workDir
}

// notify writes one JSON-RPC notification (no id) — session/cancel is
// a notification, not a request.
func (c *acpChild) notify(t *testing.T, method string, params any) {
	t.Helper()
	pb, _ := json.Marshal(params)
	line := `{"jsonrpc":"2.0","method":"` + method + `","params":` + string(pb) + "}\n"
	if _, err := c.stdin.Write([]byte(line)); err != nil {
		t.Fatalf("write %s: %v", method, err)
	}
}

// 1. default-mode propose answered with adjust: the workflow moves to
// plan-analyze and the wire announces plan (a mode the client did not
// pick — seek picked it, the spec's agent-initiated change).
func TestACPPlanExecFollowupE2E_AdjustFromDefaultAnnouncesPlan(t *testing.T) {
	c, sid, workDir := planExecSetupDefault(t)
	target := workDir + "/plan-e2e.txt"

	tr := c.drivePlanExecTurn(t, 4, sid, c.answerFormWith(t, "adjust"))
	if tr.stopReason != "end_turn" {
		t.Fatalf("stopReason = %q", tr.stopReason)
	}
	if strings.Join(tr.modeUpdates, ",") != "plan" {
		t.Fatalf("mode updates = %v, want exactly [plan] (adjust from default enters plan)", tr.modeUpdates)
	}
	if !tr.toolOutcome("plan mode: write is not allowed") {
		t.Fatalf("write was not denied after adjust-from-default:\n%s", strings.Join(tr.toolUpdates, "\n"))
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("plan-analyze wrote to disk (err=%v)", err)
	}
}

// 2. set_mode default mid-plan is the documented exit from
// plan-execute: SetMode stores WorkflowNone unconditionally and
// SetWorkflow clears exec state + grants. The observable is the
// plan-execute reminder: after approve it rides the next user message
// (the first batch pins that); after the client switches back to
// default it must be gone, and the wire ack must say default.
// (Writes inside cwd are prefGate-safe in every pref — permission.go
// treats in-cwd write/edit as not dangerous — so a permission question
// is NOT the observable here; the reminder is the state that set_mode
// actually resets.)
func TestACPPlanExecFollowupE2E_SetModeDefaultExitsPlanExecute(t *testing.T) {
	c, b, sid, target := planExecSetup(t, true)

	// Turn 1: approve → plan-execute, wire reads default, write lands.
	tr1 := c.drivePlanExecTurn(t, 4, sid, c.answerFormWith(t, "approve"))
	if !tr1.toolOutcome("wrote 14 bytes") {
		t.Fatalf("turn 1 write did not land:\n%s", strings.Join(tr1.toolUpdates, "\n"))
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("turn 1 file: %v", err)
	}

	// The client switches back to default between turns. SetMode
	// announces unconditionally, so this also confirms the wire ack.
	c.setMode(t, 6, sid, "default")

	// Turn 2: the identical propose short-circuits (duplicate), the
	// write lands (cwd-safe as always), but the user message must not
	// carry the plan-execute reminder any more.
	turn2 := b.count()
	tr2 := c.drivePlanExecTurn(t, 7, sid, nil)
	if strings.Join(tr2.modeUpdates, ",") != "" {
		t.Fatalf("mode updates = %v, want none (already default on the wire)", tr2.modeUpdates)
	}
	if !tr2.toolOutcome("wrote 14 bytes") {
		t.Fatalf("turn 2 write did not land:\n%s", strings.Join(tr2.toolUpdates, "\n"))
	}
	if uc := lastUserContent([]byte(b.body(turn2))); strings.Contains(uc, "[Mode: plan-execute") {
		t.Fatalf("plan-execute reminder survived set_mode default:\n%.400s", uc)
	}
}

// 3. session/cancel while the propose form is pending in plan mode:
// the turn cancels AND the client is told it landed back in default
// (§5's promise). If the queued mode update is swallowed by the
// prompt loop's ctx exit, this test says so.
func TestACPPlanExecFollowupE2E_CancelWhilePendingAnnouncesDefault(t *testing.T) {
	c, _, sid, _ := planExecSetup(t, true)

	c.rpc(t, 4, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []map[string]string{{"type": "text", "text": "按计划写文件"}},
	})
	var modeUpdates []string
	cancelled := false
	resp := c.waitWhere(t, "cancelled prompt response", 90*time.Second, func(m map[string]json.RawMessage) bool {
		if !cancelled && isElicitationCreate(m) {
			cancelled = true
			c.notify(t, "session/cancel", map[string]any{"sessionId": sid})
			return false // keep collecting — the mode update may trail
		}
		if rawEq(m["method"], "session/update") {
			var p struct {
				Update struct {
					Kind string `json:"sessionUpdate"`
					Mode string `json:"currentModeId"`
				} `json:"update"`
			}
			_ = json.Unmarshal(m["params"], &p)
			if p.Update.Kind == "current_mode_update" {
				modeUpdates = append(modeUpdates, p.Update.Mode)
			}
		}
		return rawEq(m["id"], "4")
	})
	var res struct {
		StopReason string `json:"stopReason"`
	}
	if err := json.Unmarshal(resp["result"], &res); err != nil {
		t.Fatalf("prompt response = %s (%v)", resp["result"], err)
	}
	if !cancelled {
		t.Fatal("propose form never appeared")
	}
	if res.StopReason != "cancelled" {
		t.Fatalf("stopReason = %q, want cancelled", res.StopReason)
	}
	if strings.Join(modeUpdates, ",") != "default" {
		t.Fatalf("mode updates after cancel = %v, want [default] (§5: the client is told the mode it landed in)", modeUpdates)
	}
}
