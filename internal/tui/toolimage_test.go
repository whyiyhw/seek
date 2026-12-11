package tui

import (
	"strings"
	"testing"

	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// Replay draws read-vision's image message as muted lines, not a `▌ you`
// block, and they match what the live event drew.
func TestRenderReplayHistory_ToolImageMessage(t *testing.T) {
	t.Parallel()
	out := stripANSI(renderReplayHistory(sessionWith([]deepseek.Message{
		{Role: deepseek.RoleUser, Content: "look"},
		{Role: deepseek.RoleAssistant, ToolCalls: []deepseek.ToolCall{{ID: "c1", Function: deepseek.ToolCallFunc{Name: "read", Arguments: `{"path":"/p/shot.png"}`}}}},
		{Role: deepseek.RoleTool, ToolCallID: "c1", Content: "desc\n[image attached in the next message · 4x3]"},
		{Role: deepseek.RoleUser, Content: "[image: /p/shot.png — from read c1, attached natively · 4x3 · 2.0 KiB]\n\n[Mode: yolo]", Images: []deepseek.ImagePart{{Asset: "a.png"}}},
	}), false, 0, ""))
	if n := strings.Count(out, "▌ you"); n != 1 {
		t.Fatalf("the image message must not render as a user block (%d blocks):\n%s", n, out)
	}
	live := stripANSI(renderToolImageLine(toolImageSummary(agent.ToolImageAttached{Path: "/p/shot.png", Attached: true, Width: 4, Height: 3, Bytes: 2048})))
	if !strings.Contains(out, live) {
		t.Fatalf("replay line differs from live %q:\n%s", live, out)
	}
	if got := toolImageSummary(agent.ToolImageAttached{Reason: "the current model cannot view images"}); got != "image not attached: the current model cannot view images" {
		t.Errorf("not-attached summary %q", got)
	}
}
