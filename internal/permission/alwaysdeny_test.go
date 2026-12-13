package permission

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// The per-Kind session denylist (ACP "reject_always") is a cached "no"
// to the approval prompt — alwaysAllow's mirror. These tests pin where it
// bites (exactly where askFn would have been consulted) and where it
// does not (workflow gates, preApproved steps, yolo, never-gated
// actions), plus its lifetime (dies on every posture change).

func TestAlwaysDeny_WinsOverAsk(t *testing.T) {
	p, _ := New(t.TempDir(), PrefAsk)
	askCalls := 0
	p.SetAskFn(func(Action) bool { askCalls++; return true }) // would allow

	p.SetAlwaysDeny(KindBash)
	err := p.Check(Action{Kind: KindBash, Command: "rm -rf build"})
	if !errors.Is(err, ErrDenied) {
		t.Fatalf("denied bash err = %v, want ErrDenied", err)
	}
	if askCalls != 0 {
		t.Errorf("askFn consulted %d times for a denied Kind — refusal must come BEFORE asking", askCalls)
	}
	// The text tells the model WHY so it stops retrying the Kind.
	if msg := err.Error(); !strings.Contains(msg, "for the rest of this session at the user's request") {
		t.Errorf("denial text = %q, want the session/user-request reason", msg)
	}
	// ...and how it lifts, so the model doesn't send the user off to
	// restart seek (c_f5pcen).
	if msg := err.Error(); !strings.Contains(msg, "by switching the permission mode; no restart is needed") {
		t.Errorf("denial text = %q, want how the user lifts it", msg)
	}
}

func TestAlwaysDeny_OtherKindsStillAsk(t *testing.T) {
	p, _ := New(t.TempDir(), PrefAsk)
	askCalls := 0
	p.SetAskFn(func(Action) bool { askCalls++; return true })

	p.SetAlwaysDeny(KindBash)
	outside := filepath.Join(t.TempDir(), "x.txt")
	if err := p.Check(Action{Kind: KindWrite, Path: outside}); err != nil {
		t.Fatalf("out-of-cwd write after deny(bash): %v", err)
	}
	if askCalls != 1 {
		t.Errorf("askFn calls = %d, want 1 (write must still be asked)", askCalls)
	}
}

// The denial replaces the ASK — it never widens what is gated: in-cwd
// writes and whitelisted read-only bash never prompted, so they still pass.
func TestAlwaysDeny_DoesNotGateWhatNeverAsked(t *testing.T) {
	root := t.TempDir()
	p, _ := New(root, PrefAsk)
	p.SetAskFn(func(Action) bool { t.Fatal("askFn must not be called"); return false })
	p.SetAlwaysDeny(KindWrite)
	p.SetAlwaysDeny(KindBash)
	p.SetAlwaysDeny(KindRead)

	if err := p.Check(Action{Kind: KindWrite, Path: filepath.Join(root, "in.go")}); err != nil {
		t.Errorf("in-cwd write after deny(write): %v (never asked, must not be gated)", err)
	}
	if err := p.Check(Action{Kind: KindRead, Path: filepath.Join(root, "in.go")}); err != nil {
		t.Errorf("in-cwd read after deny(read): %v", err)
	}
	if err := p.Check(Action{Kind: KindBash, Command: "go vet ./...", ReadOnly: true}); err != nil {
		t.Errorf("read-only bash after deny(bash): %v (ReadOnly short-circuit must keep its semantics)", err)
	}
	// ...while the out-of-cwd write (the one that WOULD ask) is refused.
	if err := p.Check(Action{Kind: KindWrite, Path: filepath.Join(t.TempDir(), "x")}); !errors.Is(err, ErrDenied) {
		t.Errorf("out-of-cwd write after deny(write) = %v, want ErrDenied", err)
	}
}

func TestAlwaysDeny_ClearedBySetPref(t *testing.T) {
	p, _ := New(t.TempDir(), PrefAsk)
	p.SetAlwaysDeny(KindBash)
	p.SetPref(PrefAsk) // any explicit posture change, even a no-op one
	if p.AlwaysDenied(KindBash) {
		t.Fatal("denial survived SetPref")
	}
	askCalls := 0
	p.SetAskFn(func(Action) bool { askCalls++; return true })
	if err := p.Check(Action{Kind: KindBash, Command: "ls"}); err != nil {
		t.Errorf("bash after SetPref cleared the denial: %v", err)
	}
	if askCalls != 1 {
		t.Errorf("askFn calls = %d, want 1 (prompt must be back)", askCalls)
	}
}

func TestAlwaysDeny_ClearedBySetWorkflow(t *testing.T) {
	p, _ := New(t.TempDir(), PrefAsk)
	p.SetAlwaysDeny(KindBash)
	p.SetWorkflow(WorkflowPlanExecute)
	if p.AlwaysDenied(KindBash) {
		t.Error("denial survived SetWorkflow")
	}
}

// Workflow runs first and PlanAnalyze stays terminal: a denied Kind that
// plan-analyze ALLOWS (an in-cwd read) still passes, and one it denies is
// denied with plan mode's own reason, not the session-deny text.
func TestAlwaysDeny_WorkflowFirst_PlanAnalyzeUnaffected(t *testing.T) {
	root := t.TempDir()
	p, _ := New(root, PrefAsk)
	p.SetWorkflow(WorkflowPlanAnalyze)
	p.SetAlwaysDeny(KindRead) // after the transition (which clears)
	p.SetAlwaysDeny(KindEdit)

	if err := p.Check(Action{Kind: KindRead, Path: filepath.Join(root, "a.go")}); err != nil {
		t.Errorf("plan-analyze in-cwd read with deny(read): %v (terminal workflow decides)", err)
	}
	err := p.Check(Action{Kind: KindEdit, Path: filepath.Join(root, "a.go")})
	if !errors.Is(err, ErrDenied) || !strings.Contains(err.Error(), "plan mode") {
		t.Errorf("plan-analyze edit = %v, want plan mode's own ErrDenied", err)
	}
}

// A preApproved plan-execute step is a workflow-level decision and still
// wins; the denial resumes the moment the step window closes.
func TestAlwaysDeny_PreApprovedStepStillWins(t *testing.T) {
	p, _ := New(t.TempDir(), PrefAsk)
	p.SetAskFn(func(Action) bool { t.Fatal("askFn must not be called"); return true })
	p.SetWorkflow(WorkflowPlanExecute)
	p.SetAlwaysDeny(KindBash) // e.g. answered between two steps

	p.SetPreApproved(true)
	if err := p.Check(Action{Kind: KindBash, Command: "go test ./..."}); err != nil {
		t.Errorf("preApproved bash with deny(bash): %v (step approval must win)", err)
	}
	p.SetPreApproved(false)
	if err := p.Check(Action{Kind: KindBash, Command: "go test ./..."}); !errors.Is(err, ErrDenied) {
		t.Errorf("bash outside the step window = %v, want the session denial", err)
	}
}

// Yolo never asks, so a cached "no" to the ask has nothing to replace.
// Reaching yolo goes through SetPref (which clears the list); the only
// coexistence is a restore after the pref — pin that yolo still allows.
func TestAlwaysDeny_YoloUnaffected(t *testing.T) {
	p, _ := New(t.TempDir(), PrefYolo)
	p.RestoreAlwaysDeny([]Kind{KindBash})
	if err := p.Check(Action{Kind: KindBash, Command: "make"}); err != nil {
		t.Errorf("yolo bash with a restored deny(bash): %v", err)
	}
}

// The later answer wins: a Kind is never both granted and denied.
func TestAlwaysDeny_LaterAnswerWins(t *testing.T) {
	p, _ := New(t.TempDir(), PrefAsk)
	p.SetAlwaysAllow(KindBash)
	p.SetAlwaysDeny(KindBash)
	if p.AlwaysAllowed(KindBash) || !p.AlwaysDenied(KindBash) {
		t.Fatal("deny after allow must evict the grant")
	}
	p.SetAlwaysAllow(KindBash)
	if !p.AlwaysAllowed(KindBash) || p.AlwaysDenied(KindBash) {
		t.Fatal("allow after deny must evict the denial")
	}
	p.RestoreAlwaysDeny([]Kind{KindBash})
	if p.AlwaysAllowed(KindBash) {
		t.Fatal("restored denial must evict the same-Kind grant")
	}
}

func TestAlwaysDeny_NotInheritedBySpawn(t *testing.T) {
	p, _ := New(t.TempDir(), PrefAsk)
	p.SetAlwaysDeny(KindBash)
	child, err := p.Spawn(t.TempDir(), Restriction{})
	if err != nil {
		t.Fatal(err)
	}
	if child.AlwaysDenied(KindBash) {
		t.Error("Spawn inherited the parent's alwaysDeny denial")
	}
}

func TestAlwaysDeny_SnapshotRestoreRoundTrip(t *testing.T) {
	p, _ := New(t.TempDir(), PrefAsk)
	p.SetAlwaysDeny(KindBash)
	p.SetAlwaysDeny(KindMemoryRemember)
	kinds := p.AlwaysDenyKinds()
	if len(kinds) != 2 {
		t.Fatalf("snapshot = %v, want both denied kinds", kinds)
	}
	p.SetWorkflow(WorkflowNone) // clears (the real switch path)
	p.RestoreAlwaysDeny(kinds)
	if !p.AlwaysDenied(KindBash) || !p.AlwaysDenied(KindMemoryRemember) || p.AlwaysDenied(KindWrite) {
		t.Fatalf("restore = %v, want exactly [bash memory_remember]", p.AlwaysDenyKinds())
	}
	p.RestoreAlwaysDeny(nil)
	if len(p.AlwaysDenyKinds()) != 0 {
		t.Fatal("nil restore must clear the denylist")
	}

	var nilP *Policy
	nilP.SetAlwaysDeny(KindBash) // must not panic
	nilP.RestoreAlwaysDeny([]Kind{KindBash})
	if nilP.AlwaysDenied(KindBash) || nilP.AlwaysDenyKinds() != nil {
		t.Error("nil policy reported a denial")
	}
}

// Concurrent deny + Check (+ the clearing transitions) must be race-free
// under -race: the ACP asker records the denial on the tool goroutine
// while other Checks and posture changes run.
func TestAlwaysDeny_ConcurrentDenyAndCheck(t *testing.T) {
	root := t.TempDir()
	p, _ := New(root, PrefAsk)
	p.SetAskFn(func(Action) bool { return true })
	outside := filepath.Join(t.TempDir(), "x")

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(4)
		go func() { defer wg.Done(); p.SetAlwaysDeny(KindWrite) }()
		go func() { defer wg.Done(); _ = p.Check(Action{Kind: KindWrite, Path: outside}) }()
		go func() { defer wg.Done(); _ = p.AlwaysDenyKinds() }()
		go func() { defer wg.Done(); p.SetPref(PrefAsk) }()
	}
	wg.Wait()
}
