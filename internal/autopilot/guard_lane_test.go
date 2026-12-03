package autopilot

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/tools/bash"
)

// The lane composition cmd/seek mounts on every unattended lane (goal /
// autopilot / SEEK_ACP_YOLO ACP, docs/prd/archive/feature-paseo-provider.md
// §3.3): a YOLO policy (no human to ask) + the no-remote guard. Yolo
// opens LOCAL edit/shell only — push/PR-class remote mutations stay
// blocked, double-insuring the drive cards' own "never push" rule.
func TestGuardedYoloBash_BlocksRemoteMutating(t *testing.T) {
	p, err := permission.New(t.TempDir(), permission.PrefYolo)
	if err != nil {
		t.Fatal(err)
	}
	tool := bash.New(p).WithDeny(IsRemoteMutating)

	for _, c := range []string{
		"git push",
		"git push origin main",
		"cd sub && git push --force",
		"gh pr create --fill",
	} {
		raw, _ := json.Marshal(bash.Args{Command: c})
		out, err := tool.Execute(context.Background(), raw)
		if err != nil {
			t.Fatalf("%q: deny must be a tool result, not a fatal error: %v", c, err)
		}
		// Guard fires before exec — the refusal must reach the model
		// as a blocked result carrying the reason (nothing runs).
		if !strings.Contains(out, "blocked") {
			t.Errorf("%q should be blocked by the guard, got: %q", c, out)
		}
	}
}

// The incident's regression guard (2026-11-19 v0.12.1): an ACP session
// with a human present was told it was unattended. The lane-bound guard
// must name the real lane and reach the model with the same Hint: shape
// the permission deny path uses (c_ajza7r).
//
// c_wi7hzl moved acp's COMPILED posture to OFF, so this test now configures
// the lane back on (the user-facing "keep the old strict behaviour"
// switch) — the wording contract is what it pins, and the wording only
// exists while the guard is mounted.
func TestGuardedYoloBash_ACPRefusalNamesLane(t *testing.T) {
	p, err := permission.New(t.TempDir(), permission.PrefYolo)
	if err != nil {
		t.Fatal(err)
	}
	policy, warns := ResolveGuardPolicy(GuardConfig{Lanes: map[string]bool{LaneACP: true}})
	if len(warns) != 0 {
		t.Fatalf("opt-in config produced warnings: %v", warns)
	}
	tool := bash.New(p).WithDeny(func(cmd string) (bool, string) {
		return policy.Check(LaneACP, cmd)
	})

	raw, _ := json.Marshal(bash.Args{Command: "git push origin main"})
	out, err := tool.Execute(context.Background(), raw)
	if err != nil {
		t.Fatalf("deny must be a tool result, not a fatal error: %v", err)
	}
	if !strings.HasPrefix(out, "[bash: blocked — ") {
		t.Errorf("blocked prefix is wire format and must not change: %q", out)
	}
	if !strings.Contains(out, LaneACP) {
		t.Errorf("ACP refusal must name the acp lane: %q", out)
	}
	if !strings.Contains(out, "\nHint: ") {
		t.Errorf("guard refusal must carry a Hint: line like the plan-analyze path: %q", out)
	}
	// The exact false claim that sent the model looking for a bypass.
	if strings.Contains(out, "unattended") {
		t.Errorf("refusal must not assert nobody is watching — the guard cannot know: %q", out)
	}
}

// c_wi7hzl's other half, at the tool level: with the shipped posture (no
// config at all) the acp lane is NOT guarded, so a push reaches the
// shell instead of the refusal. prove the mount point honours the
// policy rather than the lane label alone — a `git push` in a non-repo
// dir fails with git's own error, which is the proof the command RAN.
func TestGuardedYoloBash_ACPUnguardedByDefault(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX exec smoke (the marker is git's own 'not a git repository')")
	}
	p, err := permission.New(t.TempDir(), permission.PrefYolo)
	if err != nil {
		t.Fatal(err)
	}
	policy, warns := ResolveGuardPolicy(GuardConfig{})
	if len(warns) != 0 {
		t.Fatalf("shipped posture produced warnings: %v", warns)
	}
	guard := func(cmd string) (bool, string) {
		if !policy.Enabled(LaneACP) {
			return false, "" // what cmd/seek's guardFor does: nil when disabled
		}
		return policy.Check(LaneACP, cmd)
	}
	tool := bash.New(p).WithDeny(guard)

	raw, _ := json.Marshal(bash.Args{Command: "git push origin main"})
	out, err := tool.Execute(context.Background(), raw)
	if err != nil {
		t.Fatalf("unguarded command must not surface as a fatal error: %v", err)
	}
	if strings.Contains(out, "[bash: blocked") {
		t.Errorf("acp lane is unguarded by default since c_wi7hzl but the command was refused: %q", out)
	}
	if !strings.Contains(out, "not a git repository") {
		t.Errorf("the push should have REACHED git (proof it ran): %q", out)
	}
}

func TestGuardedYoloBash_AllowsLocal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX exec smoke; pattern-level allows (go test / git commit / ls) run on all platforms in guard_test.go")
	}
	p, err := permission.New(t.TempDir(), permission.PrefYolo)
	if err != nil {
		t.Fatal(err)
	}
	tool := bash.New(p).WithDeny(IsRemoteMutating)

	// One representative local command executes end-to-end (proves
	// non-matching commands pass through the guard to exec). The full
	// allow list is asserted at pattern level in guard_test.go —
	// actually running `go test` here would recurse, `git commit`
	// would need repo scaffolding for no extra signal.
	raw, _ := json.Marshal(bash.Args{Command: "ls"})
	out, err := tool.Execute(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "blocked") || !strings.Contains(out, "exit=0") {
		t.Errorf("`ls` should run normally under the guard, got: %q", out)
	}
}
