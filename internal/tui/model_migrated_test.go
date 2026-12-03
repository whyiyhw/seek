package tui

// Model retirement (HTTP 410 ModelDeprecated) used to leave the TUI
// showing an id the gateway no longer serves: the status bar and the
// /model picker's "(current)" row kept naming the dead model while every
// request actually carried the replacement. agent.ModelMigrated is the
// notice that closes that gap.

import (
	"testing"

	"github.com/whyiyhw/seek/pkg/agent"
)

// TestApplyAgentEvent_ModelMigrated_FollowsTheSwap: the event must update
// the displayed model, tell the host (whose SetModel lands it in the
// saved session header), and print one muted line explaining why.
func TestApplyAgentEvent_ModelMigrated_FollowsTheSwap(t *testing.T) {
	t.Parallel()
	fa := newFakeAgent()
	var host []string
	m := testModel().WithAgent(fa).BuildPtr()
	m.opts.SetModel = func(s string) { host = append(host, s) }

	cmds := m.applyAgentEvent(agent.ModelMigrated{
		From:   "longcat-2.5-free",
		To:     "longcat-2.5",
		Reason: "Model longcat-2.5-free has been deprecated. Use longcat-2.5 instead.",
	})

	if m.opts.Model != "longcat-2.5" {
		t.Errorf("opts.Model = %q, want the replacement", m.opts.Model)
	}
	if len(host) != 1 || host[0] != "longcat-2.5" {
		t.Errorf("host SetModel calls = %v, want exactly the replacement", host)
	}
	if len(cmds) != 1 {
		t.Fatalf("commands = %d, want one scrollback line", len(cmds))
	}
	if m.lastErr != nil {
		t.Error("a retirement notice is not an error and must not latch lastErr")
	}
}

// TestApplyAgentEvent_ModelMigrated_NoReason: a gateway that names no
// reason still migrates; the line simply drops the parenthetical.
func TestApplyAgentEvent_ModelMigrated_NoReason(t *testing.T) {
	t.Parallel()
	m := testModel().BuildPtr()
	if cmds := m.applyAgentEvent(agent.ModelMigrated{From: "a", To: "b"}); len(cmds) != 1 {
		t.Errorf("commands = %d, want one scrollback line", len(cmds))
	}
	if m.opts.Model != "b" {
		t.Errorf("opts.Model = %q, want b", m.opts.Model)
	}
}

// TestMigratedReason is the presenter helper: empty stays empty, a long
// provider message is clipped to one line.
func TestMigratedReason(t *testing.T) {
	t.Parallel()
	if got := migratedReason("  "); got != "" {
		t.Errorf("migratedReason(blank) = %q, want empty", got)
	}
	if got := migratedReason("use b"); got != " (use b)" {
		t.Errorf("migratedReason = %q, want a parenthetical", got)
	}
	long := make([]byte, 400)
	for i := range long {
		long[i] = 'x'
	}
	if got := migratedReason(string(long)); len(got) > 130 {
		t.Errorf("migratedReason did not clip: %d chars", len(got))
	}
}
