package main

import (
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/tools/bash"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// A cancelled tool call replays as failed with the annotation in
// rawOutput (c_ypfwjz): session/load must restage the same pair the live
// turn sent, otherwise a reload turns an interrupted command back into
// "completed" and the card reads as "it ran".
func TestACPReplay_CancelledToolCallIsFailed(t *testing.T) {
	msgs := []deepseek.Message{
		{Role: deepseek.RoleAssistant, ToolCalls: []deepseek.ToolCall{{
			ID: "c1", Type: "function",
			Function: deepseek.ToolCallFunc{Name: "bash", Arguments: `{"command":"sleep 60"}`},
		}}},
		{Role: deepseek.RoleTool, ToolCallID: "c1",
			Content: "$ sleep 60\n(exit=-1, elapsed=1.2s" + bash.CancelledAnnotation + ")\n"},
		{Role: deepseek.RoleAssistant, ToolCalls: []deepseek.ToolCall{{
			ID: "c2", Type: "function",
			Function: deepseek.ToolCallFunc{Name: "bash", Arguments: `{"command":"echo hi"}`},
		}}},
		{Role: deepseek.RoleTool, ToolCallID: "c2", Content: "$ echo hi\n(exit=0, elapsed=1ms)\nhi\n"},
	}
	ups := acpReplayUpdates("s", msgs, "/p", nil)

	var sawCancelled, sawCompleted bool
	for _, u := range ups {
		m, ok := u.Update.(map[string]any)
		if !ok || m["sessionUpdate"] != "tool_call_update" {
			continue
		}
		raw := m["rawOutput"].(map[string]any)["output"].(string)
		switch m["toolCallId"] {
		case "c1":
			if m["status"] != "failed" {
				t.Fatalf("cancelled call replayed as %v, want failed", m["status"])
			}
			if !strings.Contains(raw, "CANCELLED") {
				t.Fatalf("cancelled replay lost the annotation: %s", raw)
			}
			sawCancelled = true
		case "c2":
			if m["status"] != "completed" {
				t.Fatalf("an ordinary call replayed as %v, want completed", m["status"])
			}
			sawCompleted = true
		}
	}
	if !sawCancelled || !sawCompleted {
		t.Fatalf("replay missed one of the two calls (cancelled=%v completed=%v)", sawCancelled, sawCompleted)
	}
}
