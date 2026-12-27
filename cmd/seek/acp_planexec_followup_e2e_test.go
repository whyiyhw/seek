package main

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

func TestACPPlanExecFollowupE2E_SetModeDefaultExitsPlanExecute(t *testing.T) {
	c, b, sid, target := planExecSetup(t, true)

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
