package tui

// midturn.go — the TUI's half of mid-turn compaction
// (docs/design/midturn-compact.md; the agent side is pkg/agent/midturn.go).
//
// The agent blocks its round on a CompactStart → CompactCommit → CompactEnd
// handshake while it is mid-turn. This file answers all three from the same
// Update goroutine that consumes the event stream, which is also the
// goroutine the per-turn persist runs on — so the fork-snapshot's "parent on
// disk first, then reset the agent" order holds exactly as at the turn end
// (handleCompactDone). The lane forks (ForkSnapshotMidTurn): the full history
// stays in the parent session and the conversation moves to a child whose
// history is the mid-turn bootstrap layout.
//
// The PreCompact hook is the one thing that must NOT run on the Update
// goroutine (a shell hook may block for its timeout — see startCompactCmd):
// it rides a tea.Cmd that calls Ready() when done, which is what releases
// the agent's summariser call.

import (
	"context"
	"errors"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/whyiyhw/seek/internal/compact"
	"github.com/whyiyhw/seek/internal/hooks"
	"github.com/whyiyhw/seek/internal/pricing"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/internal/uitrace"
	"github.com/whyiyhw/seek/pkg/agent"
)

// modeReminderer is an OPTIONAL sibling interface for the per-turn mode
// reminder suffix (pkg/agent.Agent.ModeReminder). The mid-turn continuation
// turn appends it last, like every other machine-written user turn. Fakes
// without it contribute "" — same optional shape as filePrompter.
type modeReminderer interface {
	ModeReminder() string
}

// midTurnCanceled reports whether the in-flight round was abandoned (Esc, or
// the root context died). A cancelled turn gets no hooks and no "will
// continue" notices — the agent has already given up on this attempt.
func (m *Model) midTurnCanceled() bool {
	if m.userCanceled {
		return true
	}
	return m.opts.Ctx != nil && m.opts.Ctx.Err() != nil
}

// handleMidTurnCompactStart answers agent.CompactStart: the PreCompact hook
// fires before the summary (off the Update goroutine, inside a tea.Cmd), then
// Ready releases the agent's summariser call.
func (m *Model) handleMidTurnCompactStart(e agent.CompactStart) []tea.Cmd {
	ctx := m.opts.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if m.midTurnCanceled() || ctx.Err() != nil {
		return []tea.Cmd{func() tea.Msg { e.Ready(); return nil }}
	}
	hreg := m.opts.Hooks
	cmds := []tea.Cmd{
		m.appendHistory(styleMuted.Render(fmt.Sprintf(
			"  ↻ ctx %s ≥ auto-compact at %s — compacting mid-turn; the turn will continue automatically…",
			formatTokensK(e.Used), formatTokensK(e.At)))),
		func() tea.Msg {
			hreg.NotifyPreCompact(ctx, hooks.PreCompactEvent{Trigger: "auto"})
			e.Ready()
			return nil
		},
	}
	m.midTurnStart = m.clockNow()
	return cmds
}

// handleMidTurnCompactCommit answers agent.CompactCommit synchronously: the
// agent's round is blocked until Ack. On success the fork-snapshot has
// already archived the full history under the parent id and reset the agent
// onto the mid-turn bootstrap layout, so the turn keeps running by itself.
func (m *Model) handleMidTurnCompactCommit(e agent.CompactCommit) []tea.Cmd {
	if m.midTurnCanceled() {
		e.Ack(context.Canceled)
		return nil
	}
	if m.opts.Session == nil || m.opts.Store == nil || m.opts.Agent == nil {
		e.Ack(errors.New("tui: mid-turn compaction without a live session"))
		return nil
	}
	reminder := ""
	if mr, ok := m.opts.Agent.(modeReminderer); ok {
		reminder = mr.ModeReminder()
	}
	cont := compact.MidTurnContinue(e.Request, reminder)
	cont.Images, cont.Files = e.Images, e.Files

	parentID := m.opts.Session.ID
	child, err := compact.ForkSnapshotMidTurn(m.opts.Session, m.opts.Store, m.opts.Agent,
		e.Summary, cont, e.TailFrom, m.fillSessionHeader,
		func(child *session.Session) {
			// Adopt the fork, then zero the counters so the child's header
			// reflects only post-compact activity (fillSessionHeader reads
			// them) — the same adoption /compact's handleCompactDone does.
			m.opts.Session = child
			m.resetSessionCounters()
		})
	if child == nil {
		// Nothing was reset: Ack the failure so the round continues
		// uncompacted; the notice lands on CompactEnd.
		e.Ack(err)
		return nil
	}
	if err != nil { // child save failed; memory is compacted (a warning)
		m.lastErr = err
	}
	if m.opts.Tracker != nil {
		// The summariser call is a real billed request; fold its usage in,
		// then Seal so the ctx% reading re-bases on the compacted history
		// (the next TurnEnd replaces it with the real reading).
		m.opts.Tracker.Record(e.Usage, m.opts.Model, pricing.CurrentTier(time.Now()))
		m.opts.Tracker.Seal()
	}
	// Latch the fresh history size so the turn-end maybeAutoCompact does not
	// immediately re-summarise the just-compacted layout.
	m.compactedMsgs = len(m.opts.Agent.Messages())
	e.Ack(nil)

	elapsed := int64(0)
	if !m.midTurnStart.IsZero() {
		elapsed = m.clockNow().Sub(m.midTurnStart).Milliseconds()
	}
	m.traceEventDur(uitrace.EventCompact, "auto", 0, e.Usage.PromptTokens, elapsed)
	m.midTurnStart = time.Time{}
	return []tea.Cmd{m.appendHistory(styleMuted.Render(fmt.Sprintf(
		"compacted mid-turn: snapshot %s → continuing on %s (%d prompt + %d completion tokens)",
		parentID, child.ID, e.Usage.PromptTokens, e.Usage.CompletionTokens)))}
}

// handleMidTurnCompactEnd answers agent.CompactEnd: success was already
// reported at commit; a failure (or a cancelled turn, silently) is noted
// here, and the round continues uncompacted.
func (m *Model) handleMidTurnCompactEnd(e agent.CompactEnd) []tea.Cmd {
	m.midTurnStart = time.Time{}
	if e.Err == nil || m.midTurnCanceled() {
		return nil
	}
	return []tea.Cmd{m.appendHistory(styleErr.Render(
		"  ! mid-turn compact failed (continuing uncompacted): " + e.Err.Error()))}
}
