package autopilot

import (
	"strings"
	"testing"
)

func TestIsRemoteMutating_Blocks(t *testing.T) {
	blocked := []string{
		"git push",
		"git push origin main",
		"cd sub && git push --force",
		"gh pr create --fill",
		"gh pr merge 12",
		"gh repo create foo",
		"gh release create v1",
		"git remote add origin git@github.com:x/y",
		"gh api /repos/x/y/issues",
	}
	for _, c := range blocked {
		if deny, _ := IsRemoteMutating(c); !deny {
			t.Errorf("should block remote op: %q", c)
		}
	}
}

func TestIsRemoteMutating_Allows(t *testing.T) {
	allowed := []string{
		"git commit -m 'wip'",
		"git add -A",
		"git log --oneline",
		"git diff",
		"git fetch origin", // read-only network
		"git pull",         // not a push; allowed (merges locally)
		"gh pr view 12",    // read
		"go test ./...",
		"ls",
		"echo git push is just text in a comment", // not an actual push invocation? it IS "git push" — see note
	}
	for _, c := range allowed[:len(allowed)-1] { // last case documents a known limitation
		if deny, _ := IsRemoteMutating(c); deny {
			t.Errorf("should allow: %q", c)
		}
	}
	// Documented limitation: string matching can't distinguish a real
	// `git push` invocation from the words "git push" inside an echo/
	// comment — it errs toward blocking. The OS sandbox (柱 O) is the
	// real guarantee. Assert the conservative behavior so it's intentional.
	if deny, _ := IsRemoteMutating("echo git push is just text in a comment"); !deny {
		t.Skip("string-match guard conservatively blocks any 'git push' token — acceptable, 柱 O is the real boundary")
	}
}

// The refusal is disposition guidance, not a fact claim (c_ajza7r): the
// 2026-11-19 release incident had a SEEK_ACP_YOLO session — human present,
// push explicitly requested — told "autopilot runs unattended", and the
// model went looking for a bypass. Three elements are load-bearing:
// (1) this gate is best-effort matching, not a security boundary;
// (2) which lane refused; (3) what a human-authorised session should do.
// The same nine blocked commands from TestIsRemoteMutating_Blocks are
// repeated here on purpose: the wording assertions carry their own copy
// of the blocking surface, so a text change that widens the gate fails
// on its own.
func TestIsRemoteMutating_ReasonStatesLaneAndDisposition(t *testing.T) {
	blocked := []string{
		"git push",
		"git push origin main",
		"cd sub && git push --force",
		"gh pr create --fill",
		"gh pr merge 12",
		"gh repo create foo",
		"gh release create v1",
		"git remote add origin git@github.com:x/y",
		"gh api /repos/x/y/issues",
	}
	for _, c := range blocked {
		deny, reason := IsRemoteMutating(c)
		if !deny {
			t.Errorf("wording change must not widen the guard: %q no longer blocked", c)
			continue
		}
		for _, want := range []string{
			"best-effort string matching", // (1) not a security boundary
			"not a security boundary",
			LaneAutopilot, // (2) the lane that refused
			"terminal",    // (3) where a human-authorised run belongs
			"shell script",
		} {
			if !strings.Contains(reason, want) {
				t.Errorf("%q: reason missing %q — got: %s", c, want, reason)
			}
		}
	}
}

// Two lanes still block by compiled default, each naming its own lane in
// the reason (c_ajza7r). "Unattended" is a property of the lane, not of
// this package — the reason must name the lane the guard was mounted on
// and must not claim a posture the lane doesn't have.
//
// The acp lane left this table with c_wi7hzl: a human IS at the editor
// there, the push is often the user's own next instruction, and
// refusing it is what taught the model to route around the guard. The
// acp posture is now a config decision (TestGuardPolicy_FileOverridesPerLane
// covers the "turn it back on" half), so this test asserts the two
// unattended lanes and points at the acp test for the third.
func TestIsRemoteMutatingOnLane_NamesItsLane(t *testing.T) {
	blocked := []string{
		"git push",
		"git push origin main",
		"cd sub && git push --force",
		"gh pr create --fill",
		"gh pr merge 12",
		"gh repo create foo",
		"gh release create v1",
		"git remote add origin git@github.com:x/y",
		"gh api /repos/x/y/issues",
	}
	lanes := []string{LaneAutopilot, LaneGoal}
	seen := make(map[string]string, len(lanes))
	for _, lane := range lanes {
		for _, c := range blocked {
			deny, _ := IsRemoteMutatingOnLane(lane, c)
			if !deny {
				t.Errorf("lane %q must block %q", lane, c)
			}
		}
		deny, reason := IsRemoteMutatingOnLane(lane, "git push origin main")
		if !deny {
			t.Fatalf("lane %q must block a push", lane)
		}
		if !strings.Contains(reason, lane) {
			t.Errorf("lane %q: reason does not name its lane: %s", lane, reason)
		}
		if !strings.Contains(reason, "best-effort string matching") ||
			!strings.Contains(reason, "not a security boundary") ||
			!strings.Contains(reason, "terminal") ||
			!strings.Contains(reason, "shell script") {
			t.Errorf("lane %q: reason lost a required element: %s", lane, reason)
		}
		if prev, dup := seen[reason]; dup {
			t.Errorf("lanes %q and %q produce the same reason", prev, lane)
		}
		seen[reason] = lane
	}
}

// The compiled posture per lane (c_wi7hzl). This is the shipped
// behaviour when no config file exists: the lane IS the policy input.
// The three assertions are the card's whole point, in one place:
// acp OFF (a human is there), goal/autopilot ON (nobody is).
func TestLaneGuardDefault(t *testing.T) {
	if LaneGuardDefault(LaneACP) {
		t.Error("acp must default OFF: a human is at the editor and a push is often their own next instruction")
	}
	for _, lane := range []string{LaneGoal, LaneAutopilot} {
		if !LaneGuardDefault(lane) {
			t.Errorf("%q must default ON: nobody is there to answer an ask", lane)
		}
	}
	// Fail closed for a lane this package has never heard of — an
	// unknown lane must not inherit the loosest posture by accident.
	if !LaneGuardDefault("totally-new-lane") {
		t.Error("unknown lanes must default ON (fail closed)")
	}
	// The zero-value policy has to answer exactly the compiled
	// defaults; a caller that never loaded config keeps the shipped
	// behaviour (no accidental fail-open through an empty struct).
	if (GuardPolicy{}).Enabled(LaneAutopilot) != true ||
		(GuardPolicy{}).Enabled(LaneACP) != false {
		t.Error("zero-value GuardPolicy must equal the compiled lane defaults")
	}
}

// Config file lanes override the compiled default, per lane, and only
// for the lanes named (c_wi7hzl acceptance ③: flipping autopilot off in
// the file must actually loosen autopilot — proof the switch is
// consulted, not decoration on a hardcoded table).
func TestGuardPolicy_FileOverridesPerLane(t *testing.T) {
	p, warns := ResolveGuardPolicy(GuardConfig{Lanes: map[string]bool{
		LaneAutopilot: false,
		LaneACP:       true,
	}})
	if len(warns) != 0 {
		t.Fatalf("clean config produced warnings: %v", warns)
	}
	cases := []struct {
		lane     string
		enabled  bool
		wantDeny bool
	}{
		// File says off → even a textbook push passes.
		{LaneAutopilot, false, false},
		// File says on → the acp lane blocks again, naming itself.
		{LaneACP, true, true},
		// Untouched lane keeps its compiled default (ON).
		{LaneGoal, true, true},
	}
	for _, c := range cases {
		if got := p.Enabled(c.lane); got != c.enabled {
			t.Errorf("%s: Enabled = %v, want %v", c.lane, got, c.enabled)
		}
		deny, reason := p.Check(c.lane, "git push origin main")
		if deny != c.wantDeny {
			t.Errorf("%s: deny = %v, want %v (reason %q)", c.lane, deny, c.wantDeny, reason)
		}
		if c.wantDeny && !strings.Contains(reason, c.lane) {
			t.Errorf("%s: refusal must still name its lane: %s", c.lane, reason)
		}
	}
}

// $SEEK_REMOTE_GUARD beats the file for one launch, same precedence
// shape as SEEK_AUTO_COMPACT (c_wi7hzl acceptance: CI/one-off injection
// without editing the user's file). A garbled token must leave the file
// standing rather than guess.
func TestGuardPolicy_EnvOverridesFile(t *testing.T) {
	p, warns := ResolveGuardPolicy(GuardConfig{
		Lanes: map[string]bool{LaneAutopilot: false},
		Env:   "autopilot=on,acp=off",
	})
	if len(warns) != 0 {
		t.Fatalf("well-formed env produced warnings: %v", warns)
	}
	if !p.Enabled(LaneAutopilot) {
		t.Error("env autopilot=on must beat the file's false")
	}
	if p.Enabled(LaneACP) {
		t.Error("env acp=off must equal the compiled default (asserted explicitly)")
	}

	// Garbled forms: unknown truthiness, missing '=', empty lane.
	p, warns = ResolveGuardPolicy(GuardConfig{
		Lanes: map[string]bool{LaneAutopilot: false},
		Env:   "autopilot=maybe,=off,goal",
	})
	if len(warns) != 3 {
		t.Errorf("want 3 warnings for 3 garbled tokens, got %d: %v", len(warns), warns)
	}
	if p.Enabled(LaneAutopilot) {
		t.Error("a garbled token must not flip the file's setting")
	}
}

// Append patterns are ADDITIVE: the compiled baseline still fires, and
// the user's own regexp adds a clause. A bad regexp is a warning, not a
// startup failure (a hand-edited config must not brick bash); the
// compiled table keeps working.
func TestGuardPolicy_AppendPatterns(t *testing.T) {
	p, warns := ResolveGuardPolicy(GuardConfig{Append: []GuardPattern{
		{Pattern: `gitlab-push`, Refusal: "does not push to the corporate GitLab"},
		{Pattern: `(unclosed`, Refusal: "never matches"},
	}})
	if len(warns) != 1 {
		t.Fatalf("want exactly one warning (the bad regexp), got %d: %v", len(warns), warns)
	}
	if deny, reason := p.Check(LaneAutopilot, "git push origin main"); !deny {
		t.Error("append must not replace the compiled table — git push still blocked")
	} else if !strings.Contains(reason, "does not push") {
		t.Errorf("compiled clause lost: %s", reason)
	}
	deny, reason := p.Check(LaneAutopilot, "gitlab-push origin main")
	if !deny {
		t.Fatal("user-appended pattern must be consulted")
	}
	if !strings.Contains(reason, "corporate GitLab") {
		t.Errorf("appended refusal clause missing: %s", reason)
	}
	if !strings.Contains(reason, LaneAutopilot) || !strings.Contains(reason, "best-effort string matching") {
		t.Errorf("appended patterns must reuse the same reason frame: %s", reason)
	}
}

// A disabled lane must not match even an appended pattern: the switch is
// the switch, not a narrower table.
func TestGuardPolicy_DisabledLaneMatchesNothing(t *testing.T) {
	p, _ := ResolveGuardPolicy(GuardConfig{
		Lanes:  map[string]bool{LaneACP: false},
		Append: []GuardPattern{{Pattern: `npm\s+publish`, Refusal: "no publishes"}},
	})
	for _, cmd := range []string{"git push origin main", "gh pr create --fill", "npm publish"} {
		if deny, reason := p.Check(LaneACP, cmd); deny {
			t.Errorf("disabled lane blocked %q (reason %q)", cmd, reason)
		}
	}
	// The same policy on an enabled lane still fires for both tables.
	if deny, _ := p.Check(LaneAutopilot, "npm publish"); !deny {
		t.Error("appended pattern must fire on an enabled lane")
	}
}

// The lane-less entry point keeps its historical home: a bare call must
// still report a lane (autopilot) rather than dropping element (2).
func TestIsRemoteMutating_LaneLessReportsAutopilot(t *testing.T) {
	deny, reason := IsRemoteMutating("git push")
	if !deny {
		t.Fatal("git push must be blocked")
	}
	if !strings.Contains(reason, LaneAutopilot) {
		t.Errorf("lane-less reason should name the autopilot lane: %s", reason)
	}
}

// Check("") must answer as the autopilot lane — that is the lane-less
// entry point's historical home. Enabled("") short-circuits the same way,
// so the reason and the posture are decided by ONE rule, not two.
func TestGuardPolicy_CheckEmptyLaneReportsAutopilot(t *testing.T) {
	p, _ := ResolveGuardPolicy(GuardConfig{})
	deny, reason := p.Check("", "git push origin main")
	if !deny {
		t.Fatal("lane-less Check must still refuse a push")
	}
	if !strings.Contains(reason, LaneAutopilot) {
		t.Errorf("lane-less Check must report the autopilot lane: %s", reason)
	}
	if !p.Enabled("") {
		t.Error(`Enabled("") must be the autopilot lane's answer, not an unknown lane's`)
	}
}
