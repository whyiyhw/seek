package main

// acp_planexec_test.go — the in-process half of the ACP plan-execute
// wiring (docs/design/acp-plan-execute.md): the bridge hook, the wire
// mode mapping, per-session isolation of the substate, and the
// session/cancel revoke. The real-binary half is acp_planexec_e2e_test.go.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/pkg/agent"
)

// The hook sees every propose outcome, in the TUI's vocabulary, and a nil
// hook (the TUI lane) leaves the bridge's behaviour untouched.
func TestPlanBridge_SubstateHook(t *testing.T) {
	bridge, pol, _ := planBridgeFixture(t)
	pol.SetWorkflow(permission.WorkflowPlanAnalyze)

	// nil hook: the workflow is NOT the bridge's business (TUI path).
	bridge.Approved([]string{"a"}, false)
	if pol.Workflow() != permission.WorkflowPlanAnalyze {
		t.Fatalf("nil hook moved the workflow to %s", pol.Workflow())
	}

	var got []string
	bridge.SetSubstateHook(func(s string) {
		// Synchronous: the plan is already seeded when the hook runs, so
		// a client reading the plan update and the mode update together
		// never sees an approved mode with an empty plan.
		got = append(got, s)
	})
	bridge.Approved([]string{"a", "b"}, true)
	bridge.AdjustRequested("smaller")
	bridge.Cancelled()
	if want := []string{"execute", "analyze", ""}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("hook calls = %q, want %q", got, want)
	}
}

func TestACPWireModeAndLabel(t *testing.T) {
	cases := []struct {
		w            permission.Workflow
		wire, label  string
		modesCurrent string
	}{
		{permission.WorkflowNone, acp.ModeDefault, "", acp.ModeDefault},
		{permission.WorkflowPlanAnalyze, acp.ModePlan, "plan-analyze", acp.ModePlan},
		// D1=A: plan-execute reads as default on the wire.
		{permission.WorkflowPlanExecute, acp.ModeDefault, "plan-execute", acp.ModeDefault},
	}
	for _, c := range cases {
		if got := acpWireMode(c.w); got != c.wire {
			t.Errorf("acpWireMode(%s) = %q, want %q", c.w, got, c.wire)
		}
		if got := acpWorkflowLabel(c.w); got != c.label {
			t.Errorf("acpWorkflowLabel(%s) = %q, want %q", c.w, got, c.label)
		}
		if got := acpSessionModes(c.w).CurrentModeID; got != c.modesCurrent {
			t.Errorf("acpSessionModes(%s).current = %q, want %q", c.w, got, c.modesCurrent)
		}
	}
}

func TestACPModeAfterPlanEvent(t *testing.T) {
	cases := []struct {
		name   string
		ev     agent.Event
		w      permission.Workflow
		wire   string
		want   string
		wantOK bool
	}{
		{"approve from plan", agent.PlanProposalApproved{}, permission.WorkflowPlanExecute, acp.ModePlan, acp.ModeDefault, true},
		{"approve from default (D3)", agent.PlanProposalApproved{}, permission.WorkflowPlanExecute, acp.ModeDefault, "", false},
		{"adjust inside plan", agent.PlanProposalAdjustRequested{}, permission.WorkflowPlanAnalyze, acp.ModePlan, "", false},
		{"adjust from default", agent.PlanProposalAdjustRequested{}, permission.WorkflowPlanAnalyze, acp.ModeDefault, acp.ModePlan, true},
		{"cancel from plan", agent.PlanProposalCancelled{}, permission.WorkflowNone, acp.ModePlan, acp.ModeDefault, true},
		{"unrelated event", agent.MessageDelta{}, permission.WorkflowNone, acp.ModePlan, "", false},
	}
	for _, c := range cases {
		got, ok := acpModeAfterPlanEvent(c.ev, c.w, c.wire)
		if ok != c.wantOK || (ok && got != c.want) {
			t.Errorf("%s: got (%q,%v), want (%q,%v)", c.name, got, ok, c.want, c.wantOK)
		}
	}
}

// An approval in session A moves A's workflow + reminder only; B keeps
// its own, and A gets plan-execute back on re-activation.
func TestACPBackend_PlanExecute_SessionIsolated(t *testing.T) {
	b := multiBackend(t, multiSSE(t).URL)
	dirA, dirB := multiDir(t), multiDir(t)
	resA, _ := b.NewSession(acp.NewSessionParams{Cwd: dirA})
	resB, _ := b.NewSession(acp.NewSessionParams{Cwd: dirB})
	sA, sB := resA.SessionID, resB.SessionID
	if err := b.SetMode(acp.SetModeParams{SessionID: sA, ModeID: acp.ModePlan}); err != nil {
		t.Fatal(err)
	}

	runPrompt(t, b, sA, "alpha-one")
	b.applyPlanSubstate("execute") // what the propose hook does mid-turn
	runPrompt(t, b, sA, "alpha-two")
	if st := b.sessions[sA]; st.workflow != permission.WorkflowPlanExecute || st.modeLabel != "plan-execute" {
		t.Fatalf("A after approval = (%s, %q), want (plan-execute, plan-execute)", st.workflow, st.modeLabel)
	}
	if !strings.Contains(lastUser(b.sessions[sA]), "[Mode: plan-execute") {
		t.Fatalf("A's turn after approval lacks the plan-execute reminder: %q", lastUser(b.sessions[sA]))
	}

	runPrompt(t, b, sB, "beta-one")
	if w := b.policy.Workflow(); w != permission.WorkflowNone {
		t.Fatalf("B's turn ran under %s, want none (A's approval leaked)", w)
	}
	if strings.Contains(lastUser(b.sessions[sB]), "[Mode: plan") {
		t.Fatalf("B's turn carries a plan reminder: %q", lastUser(b.sessions[sB]))
	}

	runPrompt(t, b, sA, "alpha-three")
	if w := b.policy.Workflow(); w != permission.WorkflowPlanExecute {
		t.Fatalf("A re-activated under %s, want plan-execute", w)
	}
}

// lastUser is the newest user-role content in a session entry's history.
func lastUser(st *acpSession) string {
	u := userTexts(st.sess)
	if len(u) == 0 {
		return ""
	}
	return u[len(u)-1]
}

// session/cancel in the middle of a pre-approved step must disarm the
// gate (the TUI's Esc): the next prompt's writes go back to asking.
func TestACPBackend_CancelRevokesPreApproval(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select { // hang until the test is done or the client gives up
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); srv.Close() })
	b := multiBackend(t, srv.URL)
	res, _ := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})

	b.policy.SetWorkflow(permission.WorkflowPlanExecute)
	b.policy.SetPreApproved(true) // plan(start) of a batch-approved step
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan acp.PromptResult, 1)
	go func() {
		r, _ := b.Prompt(ctx, acp.PromptParams{
			SessionID: res.SessionID,
			Prompt:    []acp.ContentBlock{{Type: "text", Text: "mid-step"}},
		}, func(acp.SessionUpdate) {})
		done <- r
	}()
	time.Sleep(200 * time.Millisecond) // let the turn reach the upstream
	cancel()
	select {
	case r := <-done:
		if r.StopReason != acp.StopCancelled {
			t.Fatalf("stopReason = %q, want cancelled", r.StopReason)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("cancelled prompt did not return")
	}
	if b.policy.PreApproved() {
		t.Fatal("pre-approval survived session/cancel — the next prompt's writes would auto-pass")
	}
	if w := b.policy.Workflow(); w != permission.WorkflowPlanExecute {
		t.Fatalf("cancel moved the workflow to %s; only the step gate should drop", w)
	}
}
