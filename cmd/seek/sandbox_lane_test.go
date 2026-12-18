package main

import (
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/permission"
)

// TestResolveSandboxGate_DisabledIsNoOp pins the shipped posture: no
// `sandbox` section (or `"enabled": false`) wires NO gate at all, so every
// command the yolo lane runs stays exactly as it was before this card
// (card c_5hdekz).
func TestResolveSandboxGate_DisabledIsNoOp(t *testing.T) {
	p, err := permission.New(t.TempDir(), permission.PrefYolo)
	if err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []config.Config{
		{},                                 // no section
		{Sandbox: &config.SandboxConfig{}}, // present, disabled
		{Sandbox: &config.SandboxConfig{Enabled: false}},
	} {
		if gate, err := resolveSandboxGate(cfg, p, true); err != nil || gate != nil {
			t.Fatalf("disabled sandbox must resolve to (nil, nil), got (%v, %v)", gate != nil, err)
		}
	}
}

// TestResolveSandboxGate_FailIfUnavailable is the failIfUnavailable
// contract: `"enabled": true` on a host with no backend refuses startup
// instead of running the yolo lane unconfined — a security switch that can
// silently no-op is worse than no switch, because the user stops checking by
// hand. The refusal must name the platform and the remedy (that is what makes
// it actionable on a headless machine nobody is watching).
func TestResolveSandboxGate_FailIfUnavailable(t *testing.T) {
	p, err := permission.New(t.TempDir(), permission.PrefYolo)
	if err != nil {
		t.Fatal(err)
	}
	gate, err := resolveSandboxGate(config.Config{Sandbox: &config.SandboxConfig{Enabled: true}}, p, false)
	if err == nil {
		t.Fatal("enabled on a backend-less host must refuse startup, not degrade silently")
	}
	if gate != nil {
		t.Fatal("a refused startup must not hand back a gate")
	}
	for _, want := range []string{"sandbox.enabled", "remove"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal should contain %q so the fix is in the message: %v", want, err)
		}
	}
}

// TestResolveSandboxGate_EnabledWiresTheLiveGate: with a backend the gate
// exists and is the pref-driven one, i.e. it jails a yolo policy and declines
// for a watched (ask) policy at the SAME tool instance.
func TestResolveSandboxGate_EnabledWiresTheLiveGate(t *testing.T) {
	p, err := permission.New(t.TempDir(), permission.PrefYolo)
	if err != nil {
		t.Fatal(err)
	}
	gate, err := resolveSandboxGate(config.Config{Sandbox: &config.SandboxConfig{Enabled: true}}, p, true)
	if err != nil {
		t.Fatalf("enabled on a supported host must resolve cleanly: %v", err)
	}
	if gate == nil {
		t.Fatal("enabled + available must produce a gate")
	}
	opt := gate()
	if opt == nil {
		t.Fatal("the yolo policy must be confined")
	}
	if len(opt.WritableDirs) != 1 || opt.WritableDirs[0] != p.CWD() {
		t.Fatalf("writable set = %v, want the policy cwd %q", opt.WritableDirs, p.CWD())
	}
	if !opt.AllowNetwork {
		t.Fatal("this card confines writes only — network must stay open")
	}
	p.SetPref(permission.PrefAsk)
	if opt := gate(); opt != nil {
		t.Fatalf("an ask session must not be jailed, got %+v", opt)
	}
}
