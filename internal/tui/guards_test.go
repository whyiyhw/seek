package tui

import (
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/cache"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

func TestCmdSetup_RefusesMidStream(t *testing.T) {
	t.Parallel()

	m := testModel().Streaming().BuildPtr()

	res := cmdSetup(m, "")

	if !strings.Contains(res.text, "wait") || !strings.Contains(res.text, "turn") {
		t.Errorf("expected 'wait for the current turn' notice, got %q", res.text)
	}
	if m.modelPickerOpen {
		t.Error("cmdSetup must NOT open the picker mid-stream")
	}
	if m.pickerPurpose == "setup-provider" {
		t.Error("cmdSetup must NOT set pickerPurpose mid-stream")
	}
}

func TestCmdSetup_OpensPickerWhenNotStreaming(t *testing.T) {
	t.Parallel()

	m := testModel().BuildPtr()

	cmdSetup(m, "")

	if !m.modelPickerOpen {
		t.Error("cmdSetup should open the model picker when not streaming")
	}
	if m.pickerPurpose != "setup-provider" {
		t.Errorf("pickerPurpose = %q, want %q", m.pickerPurpose, "setup-provider")
	}
}

// Only assistant messages can carry tool_calls (DeepSeek API contract).
func TestNew_TurnCountIgnoresNonAssistantToolCalls(t *testing.T) {
	t.Parallel()

	// Synthetic malformed session: a RoleUser message with a bogus
	// ToolCalls slice (shouldn't happen in practice, but the role
	// filter is what guards against malformed input on resume).
	sess := &session.Session{
		ID: "test",
		Messages: []deepseek.Message{
			{Role: deepseek.RoleUser, Content: "hi", ToolCalls: []deepseek.ToolCall{
				{Function: deepseek.ToolCallFunc{Name: "bogus"}}, // must NOT count
			}},
			{Role: deepseek.RoleAssistant, Content: "ok", ToolCalls: []deepseek.ToolCall{
				{Function: deepseek.ToolCallFunc{Name: "real1"}},
				{Function: deepseek.ToolCallFunc{Name: "real2"}},
			}},
			{Role: deepseek.RoleTool, Content: "result", ToolCalls: []deepseek.ToolCall{
				{Function: deepseek.ToolCallFunc{Name: "bogus2"}}, // must NOT count
			}},
		},
	}

	m := New(Options{
		Tracker: cache.New(),
		Model:   "deepseek-v4-flash",
		Session: sess,
	})

	if m.toolCalls != 2 {
		t.Errorf("toolCalls = %d, want 2 (only RoleAssistant's tool_calls should count; the RoleUser and RoleTool synthetic entries are malformed input)",
			m.toolCalls)
	}
	if m.turns != 1 {
		t.Errorf("turns = %d, want 1 (one assistant message)", m.turns)
	}
}

func TestNew_TurnCountCountsRealAssistantToolCalls(t *testing.T) {
	t.Parallel()

	sess := &session.Session{
		ID: "test",
		Messages: []deepseek.Message{
			{Role: deepseek.RoleUser, Content: "do stuff"},
			{Role: deepseek.RoleAssistant, ToolCalls: []deepseek.ToolCall{
				{Function: deepseek.ToolCallFunc{Name: "read"}},
			}},
			{Role: deepseek.RoleTool, Content: "file content"},
			{Role: deepseek.RoleAssistant, Content: "here you go", ToolCalls: []deepseek.ToolCall{
				{Function: deepseek.ToolCallFunc{Name: "edit"}},
				{Function: deepseek.ToolCallFunc{Name: "bash"}},
			}},
		},
	}

	m := New(Options{
		Tracker: cache.New(),
		Model:   "deepseek-v4-flash",
		Session: sess,
	})

	if m.toolCalls != 3 {
		t.Errorf("toolCalls = %d, want 3 (1 from first assistant + 2 from second)",
			m.toolCalls)
	}
	if m.turns != 2 {
		t.Errorf("turns = %d, want 2", m.turns)
	}
}
