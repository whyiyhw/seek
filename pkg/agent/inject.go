package agent

// Queued user text is appended only after a tool batch's results are in
// history, never between tool_calls and results
// (docs/pitfalls/agent-loop/esc-mid-stream-poisoned-the-session-*).

import "strings"

import "github.com/whyiyhw/seek/pkg/deepseek"

const (
	// Caps one injected message; injected bytes are permanent history.
	maxInjectedBytes = 8192
	// maxPendingInjections caps how many messages may be queued for one
	// turn. Four covers "no wait", "use X instead", "also check Y"
	// without turning the turn boundary into a chat channel.
	maxPendingInjections = 4
)

// QueueUserMessage queues text for delivery at the next inference
// boundary of the in-flight Prompt. Returns false when no Prompt is
// running (nothing to inject into) or when a cap would be exceeded —
// the caller then falls back to its own queue/steer handling rather
// than silently dropping the text.
//
// Safe to call from a different goroutine than Prompt's (the TUI
// does); Prompt itself remains single-call-at-a-time per Agent.
func (a *Agent) QueueUserMessage(text string) bool {
	if a == nil || strings.TrimSpace(text) == "" || len(text) > maxInjectedBytes {
		return false
	}
	a.injectMu.Lock()
	defer a.injectMu.Unlock()
	if !a.injectActive || len(a.injectQueue) >= maxPendingInjections {
		return false
	}
	a.injectQueue = append(a.injectQueue, text)
	return true
}

// Call before the goroutine starts, so a racing queue attempt lands in this
// round or is rejected; clearing keeps messages for a cancelled turn from
// resurfacing.
func (a *Agent) beginTurnSession() {
	a.injectMu.Lock()
	a.injectActive = true
	a.injectQueue = nil
	a.injectMu.Unlock()
}

// endTurnSession clears the in-flight flag and discards anything still
// queued. Registered as a defer in PromptFiles so a late
// QueueUserMessage after the round returned reports false.
func (a *Agent) endTurnSession() {
	a.injectMu.Lock()
	a.injectActive = false
	a.injectQueue = nil
	a.injectMu.Unlock()
}

// Returns the raw texts committed. Call only where a tool batch's results are
// already in history: the top of an iteration with turn > 0, and the settle
// point.
func (a *Agent) commitInjected(turn int, out chan<- Event) []string {
	a.injectMu.Lock()
	pending := a.injectQueue
	a.injectQueue = nil
	a.injectMu.Unlock()
	if len(pending) == 0 {
		return nil
	}
	for _, text := range pending {
		msg := deepseek.Message{Role: deepseek.RoleUser, Content: text + a.ModeReminder()}
		a.appendMessage(msg)
		out <- InjectedMessage{Index: turn, Message: msg, Source: InjectedSourceUser}
	}
	return pending
}
