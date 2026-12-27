package main

// ACP auto-compact runs in place (the client keeps the sessionId, so no fork)
// and synchronously while still holding the turn gate, so no next prompt can
// interleave with a half-rewritten history.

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

// The only place the client is told about compaction. Without
// session.compaction it sends a visible message chunk with its own messageId,
// not a thought chunk, which Paseo hides.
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

// Atomic from the agent's point of view: a cancel seen BEFORE any write acks
// the cancel and touches nothing; once compact.InPlaceMidTurn starts it runs
// to the end, so the outcome is "fully compacted" or "untouched", never half.
// Ack(nil) whenever the archive exists — the agent's history was replaced even
// if the live file's save then failed (a warning; the next saveTurn rewrites
// it), so the agent must not believe otherwise.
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
