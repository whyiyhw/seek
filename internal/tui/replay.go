package tui

import (
	"strings"

	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// The result is suitable for direct stdout write BEFORE `tea.NewProgram`
// starts: the bytes go into the terminal's native scrollback as one batch, no
// per-message redraw cycles.
//
// Why pre-bubbletea: doing this from inside the Update loop (via tea.Println
// per message) triggers a full clear+reprint cycle for EACH message. Writing
// once to stdout before bubbletea takes over avoids the redraw loop entirely.
//
// Renderers (renderUserBlock / renderAssistantBlock / renderToolResultLine)
// are SHARED with the live commit path.
func renderReplayHistory(sess *session.Session, showReasoning bool, width int, style string) string {
	if sess == nil || len(sess.Messages) == 0 {
		return ""
	}

	// Build a markdown renderer once for the whole replay. newMarkdownRenderer
	// clamps width <20 up to 20, so width==0 (terminal size not known yet
	// at --resume time before NewProgram) still produces a usable renderer.
	md := newMarkdownRenderer(width, style)

	var lines []string
	// Maps ToolCallID to the call from the preceding assistant message; the
	// API never interleaves tool results from different assistant turns.
	var toolCallMap map[string]deepseek.ToolCall

	for _, msg := range sess.Messages {
		switch msg.Role {
		case deepseek.RoleSystem:
			continue
		case deepseek.RoleUser:
			switch kind := agent.MachineUserKind(msg); kind {
			case "":
			case agent.MachineToolImage:
				lines = append(lines, replayToolImageLines(msg.Content)...)
				continue
			default:
				lines = append(lines, renderMachineNote(string(kind), msg.Content))
				continue
			}
			toolCallMap = nil // new user turn resets tracking context
			// width=0 → no app-side wrap; renderUserBlock lets the
			// terminal wrap natively at whatever the user's current
			// width is.
			lines = append(lines, renderUserBlock(msg.Content, 0))
		case deepseek.RoleAssistant:
			// Index this assistant's tool calls by ID so subsequent
			// RoleTool messages can render name(args) → N bytes.
			toolCallMap = make(map[string]deepseek.ToolCall, len(msg.ToolCalls))
			for _, tc := range msg.ToolCalls {
				toolCallMap[tc.ID] = tc
			}
			if line := renderAssistantBlock(msg.Content, msg.ReasoningContent, showReasoning, width, md); line != "" {
				lines = append(lines, line)
			}
		case deepseek.RoleTool:
			// Session records no duration or token counts;
			// renderToolResultLine drops zero values.
			if tc, ok := toolCallMap[msg.ToolCallID]; ok {
				args := truncateOneLine(tc.Function.Arguments, 80)
				lines = append(lines, renderToolResultLine(tc.Function.Name, args, msg.Content, nil, 0, 0))
			}
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n")
}

// renderMachineNote is the muted one-liner for a user-role message seek wrote
// itself (agent.MachineUserKind): the live guidance line and every replayed
// machine turn share it, so none renders as `▌ you`.
func renderMachineNote(kind, content string) string {
	content, _, _ = strings.Cut(content, "\n\n[Mode: ")
	return styleMuted.Render("  ⚙ " + kind + ": " + truncateOneLine(content, 100))
}
