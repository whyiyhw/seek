package agent

import "github.com/whyiyhw/seek/pkg/deepseek"

// Turn-boundary guidance. Hints are tail user messages (prefix cache) and skip
// turn 0. A hint must never extend a round, so none fires at the settle point.
// Policy lives in internal/guidance.

// ToolBrief is one settled tool call, as guidance sees it.
type ToolBrief struct {
	// Name is the tool's registered name.
	Name string
	// Args is the raw JSON the model produced (not canonicalised here;
	// a rule that needs canonical form calls tools.CanonicalArgs).
	Args string
	// Result is the final result text, reminder suffixes included.
	Result string
	// Err is set when the call failed; most failures are also folded into
	// Result with a prefix, so check both.
	Err error
}

// TurnBrief describes one finished turn for Guidance; TextChars counts
// assistant content only, not reasoning, and 0 means pure tool churn.
type TurnBrief struct {
	// Index is the turn that just finished (0-based, matching
	// TurnStart/TurnEnd).
	Index int
	// Tools are the calls that settled in it, in dispatch order. Empty
	// when the turn produced no tool calls.
	Tools []ToolBrief
	// TextChars is the length of the assistant's content for the turn.
	TextChars int
}

// Guidance is consulted once per turn boundary; "" means say nothing. It runs
// on the agent goroutine, so needs no locking but must not block.
type Guidance interface {
	Advise(b TurnBrief) string
}

// GuidanceNamer is an OPTIONAL sibling of Guidance naming the rule behind the
// last non-empty Advise; the value is pass-through only.
type GuidanceNamer interface {
	LastAdviceRule() string
}

// The mode reminder is appended like any user turn; session readers tell these
// from human text by the opening (MachineUserKind).
func guidanceText(text, modeLabel string, askTools bool) string {
	return text + modeReminderFor(modeLabel, askTools)
}

// Returns whether advice landed. Never call at the settle point: a hint there
// starts a new turn that qualifies again, forever.
func (a *Agent) commitGuidance(turn int, brief TurnBrief, out chan<- Event) bool {
	if a.cfg.Guidance == nil {
		return false
	}
	text := a.cfg.Guidance.Advise(brief)
	if text == "" {
		return false
	}
	rule := ""
	if n, ok := a.cfg.Guidance.(GuidanceNamer); ok {
		rule = n.LastAdviceRule()
	}
	msg := deepseek.Message{Role: deepseek.RoleUser, Content: guidanceText(text, a.cfg.ModeLabel, a.cfg.AskTools)}
	a.appendMessage(msg)
	out <- InjectedMessage{Index: turn, Message: msg, Source: InjectedSourceGuidance, Rule: rule}
	return true
}
