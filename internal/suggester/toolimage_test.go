package suggester

import (
	"testing"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

// read-vision's image message is not a human turn: the 2-turn window
// still reaches back to the human's question.
func TestPredictionSuffix_SkipsToolImageMessage(t *testing.T) {
	msgs := []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "q1"},
		{Role: deepseek.RoleAssistant, Content: "a1"},
		{Role: deepseek.RoleUser, Content: "q2"},
		{Role: deepseek.RoleAssistant, ToolCalls: []deepseek.ToolCall{{ID: "c1"}}},
		{Role: deepseek.RoleTool, ToolCallID: "c1", Content: "x"},
		deepseek.Message{Role: deepseek.RoleUser, Content: "[image: /p/shot.png — from read c1, attached natively · 4x3 · 9 bytes]", Images: []deepseek.ImagePart{{Asset: "a.png"}}},
		{Role: deepseek.RoleAssistant, Content: "a2"},
	}
	if got := predictionSuffix(msgs, 2); got[0].Content != "q1" {
		t.Fatalf("window starts at %q", got[0].Content)
	}
}
