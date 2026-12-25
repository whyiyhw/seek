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
	"sync"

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

// acpCompactMarker is the lane's compaction-marker channel state: whether
// the client advertised `clientCapabilities.session.compaction` at
// initialize — the schema's MUST gate for compaction_update (see
// internal/acp/compaction.go) — plus the process-local counter minting one
// compactionId per attempt. One per ACP server; nil in a test literal reads
// as "not advertised".
type acpCompactMarker struct {
	mu         sync.Mutex
	advertised bool
	seq        uint64
}

func newACPCompactMarker() *acpCompactMarker { return &acpCompactMarker{} }

// arm records the handshake's answer. Called from Initialize (the serial
// read loop), read later from the prompt goroutine.
func (m *acpCompactMarker) arm(on bool) {
	m.mu.Lock()
	m.advertised = on
	m.mu.Unlock()
}

func (m *acpCompactMarker) enabled() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.advertised
}

// nextID mints the Agent-owned compaction id (schema: "unique within the
// session"). The session-id prefix keeps ids readable in a trace.
func (m *acpCompactMarker) nextID(sessionID string) string {
	m.mu.Lock()
	m.seq++
	n := m.seq
	m.mu.Unlock()
	return fmt.Sprintf("%s-compact-%d", sessionID, n)
}

// newCompactID mints one compaction id; nil marker (hand-built test
// literals) still yields a usable id for the fallback messageId.
func (b *acpBackend) newCompactID(sessionID string) string {
	if b.compactMarker == nil {
		return sessionID + "-compact"
	}
	return b.compactMarker.nextID(sessionID)
}

// compactNotice is the ONE place the lane tells the client a compaction
// started / finished / failed / was cancelled. Two shapes, one gate:
//
//   - client advertised `session.compaction` → a protocol
//     `compaction_update` keyed by compactID (in_progress → completed /
//     failed / cancelled), which a client renders as its own compaction
//     marker (the "正在压缩…" divider Paseo shows for Claude);
//   - otherwise → a plain `agent_message_chunk` carrying its own messageId,
//     i.e. a separate visible assistant message. NOT agent_thought_chunk:
//     Paseo folds thought chunks into a reasoning item whose text is hidden
//     as collapsed reasoning, so the notice vanished from the timeline; and
//     a distinct messageId keeps the chunk from gluing onto the answer text.
//
// The wording carries one fact the frame cannot: compaction runs only AFTER
// the turn's answer, so the turn is finished, not cut off ("the
// conversation continues from a summary" read as "interrupted, it will
// resume" — a Paseo user waited, then typed 继续 to restart an agent that
// had finished 40 minutes earlier, 2026-12-18).
//
// status cancelled carries no text: a non-advertised client gets nothing
// (the turn is ending cancelled), while an advertised one gets the terminal
// status so a marker opened by in_progress does not spin forever.
func (b *acpBackend) compactNotice(sessionID, compactID, status, text string, sendU func(acp.SessionUpdate)) {
	if compactID == "" {
		return
	}
	if b.compactMarker.enabled() {
		var u acp.CompactionUpdate
		var ok bool
		switch status {
		case acp.CompactionCompleted:
			u, ok = acp.NewCompactionUpdate(true, compactID, status, text, "")
		case acp.CompactionFailed:
			u, ok = acp.NewCompactionUpdate(true, compactID, status, "", text)
		default: // in_progress / cancelled carry no summary or error
			u, ok = acp.NewCompactionUpdate(true, compactID, status, "", "")
		}
		if ok {
			sendU(acp.SessionUpdate{SessionID: sessionID, Update: u})
		}
		return
	}
	if text == "" {
		return
	}
	sendU(acp.SessionUpdate{SessionID: sessionID, Update: map[string]any{
		"sessionUpdate": "agent_message_chunk",
		"messageId":     compactID + ":" + status,
		"content":       map[string]any{"type": "text", "text": text},
	}})
}

// compactRun is one compaction attempt's wording plus its audit label.
// Every surface the attempt speaks through takes its text from here, so the
// turn-end judgement and the in-band "/compact" verb cannot drift apart —
// they also share ONE implementation (compactNow, card c_bhoej5).
type compactRun struct {
	// status is the PreCompact trigger and the stderr label ("auto" /
	// "manual"); hooks and operators match on it.
	status string
	// start is the in_progress notice.
	start string
	// done is the completed notice; one %s — the archive id.
	done string
	// fail is the failed notice.
	fail string
}

// autoCompactRun is the wording of the turn-end judgement firing.
func autoCompactRun(used, at int) compactRun {
	return compactRun{
		status: "auto",
		start:  fmt.Sprintf("Context reached %d tokens (auto-compact at %d). The answer above is complete; summarising the conversation for your next message (usually under a minute)…", used, at),
		done:   "Context compacted. This turn is finished — nothing was interrupted and nothing will auto-resume; your next message continues from the summary. Full history archived as session %s.",
		fail:   "Auto-compact failed. This turn is finished; your next message continues the conversation unchanged.",
	}
}

// compactNow summarises the live history and swaps it for the bootstrap pair
// in place, synchronously — the ONE implementation behind both maybeAutoCompact
// and runCompactCommand. It reports every outcome through the notice channel
// (in_progress → completed / failed / cancelled) and returns the reason when
// nothing was rewritten, so each caller words its own verdict. Callers have
// already established the prerequisites (store, live session, history length).
func (b *acpBackend) compactNow(ctx context.Context, sessionID string, run compactRun, sendU func(acp.SessionUpdate)) error {
	id := b.newCompactID(sessionID)
	b.setCompacting(true)
	defer b.setCompacting(false)
	b.compactNotice(sessionID, id, acp.CompactionInProgress, run.start, sendU)
	b.hooks.NotifyPreCompact(ctx, hooks.PreCompactEvent{Trigger: run.status})

	sumCtx, cancel := context.WithTimeout(ctx, summariseCeiling)
	defer cancel()
	summary, usage, err := b.ag.Summarise(sumCtx)
	if ctx.Err() != nil { // the user cancelled while the summary was in flight
		fmt.Fprintf(os.Stderr, "acp: %s compaction cancelled with the turn (session left unchanged)\n", run.status)
		b.compactNotice(sessionID, id, acp.CompactionCancelled, "", sendU)
		return ctx.Err()
	}
	if err != nil {
		b.warnCompact(sessionID, id, run, sendU, err)
		return err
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
		b.warnCompact(sessionID, id, run, sendU, err)
		return err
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
	b.compactNotice(sessionID, id, acp.CompactionCompleted, fmt.Sprintf(run.done, archive.ID), sendU)
	return nil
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
	at := b.acpAutoCompactAtFor(b.currentSession())(b.ag.Model())
	if at <= 0 || used < at {
		return
	}
	if len(b.ag.Messages()) <= 2 { // [system, one user msg]: nothing to summarise
		return
	}
	b.compactNow(ctx, sessionID, autoCompactRun(used, at), sendU)
}

// warnCompact reports a failed attempt on stderr and, briefly, to the
// client. The session was left unchanged; the next completed turn judges
// the trigger again.
func (b *acpBackend) warnCompact(sessionID, compactID string, run compactRun, sendU func(acp.SessionUpdate), err error) {
	fmt.Fprintf(os.Stderr, "acp: warning: %s compaction failed (session left unchanged): %v\n", run.status, err)
	b.compactNotice(sessionID, compactID, acp.CompactionFailed, run.fail, sendU)
}

// armMidTurnCompact switches mid-turn compaction on for the ACP lane. It is
// not an agent.Config field because Config is shared by every lane, and a
// lane that does not answer CompactCommit would block its round forever;
// internal/guards pins SetMidTurnCompact to the shared helper
// (compact_midturn.go) and the helper's callers to the lanes that answer the
// handshake (runACP, runPrint/runJSON, tui.Run). Off without a store
// (--no-save: no archive, no way back) or without a configured trigger.
func (b *acpBackend) armMidTurnCompact() {
	if b.autoCompactAt == nil {
		return
	}
	// The trigger is resolved against the INSTALLED session's context
	// budget at each judgement (acp_context.go) — b.installed moves with
	// switches and setContext re-arms, so the closure reads it live.
	armLaneMidTurnCompact(b.ag, b.store, false, func(model string) int {
		return b.acpAutoCompactAtFor(b.currentSession())(model)
	})
}

// startMidTurnCompact answers agent.CompactStart: PreCompact fires before
// the summary (as at the turn end), and the client is told the round goes on.
//
// A turn already cancelled gets neither: the agent has given up on this
// attempt, so a hook and a "will continue" notice would both be false.
// Returns the compaction id the end notice must close ("" when nothing was
// announced — a turn already cancelled gets neither the hook nor a marker).
func (b *acpBackend) startMidTurnCompact(ctx context.Context, sessionID string, e agent.CompactStart, sendU func(acp.SessionUpdate)) string {
	if ctx.Err() != nil {
		e.Ready()
		return ""
	}
	b.hooks.NotifyPreCompact(ctx, hooks.PreCompactEvent{Trigger: "auto"})
	e.Ready()
	if ctx.Err() != nil { // cancelled while the hook ran
		return ""
	}
	id := b.newCompactID(sessionID)
	b.compactNotice(sessionID, id, acp.CompactionInProgress, fmt.Sprintf("Context reached %d tokens mid-task (auto-compact at %d) — compacting; the turn will continue automatically…", e.Used, e.At), sendU)
	return id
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
func (b *acpBackend) endMidTurnCompact(ctx context.Context, sessionID, compactID, archiveID string, e agent.CompactEnd, sendU func(acp.SessionUpdate)) {
	if e.Err != nil {
		if ctx.Err() != nil {
			// No "failed" text on a cancelled turn, but a marker opened by
			// CompactStart still needs its terminal status or a client
			// advertising the channel spins on it forever.
			b.compactNotice(sessionID, compactID, acp.CompactionCancelled, "", sendU)
			return
		}
		fmt.Fprintf(os.Stderr, "acp: warning: mid-turn compaction failed (continuing uncompacted): %v\n", e.Err)
		b.compactNotice(sessionID, compactID, acp.CompactionFailed, "Auto-compact failed mid-task; continuing without compaction.", sendU)
		return
	}
	for _, u := range b.ctxMeter.updateWindow(sessionID, acpEffectiveWindow(b.currentSession(), b.ag.Model()), deepseek.Usage{PromptTokens: e.Estimate}) {
		sendU(u)
	}
	b.compactNotice(sessionID, compactID, acp.CompactionCompleted, fmt.Sprintf("Context compacted — continuing the task. Full history archived as session %s.", archiveID), sendU)
}
