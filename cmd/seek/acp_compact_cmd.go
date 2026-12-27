package main

// acp_compact_cmd.go — the in-band "/compact" verb (card c_bhoej5).
//
// The bug this closes: when a turn hits finish_reason=length (the card's two
// 14 h hits ran at max_tokens=16384), the agent's in-band notice told the
// user to "use /compact to free context". On this lane that advice named a
// verb the client never had — Paseo's available_commands_update carries the
// installed skills and nothing else (acp_commands.go), the slash verbs live
// in the TUI (internal/tui/commands.go), and 46 recorded Paseo prompts
// contained not one slash. So the user's only lawful moves were "continue"
// and "start a new conversation", while their real context sat at
// 100% / 99% / 91%.
//
// Two halves, both required by the card's acceptance:
//
//   - the lane now ANSWERS "/compact" as a prompt prefix (acpBuiltinCommand),
//     running the SAME synchronous in-place compaction the turn-end trigger
//     runs (compactNow) under the same turn gate: no model turn, no new
//     state surface, and the client keeps the sessionId it already has;
//   - the shared notice stops naming a command at all (pkg/agent's
//     truncation text), because that text is rendered by every lane and no
//     client-capability split can make a slash verb executable on a lane
//     that has none.
//
// Not advertised on purpose: available_commands_update is the client's
// command PICKER, and this lane advertises skills only (one builtin row
// would make Paseo's picker show "compact" forever, in every project, next
// to whatever the user installed). A prompt prefix needs no advertisement —
// the client sends the typed text as ordinary prompt content, which is
// exactly how the skill commands already arrive.

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// manualCompactRun is the wording of a user-invoked compaction. Same three
// frames as the auto trigger (compactRun), different prose: nothing "reached
// a threshold" here, the user asked.
func manualCompactRun() compactRun {
	return compactRun{
		status: "manual",
		start:  "Compacting this conversation at your request — summarising it now (usually under a minute)…",
		done:   "Context compacted. This turn is finished — nothing was interrupted; your next message continues from the summary. Full history archived as session %s.",
		fail:   "Compaction failed. Nothing was changed; your next message continues the conversation unchanged.",
	}
}

// compactVerbNotice is the visible one-message answer to a /compact prompt
// the lane will not run. Same shape the max-turns notice uses (a plain
// agent_message_chunk with a messageId of its own) for the same reason:
// Paseo renders it as its own assistant message, and a distinct id keeps it
// from gluing onto the answer text or a previous notice.
func (b *acpBackend) compactVerbNotice(sessionID, text string, sendU func(acp.SessionUpdate)) {
	b.mu.Lock()
	b.noticeSeq++
	n := b.noticeSeq
	b.mu.Unlock()
	sendU(acp.SessionUpdate{SessionID: sessionID, Update: map[string]any{
		"sessionUpdate": "agent_message_chunk",
		"messageId":     fmt.Sprintf("%s:compact-cmd-%d", sessionID, n),
		"content":       map[string]any{"type": "text", "text": text},
	}})
}

// setCompacting / isCompacting carry the one bit the mid-turn refusal needs:
// whether a compaction (this lane's, any session — the machine is shared) is
// currently summarising. Guarded by mu because the reader is the injection
// path on the read loop while the writer is the turn goroutine.
func (b *acpBackend) setCompacting(on bool) {
	b.mu.Lock()
	b.compacting = on
	b.mu.Unlock()
}

func (b *acpBackend) isCompacting() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.compacting
}

// runCompactCommand answers a between-turns "/compact". It is called with
// the turn gate held and an activated session installed, so it owns the
// machinery exactly as a turn would; it sends every outcome itself and
// never returns an error — a refusal is an answer, not a failed turn.
//
// Refusals, in the order they are checked (each one is a real state a
// client can reach, and each says what to do instead):
//
//   - attachments: /compact is a verb on the transcript, not a prompt. An
//     image or document has no compaction to take part in, and silently
//     dropping the payload would tell the user something was considered.
//   - no store / no live session (--no-save): there is no archive to fall
//     back to, so rewriting the history would destroy the only copy.
//   - a compaction already in flight: impossible under the gate for the
//     between-turns path, checked anyway so a future caller cannot start two
//     summarisers over the same history (the TUI's compacting latch exists
//     for exactly this race).
//   - history already short ([system, maybe one user message]): a summary of
//     that pair is noise, and resetting onto it would cost a paid call.
//
// It returns the termination frame's detail text, so the frame says what
// actually happened instead of a fixed success line.
func (b *acpBackend) runCompactCommand(ctx context.Context, sessionID string, images []deepseek.ImagePart, files []deepseek.FilePart, sendU func(acp.SessionUpdate)) string {
	refuse := func(stderr, notice string) string {
		fmt.Fprintf(os.Stderr, "acp: /compact refused: %s\n", stderr)
		b.compactVerbNotice(sessionID, notice, sendU)
		return "/compact declined between turns: " + stderr
	}
	switch {
	case len(images) > 0 || len(files) > 0:
		return refuse("the prompt carried attachments",
			"/compact takes no attachments — it compacts the transcript. Send it on its own line and, if you meant to attach something, ask your next question with the attachment instead.")
	case b.store == nil || b.sess == nil:
		return refuse("this lane runs without a session store (--no-save)",
			"Compaction is unavailable here: this session runs without a session store, so the full history would have no archive to fall back to. Start a new conversation instead.")
	case b.isCompacting():
		return refuse("a compaction is already running",
			"A compaction is already running — it usually finishes in under a minute. Your next message continues from the summary.")
	case len(b.ag.Messages()) <= 2:
		return refuse("history is already short",
			"The history is already short — there is nothing to summarise yet.")
	}
	if err := b.compactNow(ctx, sessionID, manualCompactRun(), sendU); err != nil {
		if ctx.Err() != nil {
			// The client cancelled (or the driver's deadline ran out) while
			// the summary was in flight. compactNow already closed the
			// marker as cancelled, left the session unchanged and printed
			// its own cancel line on stderr — this is not a failure, and
			// neither the detail nor stderr may say it was.
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return "/compact ran out of time before the summary finished: the conversation was left unchanged, no model turn was made"
			}
			return "/compact was cancelled before the summary finished: the conversation was left unchanged, no model turn was made"
		}
		// compactNow already reported the outcome to the client; this is the
		// stderr half of the same verdict, and the frame states it too.
		fmt.Fprintf(os.Stderr, "acp: /compact failed: %v\n", err)
		return "/compact ran between turns but the compaction failed: " + err.Error()
	}
	return "/compact ran between turns: the conversation was compacted in place, no model turn was made"
}

// midTurnCompactRefusal is the one-line reason a /compact prompt arriving
// mid-turn is declined, worded by which mid-turn state it found. The
// transport answers such a prompt with its generic "a turn is in flight"
// rejection, so this text is what the user actually reads.
func (b *acpBackend) midTurnCompactRefusal() (stderr, notice string) {
	if b.isCompacting() {
		return "a compaction is already running",
			"A compaction is already running — it usually finishes in under a minute. Send /compact again after this turn if you want another one."
	}
	return "a turn is in flight and compaction needs the finished transcript",
		"/compact cannot run while this turn is still working: the summariser needs the transcript as it stands when the turn ends. Send /compact again after the turn finishes — or just continue, if the answer above was complete."
}

// errCompactMidTurn is the injector's error for a declined /compact prompt.
// The transport discards this error's text (it answers with its own
// between-turns rejection), so the notice above is what carries the reason;
// this value exists to make the decline explicit rather than an empty
// PromptResult.
var errCompactMidTurn = errors.New("mid-turn /compact declined: compaction runs between turns")
