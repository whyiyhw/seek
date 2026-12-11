package skilldistill

import (
	"strings"
	"testing"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

func TestSkillDistill_SkipsMachineUserMessages(t *testing.T) {
	hist := []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "continue"},
		{Role: deepseek.RoleUser, Content: "[auto-continue] Continue from where you left off."},
		{Role: deepseek.RoleUser, Content: "The last 3 tool calls all failed. GUIDANCE"},
	}
	if g := MechanicalGate(hist); !strings.HasPrefix(g.Detail, "1 messages") {
		t.Fatalf("gate counted machine messages: %+v", g)
	}
	got := RenderTranscript(hist)
	if strings.Contains(got, "auto-continue") || strings.Contains(got, "GUIDANCE") {
		t.Fatalf("machine message leaked into the transcript: %q", got)
	}
	if !strings.Contains(got, "user: continue") {
		t.Fatalf("the human's \"continue\" was dropped: %q", got)
	}
}
