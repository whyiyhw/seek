package main

// acp_load_axes_test.go — session/load starts from the LOADED session's
// permission axes, never the installed session's (c_zovzdr): before, a
// load copied the shared policy's workflow + always-allow/deny, so
// loading B while A sat in plan mode with a reject_always put B in plan
// mode with A's denial.

import (
	"path/filepath"
	"testing"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// axesFixture: session A in plan mode with a reject_always(bash) and an
// allow_always(write), both pulled back into A's entry by a turn end.
func axesFixture(t *testing.T) (*acpBackend, string) {
	t.Helper()
	b := multiBackend(t, multiSSE(t).URL)
	resA, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	sA := resA.SessionID
	if err := b.SetMode(acp.SetModeParams{SessionID: sA, ModeID: acp.ModePlan}); err != nil {
		t.Fatal(err)
	}
	runPrompt(t, b, sA, "alpha-one")
	b.policy.SetAlwaysDeny(permission.KindBash) // answered mid-turn in real life
	b.policy.SetAlwaysAllow(permission.KindWrite)
	runPrompt(t, b, sA, "alpha-two")
	if st := b.sessions[sA]; st.workflow != permission.WorkflowPlanAnalyze || len(st.denials) != 1 || len(st.grants) != 1 {
		t.Fatalf("fixture: A = (%s, grants %v, denials %v)", st.workflow, st.grants, st.denials)
	}
	return b, sA
}

func storedSession(t *testing.T, b *acpBackend, dir string) *session.Session {
	t.Helper()
	s := session.New(deepseek.ModelV41Flash, dir, "sys", false, false)
	s.Messages = []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "stored question"},
		{Role: deepseek.RoleAssistant, Content: "stored answer"},
	}
	if err := b.store.Save(s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestACPLoad_DoesNotInheritInstalledAxes(t *testing.T) {
	b, sA := axesFixture(t)
	stored := storedSession(t, b, multiDir(t))

	res, err := b.LoadSession(acp.LoadSessionParams{SessionID: stored.ID, Cwd: stored.CWD}, func(acp.SessionUpdate) {})
	if err != nil {
		t.Fatal(err)
	}
	if res.Modes == nil || res.Modes.CurrentModeID != acp.ModeDefault {
		t.Fatalf("load modes = %+v, want current=default (A's plan mode leaked)", res.Modes)
	}
	if w := b.policy.Workflow(); w != permission.WorkflowNone {
		t.Fatalf("policy after load = %s, want none", w)
	}
	if b.policy.AlwaysDenied(permission.KindBash) || len(b.policy.AlwaysAllowKinds()) != 0 {
		t.Fatalf("A's reject_always / allow_always leaked into the loaded session (allow=%v)", b.policy.AlwaysAllowKinds())
	}
	if st := b.sessions[stored.ID]; st.workflow != permission.WorkflowNone || st.grants != nil || st.denials != nil || st.modeLabel != "" {
		t.Fatalf("loaded entry = (%s, %v, %v, %q), want clean", st.workflow, st.grants, st.denials, st.modeLabel)
	}
	// The loaded session's own turn runs clean...
	runPrompt(t, b, stored.ID, "stored-continue")
	if b.policy.Workflow() != permission.WorkflowNone || b.policy.AlwaysDenied(permission.KindBash) {
		t.Fatal("loaded session's turn ran under A's axes")
	}
	// ...and A gets its own back on re-activation.
	runPrompt(t, b, sA, "alpha-three")
	if b.policy.Workflow() != permission.WorkflowPlanAnalyze || !b.policy.AlwaysDenied(permission.KindBash) {
		t.Fatalf("A lost its axes: workflow=%s denied(bash)=%v", b.policy.Workflow(), b.policy.AlwaysDenied(permission.KindBash))
	}
}

// Re-loading a conversation this process already holds keeps that
// conversation's own choices (same human, same session).
func TestACPLoad_ReloadKeepsOwnAxes(t *testing.T) {
	b, sA := axesFixture(t)
	stored := storedSession(t, b, multiDir(t))
	if _, err := b.LoadSession(acp.LoadSessionParams{SessionID: stored.ID, Cwd: stored.CWD}, func(acp.SessionUpdate) {}); err != nil {
		t.Fatal(err)
	}
	res, err := b.LoadSession(acp.LoadSessionParams{SessionID: sA, Cwd: b.sessions[sA].cwd}, func(acp.SessionUpdate) {})
	if err != nil {
		t.Fatal(err)
	}
	if res.Modes.CurrentModeID != acp.ModePlan || b.policy.Workflow() != permission.WorkflowPlanAnalyze {
		t.Fatalf("reload of A: modes=%s policy=%s, want plan", res.Modes.CurrentModeID, b.policy.Workflow())
	}
	if !b.policy.AlwaysDenied(permission.KindBash) {
		t.Fatal("reload of A dropped its own reject_always")
	}
}

// A detached load (cwd gone) is recorded clean too, never with the
// installed session's plan mode.
func TestACPLoad_DetachedDoesNotInheritWorkflow(t *testing.T) {
	b, _ := axesFixture(t)
	gone := filepath.Join(multiDir(t), "deleted-worktree")
	stored := storedSession(t, b, gone)
	res, err := b.LoadSession(acp.LoadSessionParams{SessionID: stored.ID, Cwd: gone}, func(acp.SessionUpdate) {})
	if err != nil {
		t.Fatal(err)
	}
	if res.Modes.CurrentModeID != acp.ModeDefault || b.sessions[stored.ID].workflow != permission.WorkflowNone {
		t.Fatalf("detached load: modes=%s entry=%s, want default/none", res.Modes.CurrentModeID, b.sessions[stored.ID].workflow)
	}
}
