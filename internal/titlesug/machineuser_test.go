package titlesug

import (
	"strings"
	"testing"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

func TestOpeningTranscript_SkipsMachineUserMessages(t *testing.T) {
	got := openingTranscript([]deepseek.Message{
		{Role: deepseek.RoleUser, Content: "<context source=\"memory.soul\">\nSOUL\n</context>"},
		{Role: deepseek.RoleUser, Content: "continue"},
		{Role: deepseek.RoleUser, Content: "[auto-continue] Continue from where you left off."},
	})
	if strings.Contains(got, "SOUL") || strings.Contains(got, "auto-continue") {
		t.Fatalf("machine message leaked into the title input: %q", got)
	}
	if got != "User: continue" {
		t.Fatalf("title input = %q, want only the human's turn", got)
	}
}
