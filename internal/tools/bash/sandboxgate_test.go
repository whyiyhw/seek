package bash

import (
	"testing"

	"github.com/whyiyhw/seek/internal/permission"
)

// TestYoloSandboxGate_GatesOnLivePreference proves the gate is a function of
// the LIVE posture, not of a startup snapshot (card c_5hdekz): the same tool
// value must stop confining the moment the policy leaves yolo, and start
// again when it returns. The TUI's /yolo toggle is exactly this transition.
func TestYoloSandboxGate_GatesOnLivePreference(t *testing.T) {
	p, err := permission.New(t.TempDir(), permission.PrefYolo)
	if err != nil {
		t.Fatal(err)
	}
	tool := New(p).WithSandboxGate(YoloSandboxGate(p))

	opt := tool.sandboxOptions()
	if opt == nil {
		t.Fatal("yolo posture must confine")
	}
	if len(opt.WritableDirs) != 1 || opt.WritableDirs[0] != p.CWD() {
		t.Fatalf("writable set = %v, want the policy cwd %q", opt.WritableDirs, p.CWD())
	}
	if !opt.AllowNetwork {
		t.Fatal("yolo sandbox must keep network: this card confines writes only")
	}

	// A session with a human watching (ask) is NOT jailed: confinement here
	// is a yolo-lane property, and silently jailing a watched session would
	// deny writes the human is right there to approve.
	p.SetPref(permission.PrefAsk)
	if opt := tool.sandboxOptions(); opt != nil {
		t.Fatalf("an ask session must not be jailed, got %+v", opt)
	}

	p.SetPref(permission.PrefYolo)
	if opt := tool.sandboxOptions(); opt == nil {
		t.Fatal("/yolo switched on but the gate still reports no jail")
	}
}

// The writable set follows the policy's cwd, so the ACP lane's Reanchor
// (session/new hands the real project root to an already-built tool) moves
// the jail with the session instead of pinning it to the daemon's cwd.
func TestYoloSandboxGate_FollowsReanchor(t *testing.T) {
	first := t.TempDir()
	p, err := permission.New(first, permission.PrefYolo)
	if err != nil {
		t.Fatal(err)
	}
	tool := New(p).WithSandboxGate(YoloSandboxGate(p))
	if got := tool.sandboxOptions(); got == nil || got.WritableDirs[0] != p.CWD() {
		t.Fatalf("first cwd not honoured: %+v", got)
	}

	second := t.TempDir()
	if err := p.Reanchor(second); err != nil {
		t.Fatal(err)
	}
	got := tool.sandboxOptions()
	if got == nil {
		t.Fatal("jail lost after re-anchor")
	}
	if got.WritableDirs[0] != p.CWD() {
		t.Fatalf("jail still rooted at %q after re-anchor to %q", got.WritableDirs[0], p.CWD())
	}
}

// A nil policy must decline rather than produce a jail nobody owns.
func TestYoloSandboxGate_NilPolicyDeclines(t *testing.T) {
	if opt := YoloSandboxGate(nil)(); opt != nil {
		t.Fatalf("nil policy must not produce a jail, got %+v", opt)
	}
}

// The gate must feed the denial attribution the SAME options the argv was
// built from (bash.go resolves it once per call). Asserted on the
// classifier, the single place both execution paths funnel through.
func TestYoloSandboxGate_AttributionUsesTheResolvedJail(t *testing.T) {
	p, err := permission.New(t.TempDir(), permission.PrefYolo)
	if err != nil {
		t.Fatal(err)
	}
	opt := YoloSandboxGate(p)()
	if opt == nil {
		t.Fatal("precondition: yolo must confine")
	}
	if diag, _ := diagnoseSandbox(opt, 1, denialText(t)); diag != sandboxDiagDenied {
		t.Fatal("a gated denial must be attributed to the sandbox")
	}
	if diag, _ := diagnoseSandbox(nil, 1, denialText(t)); diag != sandboxDiagNone {
		t.Fatal("an unconfined command must never be blamed on the sandbox")
	}
	if diag, _ := diagnoseSandbox(opt, 0, "fine"); diag != sandboxDiagNone {
		t.Fatal("a successful command must not be diagnosed at all")
	}
}
