package main

import (
	"testing"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

// Machine-written user turns never become user bubbles on ACP load; a
// human "continue" does.
func TestACPReplay_SkipsMachineUserMessages(t *testing.T) {
	ups := acpReplayUpdates("s", []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "continue"},
		{Role: deepseek.RoleUser, Content: "[auto-continue] Continue from where you left off."},
		{Role: deepseek.RoleUser, Content: "The last 3 tool calls all failed."},
		{Role: deepseek.RoleUser, Content: "<context>\n[agent: background done sub-sid=x]\n</context>"},
	}, "/p", nil)
	var texts []string
	for _, u := range ups {
		if m, ok := u.Update.(map[string]any); ok && m["sessionUpdate"] == "user_message_chunk" {
			texts = append(texts, m["content"].(map[string]any)["text"].(string))
		}
	}
	if len(texts) != 1 || texts[0] != "continue" {
		t.Fatalf("user chunks = %q, want only the human's \"continue\"", texts)
	}
}
