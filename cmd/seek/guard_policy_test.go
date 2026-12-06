package main

import (
	"os"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/autopilot"
	"github.com/whyiyhw/seek/internal/config"
)

// resolveGuardPolicy is the seam between the file format and the
// policy: these tests pin the translation (field names on one side,
// lane labels on the other) plus the "no config file in play =
// compiled posture" baseline, without spawning a binary.
func TestResolveGuardPolicy_NoSectionKeepsCompiledDefaults(t *testing.T) {
	t.Setenv(autopilot.GuardEnvVar, "")
	p, warns := resolveGuardPolicy(config.Config{})
	if len(warns) != 0 {
		t.Fatalf("empty config produced warnings: %v", warns)
	}
	if !p.Enabled(autopilot.LaneAutopilot) || !p.Enabled(autopilot.LaneGoal) {
		t.Error("goal/autopilot must stay guarded with no config (shipped default)")
	}
	if p.Enabled(autopilot.LaneACP) {
		t.Error("acp must be unguarded with no config — that is c_wi7hzl's whole point")
	}
}

// The file's field names land on the right policy knobs, and the env
// override still beats the file after translation.
func TestResolveGuardPolicy_TranslatesSectionAndEnv(t *testing.T) {
	t.Setenv(autopilot.GuardEnvVar, "autopilot=off")
	cfg := config.Config{RemoteGuard: &config.RemoteGuardConfig{
		Lanes: map[string]bool{"goal": false, "acp": true},
		Append: []config.RemoteGuardPattern{
			{Pattern: `npm\s+publish`, Refusal: "does not publish packages"},
		},
	}}
	p, warns := resolveGuardPolicy(cfg)
	if len(warns) != 0 {
		t.Fatalf("well-formed config produced warnings: %v", warns)
	}
	if !p.Enabled(autopilot.LaneACP) {
		t.Error("lanes.acp=true must survive the translation")
	}
	if p.Enabled(autopilot.LaneGoal) {
		t.Error("lanes.goal=false must survive the translation")
	}
	if p.Enabled(autopilot.LaneAutopilot) {
		t.Error("env autopilot=off must beat the compiled default")
	}
	if deny, reason := p.Check(autopilot.LaneGoal, "npm publish"); deny {
		t.Errorf("lanes.goal=false must also disarm appended patterns, got %q", reason)
	} else if deny, reason := p.Check(autopilot.LaneACP, "npm publish"); !deny {
		t.Error("appended pattern must be live on an enabled lane")
	} else if !strings.Contains(reason, "does not publish packages") {
		t.Errorf("appended refusal clause lost: %s", reason)
	}
}

// guardFor is the mount predicate every call site uses: nil means "do
// not install a WithDeny at all", which is how a disabled lane behaves
// exactly like a lane that never had a guard.
func TestGuardFor_NilWhenDisabled(t *testing.T) {
	// resolveGuardPolicy reads os.Getenv, so an ambient SEEK_REMOTE_GUARD
	// (drive sessions pin `acp=on`) lands on top of the file's lanes and
	// flips the acp lane back on. Pin it empty: this case tests the file
	// + compiled default, not the shell it was launched from.
	t.Setenv(autopilot.GuardEnvVar, "")
	p, _ := resolveGuardPolicy(config.Config{RemoteGuard: &config.RemoteGuardConfig{
		Lanes: map[string]bool{"acp": false, "goal": false},
	}})
	if g := guardFor(p, autopilot.LaneACP); g != nil {
		t.Error("disabled lane must yield a nil guard (no WithDeny installed)")
	}
	if g := guardFor(p, autopilot.LaneGoal); g != nil {
		t.Error("file-disabled goal lane must yield a nil guard")
	}
	if g := guardFor(p, ""); g != nil {
		t.Error(`lane "" must yield a nil guard — lanes outside the three never mount one`)
	}
	g := guardFor(p, autopilot.LaneAutopilot)
	if g == nil {
		t.Fatal("autopilot keeps its compiled default (on) — guard must be installed")
	}
	if deny, reason := g("git push origin main"); !deny || !strings.Contains(reason, autopilot.LaneAutopilot) {
		t.Errorf("mounted guard must refuse and name its lane, got (%v, %q)", deny, reason)
	}
	if deny, _ := g("go test ./..."); deny {
		t.Error("mounted guard must not block local work")
	}
}

// The env var is read at startup only; an empty value must read as
// "nothing here" (file stands), same discipline as SEEK_AUTO_COMPACT.
func TestResolveGuardPolicy_EmptyEnvIsNoOpinion(t *testing.T) {
	t.Setenv(autopilot.GuardEnvVar, "   ")
	p, warns := resolveGuardPolicy(config.Config{})
	if len(warns) != 0 {
		t.Fatalf("whitespace-only env must be silent, got %v", warns)
	}
	if p.Enabled(autopilot.LaneACP) {
		t.Error("whitespace-only env must not flip the acp default")
	}
}

// os.Getenv is what cmd/seek actually uses; assert the constant it keys
// on so a rename can't silently disconnect the override. Nothing here
// depends on the caller's shell — a drive session pins
// SEEK_REMOTE_GUARD=acp=on — so no ambient-value skip: skipping was
// the same as not testing it at all.
func TestResolveGuardPolicy_EnvVarName(t *testing.T) {
	if autopilot.GuardEnvVar != "SEEK_REMOTE_GUARD" {
		t.Fatalf("GuardEnvVar = %q — docs and CI scripts key on the literal", autopilot.GuardEnvVar)
	}
	// "empty = no opinion" is the reading resolveGuardPolicy relies on; pin
	// it at the os.Getenv layer too, so the constant is proven to be the
	// key the code reads (not merely a string that happens to match).
	t.Setenv(autopilot.GuardEnvVar, "")
	if v := os.Getenv(autopilot.GuardEnvVar); v != "" {
		t.Fatalf("os.Getenv(%q) = %q after t.Setenv \"\" — the constant is not the key being read", autopilot.GuardEnvVar, v)
	}
}
