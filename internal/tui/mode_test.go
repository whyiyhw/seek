package tui

import (
	"testing"

	"github.com/whyiyhw/seek/pkg/agent"
)

// substateHostRecorder captures SetPlanSubstate callback firings so
// tests can assert host notifications, not just in-model state.
type substateHostRecorder struct {
	calls []string
}

func (r *substateHostRecorder) capture() func(string) {
	return func(s string) { r.calls = append(r.calls, s) }
}

func TestCycleMode_AskToPlanSetsAnalyzeSubstate(t *testing.T) {
	t.Parallel()

	rec := &substateHostRecorder{}
	m := testModel().WithCustomState(func(m *Model) {
		m.opts.SetPlanSubstate = rec.capture()
	}).BuildPtr()

	m.cycleMode()

	if !m.opts.Plan {
		t.Fatalf("Ask → Plan: Plan must be true, got %v", m.opts.Plan)
	}
	if m.opts.PlanSubstate != "analyze" {
		t.Errorf("PlanSubstate = %q, want %q (cmdPlan / cycleMode parity, PRD §2.1)",
			m.opts.PlanSubstate, "analyze")
	}
	if len(rec.calls) != 1 || rec.calls[0] != "analyze" {
		t.Errorf("SetPlanSubstate host callback should fire once with %q, got %v",
			"analyze", rec.calls)
	}
}

func TestCycleMode_PlanToYoloClearsSubstate(t *testing.T) {
	t.Parallel()

	rec := &substateHostRecorder{}
	m := testModel().WithPlan().WithCustomState(func(m *Model) {
		m.opts.PlanSubstate = "execute" // post-propose-tool state
		m.opts.SetPlanSubstate = rec.capture()
	}).BuildPtr()

	m.cycleMode()

	if !m.opts.Yolo || m.opts.Plan {
		t.Fatalf("Plan → Yolo: want Plan=false Yolo=true, got Plan=%v Yolo=%v",
			m.opts.Plan, m.opts.Yolo)
	}
	if m.opts.PlanSubstate != "" {
		t.Errorf("PlanSubstate must be cleared on Plan exit, got %q", m.opts.PlanSubstate)
	}
	// Host must be notified — without this, the host's permission
	// policy / reminder text stays in the execute state even though
	// the in-model field is cleared.
	if len(rec.calls) != 1 || rec.calls[0] != "" {
		t.Errorf("SetPlanSubstate host callback should fire once with %q, got %v",
			"", rec.calls)
	}
}

func TestCycleMode_YoloToAskClearsSubstate(t *testing.T) {
	t.Parallel()

	rec := &substateHostRecorder{}
	m := testModel().WithYolo().WithCustomState(func(m *Model) {
		// Synthetic leak: PlanSubstate left non-empty by some earlier
		// path. cycleMode must scrub it regardless of how it got there.
		m.opts.PlanSubstate = "analyze"
		m.opts.SetPlanSubstate = rec.capture()
	}).BuildPtr()

	m.cycleMode()

	if m.opts.Yolo || m.opts.Plan {
		t.Fatalf("Yolo → Ask: want Plan=false Yolo=false, got Plan=%v Yolo=%v",
			m.opts.Plan, m.opts.Yolo)
	}
	if m.opts.PlanSubstate != "" {
		t.Errorf("PlanSubstate must be cleared, got %q", m.opts.PlanSubstate)
	}
	if len(rec.calls) != 1 || rec.calls[0] != "" {
		t.Errorf("SetPlanSubstate host callback should fire once with %q, got %v",
			"", rec.calls)
	}
}

func TestCycleMode_NilHostCallbackTolerated(t *testing.T) {
	t.Parallel()

	// Default builder leaves SetPlanSubstate nil. Should not panic on
	// any of the three transitions.
	for _, start := range []string{"ask", "plan", "yolo"} {
		b := testModel()
		switch start {
		case "plan":
			b = b.WithPlan().WithCustomState(func(m *Model) { m.opts.PlanSubstate = "analyze" })
		case "yolo":
			b = b.WithYolo()
		}
		m := b.BuildPtr()
		m.cycleMode() // must not panic
	}
}

func TestCmdPlan_EntryStartsInAnalyze(t *testing.T) {
	t.Parallel()

	m := testModel().BuildPtr()

	cmdPlan(m, "")

	if !m.opts.Plan {
		t.Fatalf("cmdPlan should toggle Plan on, got Plan=%v", m.opts.Plan)
	}
	if m.opts.PlanSubstate != "analyze" {
		t.Errorf("PlanSubstate after /plan entry = %q, want %q",
			m.opts.PlanSubstate, "analyze")
	}
}

func TestCmdPlan_ExitClearsSubstate(t *testing.T) {
	t.Parallel()

	m := testModel().WithPlan().WithCustomState(func(m *Model) {
		m.opts.PlanSubstate = "execute"
	}).BuildPtr()

	cmdPlan(m, "")

	if m.opts.Plan {
		t.Fatalf("cmdPlan should toggle Plan off, got Plan=%v", m.opts.Plan)
	}
	if m.opts.PlanSubstate != "" {
		t.Errorf("PlanSubstate on /plan exit = %q, want empty", m.opts.PlanSubstate)
	}
}

func TestCmdNew_ResetsPlanSubstate(t *testing.T) {
	t.Parallel()

	// /clear needs RebuildAgent wired to attempt the swap; we hand it
	// a no-op stub that returns nil. The test isn't asserting on the
	// agent — only on the PlanSubstate field.
	m := testModel().WithPlan().WithCustomState(func(m *Model) {
		m.opts.PlanSubstate = "execute"
		m.opts.RebuildAgent = func() (*agent.Agent, error) { return nil, nil }
	}).BuildPtr()

	cmdNew(m, "")

	if m.opts.PlanSubstate != "" {
		t.Errorf("PlanSubstate after /clear = %q, want empty (fresh conversation)",
			m.opts.PlanSubstate)
	}
}
