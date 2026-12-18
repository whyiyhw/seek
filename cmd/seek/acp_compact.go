package main

// acp_compact.go — auto-compact on the ACP lane.
//
// Until this file the ACP lane never compacted (docs/guide-budget.md §2.5
// said "the client owns that session"), so a long Zed / Paseo thread just
// grew until the window ran out, whatever auto_compact said.
//
// Two decisions shape it (user decision 2026-12-17):
//
//   - IN PLACE, not fork. The editor keeps sending the sessionId it was
//     handed, and on this lane that id IS the transcript id. A fork would
//     move the conversation to an id the client never learns about, and
//     session/load of the old id after a restart would bring the full,
//     uncompacted history back. compact.InPlace keeps the id and moves the
//     full history to a fresh archive id instead.
//   - SYNCHRONOUS, inside the turn. The judgement runs after the turn's
//     last save and before the termination frame, still holding the turn
//     gate: the client sees the turn as busy while the summariser runs,
//     session/cancel aborts it with the history untouched, and no next
//     prompt can interleave with a half-rewritten history.
//
// The gates are the print lane's (compact_lane.go), one shape over: the
// trigger is THIS prompt's last model turn's prompt+completion.

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/compact"
	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/hooks"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// acpAutoCompactAt loads the config once and returns its trigger resolver.
func acpAutoCompactAt() func(model string) int {
	cfg, _ := config.Load()
	return cfg.AutoCompactThreshold
}

// acpCompactThought is the reasoning-region text a client sees while and
// after the lane compacts. agent_thought_chunk, not agent_message_chunk:
// the notice is process, and it must not be glued onto the answer text.
//
// The wording carries one fact the frame cannot: compaction runs only
// AFTER the turn's answer, so the turn is finished, not cut off. A client
// renders the notice as a trailing "Thinking" block below the answer, and
// "the conversation continues from a summary" there read as "interrupted,
// it will resume" — a Paseo user waited, then typed 继续 to restart an
// agent that had finished 40 minutes earlier (2026-12-18).
func acpCompactThought(sessionID, text string) acp.SessionUpdate {
	return acp.SessionUpdate{SessionID: sessionID, Update: map[string]any{
		"sessionUpdate": "agent_thought_chunk",
		"content":       map[string]any{"type": "text", "text": text},
	}}
}

// maybeAutoCompact judges the configured trigger against last (the final
// TurnEnd usage of the prompt that just completed) and, when it fires,
// compacts the live session in place. Callers invoke it only on a turn
// that completed — no fatal error, ctx not done; it re-checks ctx itself
// because the summariser call is where a late cancel lands.
//
// Failures are warnings: the answer is already delivered, so a compaction
// that didn't happen is a value-add missing, not a failed turn. The agent
// and the session are untouched unless the archive is safely on disk.
func (b *acpBackend) maybeAutoCompact(ctx context.Context, sessionID string, last deepseek.Usage, sendU func(acp.SessionUpdate)) {
	if b.autoCompactAt == nil || b.sess == nil || b.store == nil || ctx.Err() != nil {
		return
	}
	used := last.PromptTokens + last.CompletionTokens
	at := b.autoCompactAt(b.ag.Model())
	if at <= 0 || used < at {
		return
	}
	if len(b.ag.Messages()) <= 2 { // [system, one user msg]: nothing to summarise
		return
	}

	sendU(acpCompactThought(sessionID, fmt.Sprintf("Context reached %d tokens (auto-compact at %d). The answer above is complete; summarising the conversation for your next message (usually under a minute)…", used, at)))
	b.hooks.NotifyPreCompact(ctx, hooks.PreCompactEvent{Trigger: "auto"})

	sumCtx, cancel := context.WithTimeout(ctx, summariseCeiling)
	defer cancel()
	summary, usage, err := b.ag.Summarise(sumCtx)
	if ctx.Err() != nil { // the user cancelled while the summary was in flight
		fmt.Fprintf(os.Stderr, "acp: auto-compact cancelled with the turn (session left unchanged)\n")
		return
	}
	if err != nil {
		b.warnCompact(sessionID, sendU, err)
		return
	}

	// Work on a copy of the slot, then write back ONLY the fields the
	// compaction owns, under mu. session/new runs in the read loop without
	// the turn gate (see the acpBackend.mu invariant): a FIRST session/new
	// landing while InPlace does its I/O writes the slot's CWD / Effort, and
	// a whole-struct write-back would silently undo that.
	b.mu.Lock()
	live := *b.sess
	b.mu.Unlock()
	live.Model = b.ag.Model()
	live.Effort = b.ag.Effort()
	archive, err := compact.InPlace(&live, b.store, b.ag, summary)
	if archive == nil {
		b.warnCompact(sessionID, sendU, err)
		return
	}
	b.mu.Lock()
	b.sess.Messages = live.Messages
	b.sess.ParentID = live.ParentID
	b.sess.Title = live.Title
	b.sess.Turns, b.sess.ToolCalls, b.sess.Usage = live.Turns, live.ToolCalls, live.Usage
	b.mu.Unlock()
	// The meter's crossing memory belongs to the history that was just
	// replaced; the compacted session's next crossing must alert again.
	b.ctxMeter.reset()
	if err != nil { // archive safe, live file stale until the next save
		fmt.Fprintf(os.Stderr, "acp: warning: %v\n", err)
	}
	fmt.Fprintf(os.Stderr, "acp: compacted session %s: full history archived as %s (%d prompt + %d completion tokens)\n",
		live.ID, archive.ID, usage.PromptTokens, usage.CompletionTokens)
	sendU(acpCompactThought(sessionID, fmt.Sprintf("Context compacted. This turn is finished — nothing was interrupted and nothing will auto-resume; your next message continues from the summary. Full history archived as session %s.", archive.ID)))
}

// warnCompact reports a failed attempt on stderr and, briefly, to the
// client. The session was left unchanged; the next completed turn judges
// the trigger again.
func (b *acpBackend) warnCompact(sessionID string, sendU func(acp.SessionUpdate), err error) {
	fmt.Fprintf(os.Stderr, "acp: warning: auto-compact failed (session left unchanged): %v\n", err)
	sendU(acpCompactThought(sessionID, "Auto-compact failed. This turn is finished; your next message continues the conversation unchanged."))
}

// midTurnSummariseTimeout bounds the mid-turn summariser call: a 400k
// history took 54s in the field (2026-12-18), so the turn-end ceiling is
// too tight for the size that triggers it.
const midTurnSummariseTimeout = 120 * time.Second

// armMidTurnCompact is the ONE place mid-turn compaction is switched on
// (docs/design/midturn-compact.md §3.1). It is not an agent.Config field
// because Config is shared by every lane, and a lane that does not answer
// CompactCommit would block its round forever; internal/guards pins that
// SetMidTurnCompact is called only from here and this only from runACP.
// Off without a store (--no-save: no archive, no way back) or without a
// configured trigger.
func (b *acpBackend) armMidTurnCompact() {
	if b.store == nil || b.autoCompactAt == nil {
		return
	}
	b.ag.SetMidTurnCompact(&agent.MidTurnCompact{At: b.autoCompactAt, SummariseTimeout: midTurnSummariseTimeout})
}

// startMidTurnCompact answers agent.CompactStart: PreCompact fires before
// the summary (as at the turn end), and the client is told the round goes on.
//
// A turn already cancelled gets neither: the agent has given up on this
// attempt, so a hook and a "will continue" notice would both be false.
func (b *acpBackend) startMidTurnCompact(ctx context.Context, sessionID string, e agent.CompactStart, sendU func(acp.SessionUpdate)) {
	if ctx.Err() != nil {
		e.Ready()
		return
	}
	b.hooks.NotifyPreCompact(ctx, hooks.PreCompactEvent{Trigger: "auto"})
	e.Ready()
	if ctx.Err() != nil { // cancelled while the hook ran
		return
	}
	sendU(acpCompactThought(sessionID, fmt.Sprintf("Context reached %d tokens mid-task (auto-compact at %d) — compacting; the turn will continue automatically…", e.Used, e.At)))
}

// handleMidTurnCommit answers agent.CompactCommit on the event goroutine —
// the same goroutine saveTurn runs on, so the previous TurnEnd's save is
// already done and the archive lands before the agent is reset. It returns
// the archive id ("" when nothing changed).
//
// Atomic from the agent's point of view: a cancel seen BEFORE any write
// acks the cancel and touches nothing; once compact.InPlaceMidTurn starts
// it runs to the end, so the outcome is "fully compacted" or "untouched",
// never half. Ack(nil) whenever the archive exists — the agent's history
// was replaced even if the live file's save then failed (a warning; the
// next saveTurn rewrites it), so the agent must not believe otherwise.
func (b *acpBackend) handleMidTurnCommit(ctx context.Context, e agent.CompactCommit) string {
	if err := ctx.Err(); err != nil {
		e.Ack(err)
		return ""
	}
	b.mu.Lock()
	if b.sess == nil {
		b.mu.Unlock()
		e.Ack(fmt.Errorf("acp: mid-turn compaction without a live session"))
		return ""
	}
	// Copy, then write back only the fields compaction owns (see
	// maybeAutoCompact: session/new may write CWD/Effort concurrently).
	live := *b.sess
	b.mu.Unlock()
	live.Model = b.ag.Model()
	live.Effort = b.ag.Effort()
	cont := compact.MidTurnContinue(e.Request, b.ag.ModeReminder())
	cont.Images, cont.Files = e.Images, e.Files
	archive, err := compact.InPlaceMidTurn(&live, b.store, b.ag, e.Summary, cont, e.TailFrom)
	if archive == nil {
		fmt.Fprintf(os.Stderr, "acp: warning: mid-turn compaction failed (session left unchanged): %v\n", err)
		e.Ack(err)
		return ""
	}
	b.mu.Lock()
	b.sess.Messages = live.Messages
	b.sess.ParentID = live.ParentID
	b.sess.Title = live.Title
	b.sess.Turns, b.sess.ToolCalls, b.sess.Usage = live.Turns, live.ToolCalls, live.Usage
	b.mu.Unlock()
	b.ctxMeter.reset()
	if err != nil {
		fmt.Fprintf(os.Stderr, "acp: warning: %v\n", err)
	}
	fmt.Fprintf(os.Stderr, "acp: compacted session %s mid-turn: full history archived as %s (%d prompt + %d completion tokens)\n",
		live.ID, archive.ID, e.Usage.PromptTokens, e.Usage.CompletionTokens)
	e.Ack(nil)
	return archive.ID
}

// endMidTurnCompact answers agent.CompactEnd: on success the meter drops at
// once (an estimate — the next TurnEnd replaces it with the real reading)
// and the client is told where the full history went.
// A failure on a cancelled turn says nothing: the turn is ending, not
// "continuing without compaction".
func (b *acpBackend) endMidTurnCompact(ctx context.Context, sessionID, archiveID string, e agent.CompactEnd, sendU func(acp.SessionUpdate)) {
	if e.Err != nil {
		if ctx.Err() != nil {
			return
		}
		fmt.Fprintf(os.Stderr, "acp: warning: mid-turn compaction failed (continuing uncompacted): %v\n", e.Err)
		sendU(acpCompactThought(sessionID, "Auto-compact failed mid-task; continuing without compaction."))
		return
	}
	for _, u := range b.ctxMeter.update(sessionID, b.ag.Model(), deepseek.Usage{PromptTokens: e.Estimate}) {
		sendU(u)
	}
	sendU(acpCompactThought(sessionID, fmt.Sprintf("Context compacted — continuing the task. Full history archived as session %s.", archiveID)))
}
