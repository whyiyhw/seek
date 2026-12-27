package agent

// docs/design/midturn-compact.md. The lane archives and resets (full history
// on disk first) and MUST answer CompactStart (Ready) and CompactCommit (Ack);
// a missing Ack blocks the round forever.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/whyiyhw/seek/internal/budget"
	"github.com/whyiyhw/seek/pkg/deepseek"
	"github.com/whyiyhw/seek/pkg/llm"
)

// MidTurnCompact arms mid-turn compaction. At resolves the configured
// trigger for a model (the lane's auto_compact resolver; <= 0 = off).
// SummariseTimeout bounds the summariser call (<= 0 = the default).
type MidTurnCompact struct {
	At               func(model string) int
	SummariseTimeout time.Duration
}

const (
	// midTurnMaxAttempts caps summariser calls per Prompt. Attempts, not
	// successes: a failing upstream must not be paid a full-history
	// request every round.
	midTurnMaxAttempts = 2
	// midTurnMinGap is the minimum number of model rounds between two
	// attempts in one Prompt.
	midTurnMinGap = 2
	// defaultMidTurnSummariseTimeout: a 400k-token summary took 54s in
	// the field (2026-12-18), so the turn-end path's 60s is too tight.
	defaultMidTurnSummariseTimeout = 120 * time.Second
)

// SetMidTurnCompact arms (non-nil) or disarms mid-turn compaction from the
// next Prompt. Not a Config field: Config is copied to every lane, and one not
// handling CompactCommit would block.
func (a *Agent) SetMidTurnCompact(c *MidTurnCompact) {
	a.mu.Lock()
	a.midTurn = c
	a.mu.Unlock()
}

func (a *Agent) midTurnConfig() *MidTurnCompact {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.midTurn
}

// historyLen is len(a.messages) under the lock — the loop reads it while a
// lane may be inside Reset during the CompactCommit handshake's aftermath.
func (a *Agent) historyLen() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return len(a.messages)
}

// midTurnState is one Prompt's mid-turn bookkeeping. nil-safe: a nil
// *midTurnState (or one with no config) is inert.
type midTurnState struct {
	cfg *MidTurnCompact
	// Index of the last tool round's assistant message, where the verbatim
	// tail starts; -1 = none. After a compaction it is rewritten relative to
	// the end of history.
	tailFrom      int
	attempts      int
	lastAttempt   int  // turn of the last attempt
	stopped       bool // a failure, or a tail too big to help: no more this Prompt
	justCompacted bool // the next reading judges whether compaction helped
	request       []string
	prompt        deepseek.Message // the prompt's user message, for its attachments
}

// userText is the prompt as PrePrompt hooks left it; prompt is the committed
// user message, whose images and files must outlive a compaction.
func newMidTurnState(cfg *MidTurnCompact, userText string, prompt deepseek.Message) *midTurnState {
	if cfg == nil || cfg.At == nil {
		return nil
	}
	return &midTurnState{cfg: cfg, tailFrom: -1, lastAttempt: -midTurnMinGap, request: []string{userText}, prompt: prompt}
}

// setTail records where the latest tool round's assistant message sits.
func (m *midTurnState) setTail(i int) {
	if m != nil {
		m.tailFrom = i
	}
}

func (m *midTurnState) addRequest(texts []string) {
	if m != nil {
		m.request = append(m.request, texts...)
	}
}

// requestText is what the human asked for in this Prompt: the prompt plus
// every message injected while it ran, in order.
func (m *midTurnState) requestText() string {
	var parts []string
	for _, t := range m.request {
		if t = strings.TrimSpace(t); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n\n")
}

// The configured trigger, capped to the window only when the window is known:
// the 128k fallback would compact a 1M model every turn. <= 0 = off.
func (a *Agent) midTurnThreshold(m *midTurnState) int {
	at := m.cfg.At(a.cfg.Model)
	if at <= 0 {
		return 0
	}
	if window, ok := budget.Known(a.cfg.Model); ok {
		at = min(at, window-a.turnMaxTokens()-rescueOutputReserve)
	}
	return max(at, 0)
}

// reading is this round's prompt+completion plus an estimate of the batch just
// appended, which usage cannot know yet.
func (a *Agent) midTurnAfterToolRound(ctx context.Context, out chan<- Event, m *midTurnState, turn int, usage deepseek.Usage, batch []deepseek.Message) {
	if m == nil || m.stopped || ctx.Err() != nil {
		return
	}
	at := a.midTurnThreshold(m)
	if at <= 0 {
		return
	}
	reading := usage.PromptTokens + usage.CompletionTokens + estimateTokens(batch)
	if m.justCompacted {
		// The first reading after a compaction: still over means the
		// carried state alone is too big — compacting again would only
		// pay for the same result.
		m.justCompacted = false
		if reading >= at {
			m.stopped = true
			return
		}
	}
	if reading < at || m.attempts >= midTurnMaxAttempts ||
		turn-m.lastAttempt < midTurnMinGap || turn >= a.cfg.MaxTurns-1 {
		return
	}
	a.midTurnCompact(ctx, out, m, turn, reading, at)
}

// midTurnOnOverflow is the fallback for a request the window rejected:
// compact, and let the caller re-issue the turn. Reports whether the
// history was compacted.
func (a *Agent) midTurnOnOverflow(ctx context.Context, out chan<- Event, m *midTurnState, turn int, err error) bool {
	if m == nil || m.stopped || m.justCompacted || m.attempts >= midTurnMaxAttempts ||
		ctx.Err() != nil || !isMainRequestOverflow(err) {
		return false
	}
	at := a.midTurnThreshold(m)
	if at <= 0 {
		return false
	}
	est := estimateTokens(a.Messages())
	// A 413 may be about bytes (attachments, proxy body limit) that compaction
	// cannot shrink, so compact only when the history is near the trigger.
	if !isContextOverflowError(err) && est < at/2 {
		return false
	}
	return a.midTurnCompact(ctx, out, m, turn, est, at)
}

// A size rejection of a main request: 413, or a 400 worded as overflow. Status
// is checked because a false positive costs a lossy compaction.
func isMainRequestOverflow(err error) bool {
	if err == nil {
		return false
	}
	status := llm.HTTPStatusOf(err)
	var apiErr *deepseek.APIError
	if errors.As(err, &apiErr) {
		status = apiErr.StatusCode
	}
	return status == 413 || status == 400 && isContextOverflowError(err)
}

// Reports whether the history was compacted; any failure stops further
// attempts this Prompt and the round continues uncompacted.
func (a *Agent) midTurnCompact(ctx context.Context, out chan<- Event, m *midTurnState, turn, used, at int) bool {
	m.attempts++
	m.lastAttempt = turn
	ready := make(chan struct{}, 1)
	out <- CompactStart{Used: used, At: at, ready: ready}
	select {
	case <-ready:
	case <-ctx.Done():
		m.stopped = true
		out <- CompactEnd{Err: ctx.Err()}
		return false
	}

	timeout := m.cfg.SummariseTimeout
	if timeout <= 0 {
		timeout = defaultMidTurnSummariseTimeout
	}
	sumCtx, cancel := context.WithTimeout(ctx, timeout)
	summary, sumUsage, err := a.Summarise(sumCtx)
	cancel()
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		m.stopped = true
		out <- CompactEnd{Err: err}
		return false
	}

	tailLen := -1
	if m.tailFrom >= 0 {
		tailLen = a.historyLen() - m.tailFrom
	}
	before := estimateTokens(a.Messages())
	ack := make(chan error, 1)
	out <- CompactCommit{
		Summary:  summary,
		Usage:    sumUsage,
		Request:  m.requestText(),
		Images:   m.prompt.Images,
		Files:    m.prompt.Files,
		TailFrom: m.tailFrom,
		ack:      ack,
	}
	// No ctx case: the lane may be inside Reset on this history, and a loop
	// released by a cancel would race it. Armed lanes always Ack.
	err = <-ack
	if err != nil {
		m.stopped = true
		out <- CompactEnd{Err: err}
		return false
	}
	if tailLen >= 0 {
		m.tailFrom = a.historyLen() - tailLen
	}
	m.justCompacted = true
	// used is measured; the history estimate misses per-request extras such as
	// tool schemas, so keep the measured remainder and swap only the history
	// part.
	out <- CompactEnd{Estimate: max(used-before, 0) + estimateTokens(a.Messages())}
	return true
}
