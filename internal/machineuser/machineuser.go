// Package machineuser recognizes machine-written user messages. Several seams
// append a USER-role message the human never typed — the wire has no other
// legal slot for "keep going", a guidance hint or injected context. Session
// readers (memory distill/dream, skill distill, titles, the suggester, export,
// TUI and ACP replay) must not take those for the human's words: the worst
// case is distill recording a guidance hint as a lasting user preference.
//
// The openings are wire format: change a writer's wording only by keeping the
// old opening recognized.
//
// It is a leaf (stdlib + pkg/deepseek only) so storage-side readers such as
// internal/session can use it: pkg/agent re-exports everything here, but
// importing pkg/agent from internal/session would close a test-time cycle
// (pkg/agent tests → internal/subagent → internal/session).
package machineuser

import (
	"strings"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

// Kind names which seam wrote a user-role message. The zero value
// means "the human wrote it" (or nothing recognizable did).
type Kind string

const (
	// ToolImage: read-vision's image message (IsToolImage).
	ToolImage Kind = "tool-image"
	// Continue: auto-continue and the empty-placeholder self-heal.
	Continue Kind = "auto-continue"
	// Truncation: the truncated-tool_calls resend notice.
	Truncation Kind = "truncation"
	// Guidance: a turn-boundary hint from internal/guidance.
	Guidance Kind = "guidance"
	// Context: a PrePrompt hook's Prepend <context> block (memory,
	// subagent notices, shell hooks).
	Context Kind = "context"
	// Compact: the /compact bootstrap summary turn.
	Compact Kind = "compact-summary"
	// CompactMidTurn: the continuation turn a mid-turn compaction writes
	// after the bootstrap pair (internal/compact.MidTurnContinue).
	CompactMidTurn Kind = "compact-midturn"
	// Goal: a /goal loop continuation directive.
	Goal Kind = "goal"
)

// The bracketed lead is what tells this apart from a human "continue".
const AutoContinueText = "[auto-continue] Continue from where you left off."

// autoContinueMarker is the recognized opening of AutoContinueText.
const autoContinueMarker = "[auto-continue]"

// TruncationNoticePrefix opens the truncated-tool_calls notice (pkg/agent/agent.go).
// Unchanged wording since c_7kco3z, so old sessions are recognized too.
const TruncationNoticePrefix = "上回合 tool_calls 被输出上限截断"

// The packages that write these texts import pkg/agent, so they cannot be imported here; each pins
// its writer against KindOf in its own tests.
const (
	// internal/guidance: the retry-loop rule. The failure-run rule is
	// "The last <N> tool calls all failed." (isFailureRunOpening).
	guidanceRetryOpening  = "You have issued this exact call "
	guidanceFailureLead   = "The last "
	guidanceFailureTail   = " tool calls all failed."
	compactOpening        = "Here is a summary of our earlier conversation. Continue from this context:\n\n"
	compactMidTurnOpening = "[compact: mid-turn] "
	// internal/goal.Continuation.
	goalOpening = "The goal is NOT yet met: "
)

// ACP's embedded resources (`<context type="file"` / `type="resource"`) are
// deliberately absent: they are part of the human's own prompt.
var contextOpenings = []string{"<context>\n", `<context source="`, `<context type="hook" `}

// KindOf reports which seam wrote m, or "" when m is not a
// user-role message or reads as the human's own words.
func KindOf(m deepseek.Message) Kind {
	if m.Role != deepseek.RoleUser {
		return ""
	}
	c := m.Content
	switch {
	case IsToolImage(m):
		return ToolImage
	case strings.HasPrefix(c, autoContinueMarker):
		return Continue
	case strings.HasPrefix(c, TruncationNoticePrefix):
		return Truncation
	case strings.HasPrefix(c, guidanceRetryOpening), isFailureRunOpening(c):
		return Guidance
	case strings.HasPrefix(c, compactOpening):
		return Compact
	case strings.HasPrefix(c, compactMidTurnOpening):
		return CompactMidTurn
	case strings.HasPrefix(c, goalOpening):
		return Goal
	}
	for _, p := range contextOpenings {
		if strings.HasPrefix(c, p) {
			return Context
		}
	}
	return ""
}

// Is reports whether m is a user-role message some
// seam appended, not something the human wrote. The single recognizer
// every session reader uses; see KindOf for the kinds.
func Is(m deepseek.Message) bool { return KindOf(m) != "" }

// isFailureRunOpening matches "The last <digits> tool calls all failed."
func isFailureRunOpening(c string) bool {
	rest, ok := strings.CutPrefix(c, guidanceFailureLead)
	if !ok {
		return false
	}
	n := 0
	for n < len(rest) && rest[n] >= '0' && rest[n] <= '9' {
		n++
	}
	return n > 0 && strings.HasPrefix(rest[n:], guidanceFailureTail)
}

// Wire format: ToolImageMarkerInfix tells a read-vision image message from a
// human attachment.
const ToolImageMarkerInfix = " — from "

// IsToolImage reports whether m is the user message read-vision appended
// after a tool batch, not something the human wrote. It holds after
// /model strips the images (WithoutImages): the Content is the record.
func IsToolImage(m deepseek.Message) bool {
	if m.Role != deepseek.RoleUser || !strings.HasPrefix(m.Content, "[image: ") {
		return false
	}
	first, _, _ := strings.Cut(m.Content, "\n")
	return strings.Contains(first, ToolImageMarkerInfix) && strings.Contains(first, ", attached natively")
}

// An unreadable marker yields "" so positions still match m.Images; the infix
// is searched from the right because a path may contain it.
func ToolImageCallIDs(m deepseek.Message) []string {
	if !IsToolImage(m) {
		return nil
	}
	var ids []string
	for _, line := range strings.Split(m.Content, "\n") {
		if !strings.HasPrefix(line, "[image: ") {
			continue
		}
		ids = append(ids, markerCallID(line))
	}
	return ids
}

func markerCallID(line string) string {
	i := strings.LastIndex(line, ToolImageMarkerInfix)
	if i < 0 {
		return ""
	}
	head, _, ok := strings.Cut(line[i+len(ToolImageMarkerInfix):], ", attached natively")
	if !ok {
		return ""
	}
	_, id, ok := strings.Cut(head, " ")
	if !ok || strings.ContainsAny(id, " ,") {
		return ""
	}
	return id
}
