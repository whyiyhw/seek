package main

// compact_midturn.go — the shared arming seam for mid-turn compaction on the
// lanes that answer the CompactStart / CompactCommit / CompactEnd handshake:
// ACP (acp_compact.go), the TUI (internal/tui/midturn.go) and print/json
// (this file's midTurnStart / midTurnCommit / midTurnEnd).
// docs/design/midturn-compact.md §3.1.
//
// Arming is deliberately a call from each lane that CONSUMES the handshake,
// never a Config field: Config is copied into every lane's agent
// (rebuildAgentConfig), and a lane that does not answer CompactCommit would
// block its round forever. internal/guards/midturn_test.go pins the callers
// of SetMidTurnCompact to this helper and the helper's callers to the lanes
// that answer the handshake. Off without a store (--no-save: no archive, no
// way back) or without a configured trigger.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/whyiyhw/seek/internal/cache"
	"github.com/whyiyhw/seek/internal/compact"
	"github.com/whyiyhw/seek/internal/hooks"
	"github.com/whyiyhw/seek/internal/pricing"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/agent"
)

// midTurnSummariseTimeout bounds the mid-turn summariser call: a 400k
// history took 54s in the field (2026-12-18), so the turn-end ceiling is
// too tight for the size that triggers it.
const midTurnSummariseTimeout = 120 * time.Second

// armLaneMidTurnCompact switches mid-turn compaction on for one lane's
// agent. noSave (--no-save), nil store or nil resolver (auto_compact off)
// leaves the agent unarmed, so its main-conversation requests stay
// byte-identical.
func armLaneMidTurnCompact(ag *agent.Agent, store *session.Store, noSave bool, at func(model string) int) {
	if ag == nil || noSave || store == nil || at == nil {
		return
	}
	ag.SetMidTurnCompact(&agent.MidTurnCompact{At: at, SummariseTimeout: midTurnSummariseTimeout})
}

// midTurnStart answers agent.CompactStart on the synchronous print/json
// lanes: PreCompact fires before the summary (the agent is blocked on Ready),
// then Ready releases the summariser call. A cancelled run gets neither —
// the agent has already given up on this attempt.
func midTurnStart(ctx context.Context, hooksReg *hooks.Registry, e agent.CompactStart) {
	if ctx.Err() != nil {
		e.Ready()
		return
	}
	hooksReg.NotifyPreCompact(ctx, hooks.PreCompactEvent{Trigger: "auto"})
	e.Ready()
	fmt.Fprintf(os.Stderr, "↻ ctx %d ≥ auto-compact at %d — compacting mid-turn; the turn will continue automatically…\n", e.Used, e.At)
}

// midTurnCommit answers agent.CompactCommit on the synchronous print/json
// lanes. It runs on the same goroutine that saveTurn runs on, so the last
// TurnEnd's save is already done and the snapshot lands before the agent is
// reset (internal/compact's ordering rule). Returns the child session the run
// continues on (nil when nothing changed — the Ack carries the error) and the
// report for the lane's notice.
//
// The summariser call is billed whether or not the fork lands, so its usage
// is recorded first; Seal (which re-bases ctx% on the new history) only on
// success — a failed fork leaves the history in place, so its reading must
// stay the old one.
func midTurnCommit(ctx context.Context, ag *agent.Agent, store *session.Store, tracker *cache.Tracker, model string, sess *session.Session, e agent.CompactCommit) (*session.Session, compactReport) {
	if err := ctx.Err(); err != nil {
		e.Ack(err)
		return nil, compactReport{}
	}
	if sess == nil || store == nil || ag == nil {
		e.Ack(errors.New("compact: mid-turn compaction without a live session"))
		return nil, compactReport{}
	}
	parentID := sess.ID
	if tracker != nil {
		tracker.Record(e.Usage, model, pricing.CurrentTier(time.Now()))
	}
	cont := compact.MidTurnContinue(e.Request, ag.ModeReminder())
	cont.Images, cont.Files = e.Images, e.Files
	fill := func(s *session.Session) {
		if tracker != nil {
			s.Usage = tracker.Cumulative()
		}
		s.Model = model
		s.Effort = ag.Effort()
	}
	child, err := compact.ForkSnapshotMidTurn(sess, store, ag, e.Summary, cont, e.TailFrom, fill, nil)
	if child == nil {
		fmt.Fprintf(os.Stderr, "warning: mid-turn compaction failed (session left unchanged): %v\n", err)
		e.Ack(err)
		return nil, compactReport{}
	}
	if tracker != nil {
		tracker.Seal()
	}
	if err != nil { // child save failed; the history is compacted in memory (a warning)
		fmt.Fprintf(os.Stderr, "warning: %v\n", err)
	}
	e.Ack(nil)
	return child, compactReport{
		SnapshotID:       parentID,
		ChildID:          child.ID,
		PromptTokens:     e.Usage.PromptTokens,
		CompletionTokens: e.Usage.CompletionTokens,
	}
}

// midTurnEnd answers agent.CompactEnd on the print/json lanes: success was
// already reported at commit; a failure (or a cancelled run, silently) is
// noted here, and the round continues uncompacted.
func midTurnEnd(ctx context.Context, e agent.CompactEnd) {
	if e.Err == nil || ctx.Err() != nil {
		return
	}
	fmt.Fprintf(os.Stderr, "warning: mid-turn compaction failed (continuing uncompacted): %v\n", e.Err)
}

// noticeMidTurnCompact is noticeCompact's mid-turn sibling: the compaction
// happened INSIDE the run and the round keeps going on the child, so the
// sentence says so.
func noticeMidTurnCompact(r compactReport) {
	fmt.Fprintf(os.Stderr,
		"compacted mid-turn: snapshot %s → continuing on %s (%d prompt + %d completion tokens)\n",
		r.SnapshotID, r.ChildID, r.PromptTokens, r.CompletionTokens)
}
