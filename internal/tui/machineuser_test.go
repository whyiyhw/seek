package tui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// Replay draws every machine-written user turn as a muted note, never a
// `▌ you` block; the guidance note is the same line the live event drew.
func TestRenderReplayHistory_MachineUserMessages(t *testing.T) {
	t.Parallel()
	const guidance = "The last 3 tool calls all failed. That is usually a sign the current approach is wrong."
	out := stripANSI(renderReplayHistory(sessionWith([]deepseek.Message{
		{Role: deepseek.RoleUser, Content: "fix it"},
		{Role: deepseek.RoleAssistant, Content: "working"},
		{Role: deepseek.RoleUser, Content: "[auto-continue] Continue from where you left off.\n\n[Mode: yolo — write, edit, and bash are unrestricted.]"},
		{Role: deepseek.RoleAssistant, Content: "still working"},
		{Role: deepseek.RoleUser, Content: guidance},
		{Role: deepseek.RoleUser, Content: "<context source=\"memory.soul\">\nprefers terse\n</context>"},
		{Role: deepseek.RoleUser, Content: "continue"},
	}), false, 0, ""))
	if n := strings.Count(out, "▌ you"); n != 2 {
		t.Fatalf("user blocks = %d, want 2 (\"fix it\" and the human's \"continue\"):\n%s", n, out)
	}
	for _, want := range []string{
		"⚙ auto-continue: [auto-continue] Continue from where you left off.",
		stripANSI(renderMachineNote(string(agent.MachineGuidance), guidance)),
		"⚙ context: <context source=\"memory.soul\">",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("replay lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "[Mode:") {
		t.Errorf("mode reminder leaked into a machine note:\n%s", out)
	}
}

// Persistence round-trip: a session saved before c_eegyfs (bare machine
// "continue") loads, repairs nothing, and replays it as the human's.
func TestReplay_OldStyleContinueRoundTrip(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	sess := session.New("deepseek-v4-flash", "/p", "sys", false, false)
	sess.Messages = []deepseek.Message{
		{Role: deepseek.RoleSystem, Content: "sys"},
		{Role: deepseek.RoleUser, Content: "fix it"},
		{Role: deepseek.RoleAssistant, Content: "half done"},
		{Role: deepseek.RoleUser, Content: "continue"},
		{Role: deepseek.RoleAssistant, Content: "done"},
	}
	if err := session.SaveTo(path, sess); err != nil {
		t.Fatal(err)
	}
	got, err := session.LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := got.Repair(); n != 0 {
		t.Errorf("Repair dropped %d messages from a healthy session", n)
	}
	if agent.IsMachineUserMessage(got.Messages[3]) {
		t.Errorf("old bare continue classified as machine: %+v", got.Messages[3])
	}
	if n := strings.Count(stripANSI(renderReplayHistory(got, false, 0, "")), "▌ you"); n != 2 {
		t.Errorf("user blocks = %d, want 2", n)
	}
}
