package agent

// Machine-written user messages (card c_eegyfs). Several seams append a
// USER-role message the human never typed — the wire has no other legal
// slot for "keep going", a guidance hint or injected context. Session
// readers (memory distill/dream, skill distill, titles, the suggester,
// export, TUI and ACP replay) must not take those for the human's words:
// the worst case is distill recording a guidance hint as a lasting user
// preference.
//
// No new state: the kind is folded from Content alone (AGENTS.md
// "reconstruct state from the transcript"), so schema_version stays 3 and
// old sessions are classified with no migration. Every recognizer keys on
// the message's OPENING bytes, so the mode-reminder / workflow suffixes
// (and any future suffix) never matter. The openings are wire format:
// change a writer's wording only by keeping the old opening recognized.
//
// Known limitation: before this card the auto-continue and placeholder
// self-heal wrote a bare "continue", byte-identical to a human typing it.
// Those old messages stay counted as human; only messages written since
// carry autoContinueText.

import (
	"strings"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

// MachineKind names which seam wrote a user-role message. The zero value
// means "the human wrote it" (or nothing recognizable did).
type MachineKind string

const (
	// MachineToolImage: read-vision's image message (IsToolImageMessage).
	MachineToolImage MachineKind = "tool-image"
	// MachineContinue: auto-continue and the empty-placeholder self-heal.
	MachineContinue MachineKind = "auto-continue"
	// MachineTruncation: the truncated-tool_calls resend notice.
	MachineTruncation MachineKind = "truncation"
	// MachineGuidance: a turn-boundary hint from internal/guidance.
	MachineGuidance MachineKind = "guidance"
	// MachineContext: a PrePrompt hook's Prepend <context> block (memory,
	// subagent notices, shell hooks).
	MachineContext MachineKind = "context"
	// MachineCompact: the /compact bootstrap summary turn.
	MachineCompact MachineKind = "compact-summary"
	// MachineGoal: a /goal loop continuation directive.
	MachineGoal MachineKind = "goal"
)

// autoContinueText is what the agent appends to keep a round going
// without the human (AutoContinue, placeholder self-heal). The bracketed
// lead is the same family as the other in-band markers ("[plan: …]",
// "[image: …]") and what tells it from a human "continue"; the rest
// still reads to the model as plain "keep going".
const autoContinueText = "[auto-continue] Continue from where you left off."

// autoContinueMarker is the recognized opening of autoContinueText.
const autoContinueMarker = "[auto-continue]"

// truncationNoticePrefix opens the truncated-tool_calls notice (agent.go).
// Unchanged wording since c_7kco3z, so old sessions are recognized too.
const truncationNoticePrefix = "上回合 tool_calls 被输出上限截断"

// Openings owned by other packages. pkg/agent cannot import them (they
// import pkg/agent), so each owner pins its writer against
// MachineUserKind in its own tests — a reworded writer fails there
// instead of silently turning into "the human".
const (
	// internal/guidance: the retry-loop rule. The failure-run rule is
	// "The last <N> tool calls all failed." (isFailureRunOpening).
	guidanceRetryOpening = "You have issued this exact call "
	guidanceFailureLead  = "The last "
	guidanceFailureTail  = " tool calls all failed."
	// internal/compact.BootstrapUserPrefix.
	compactOpening = "Here is a summary of our earlier conversation. Continue from this context:\n\n"
	// internal/goal.Continuation.
	goalOpening = "The goal is NOT yet met: "
)

// contextOpenings are the Prepend envelopes seek's own hooks write:
// subagent notices ("<context>\n"), memory (`<context source="…">`) and
// shell hooks (`<context type="hook" …>`). ACP's embedded resources
// (`<context type="file"` / `type="resource"`) are deliberately absent:
// they ride INSIDE the human's own prompt — a file the human attached.
var contextOpenings = []string{"<context>\n", `<context source="`, `<context type="hook" `}

// MachineUserKind reports which seam wrote m, or "" when m is not a
// user-role message or reads as the human's own words.
func MachineUserKind(m deepseek.Message) MachineKind {
	if m.Role != deepseek.RoleUser {
		return ""
	}
	c := m.Content
	switch {
	case IsToolImageMessage(m):
		return MachineToolImage
	case strings.HasPrefix(c, autoContinueMarker):
		return MachineContinue
	case strings.HasPrefix(c, truncationNoticePrefix):
		return MachineTruncation
	case strings.HasPrefix(c, guidanceRetryOpening), isFailureRunOpening(c):
		return MachineGuidance
	case strings.HasPrefix(c, compactOpening):
		return MachineCompact
	case strings.HasPrefix(c, goalOpening):
		return MachineGoal
	}
	for _, p := range contextOpenings {
		if strings.HasPrefix(c, p) {
			return MachineContext
		}
	}
	return ""
}

// IsMachineUserMessage reports whether m is a user-role message some
// seam appended, not something the human wrote. The single recognizer
// every session reader uses; see MachineUserKind for the kinds.
func IsMachineUserMessage(m deepseek.Message) bool { return MachineUserKind(m) != "" }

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
