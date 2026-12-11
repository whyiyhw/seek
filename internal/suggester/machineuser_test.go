package suggester

import (
	"testing"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

// Machine turns (auto-continue, guidance) are not human turns: the
// 2-turn window reaches back past them; a human "continue" still counts.
func TestPredictionSuffix_SkipsMachineUserMessages(t *testing.T) {
	msgs := []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "q1"},
		{Role: deepseek.RoleAssistant, Content: "a1"},
		{Role: deepseek.RoleUser, Content: "continue"},
		{Role: deepseek.RoleAssistant, Content: "a2"},
		{Role: deepseek.RoleUser, Content: "[auto-continue] Continue from where you left off."},
		{Role: deepseek.RoleAssistant, Content: "a3"},
		{Role: deepseek.RoleUser, Content: "The last 3 tool calls all failed."},
		{Role: deepseek.RoleAssistant, Content: "a4"},
	}
	if got := predictionSuffix(msgs, 2); got[0].Content != "q1" {
		t.Fatalf("window starts at %q, want q1 (two human turns back)", got[0].Content)
	}
}
