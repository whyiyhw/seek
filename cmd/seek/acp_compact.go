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

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/compact"
	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/hooks"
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
