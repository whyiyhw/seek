// Package compact is the ONE implementation of what /compact does to a
// session: snapshot the full history under the CURRENT session id, fork a
// child whose ParentID points at that snapshot, replace the agent's
// in-memory history with the two-message bootstrap pair carrying the
// summary, then write the child.
//
// Three lanes drive it, through four seams:
//
//   - the TUI, at an explicit /compact or at a turn end that crossed the
//     configured trigger (internal/tui handleCompactDone / maybeAutoCompact);
//   - the print/json lane, once at process end (cmd/seek's
//     maybeCompactAtProcessEnd), which is also how `seek serve`'s per-message
//     `seek -p … --json` child gets auto-compact at all;
//   - the ACP lane, at a completed turn's end (cmd/seek's
//     acpBackend.maybeAutoCompact) — through InPlace, not ForkSnapshot,
//     because there the session id belongs to the client;
//   - the ACP lane again, in the MIDDLE of a turn (the agent's
//     CompactCommit handshake, cmd/seek's handleMidTurnCommit) — through
//     InPlaceMidTurn (midturn.go), whose history also carries the request
//     in flight, the plan state and the last tool round so the turn keeps
//     running on it.
//   - the TUI and the print/json lane, also in the MIDDLE of a turn
//     (cmd/seek's midTurnCommit / internal/tui's handleMidTurnCompactCommit)
//     — through ForkSnapshotMidTurn: the full history stays in the parent
//     session and the round continues on the forked child, the same shape
//     as a turn-end compaction.
//
// Why one package instead of a copy per lane: two things here are
// load-bearing and drift silently when duplicated —
//
//  1. the ORDER of operations. The parent's full history must be on disk
//     BEFORE the agent is reset; a crash in between otherwise leaves the only
//     copy of the conversation in memory.
//  2. the bootstrap wording. Those two strings are replayed to the model on
//     every later turn, so a reworded copy is a prompt change, not a
//     refactor.
//
// What stays with the caller: the summariser call itself (the TUI runs it in
// a tea.Cmd with the PreCompact hook around it; the print lane runs it
// inline under a 60s ceiling; the ACP lane runs it synchronously inside the
// turn, under the same ceiling, before the termination frame) and the
// lane-owned header fields (Turns / ToolCalls / Usage / Model / Yolo / Plan
// — passed in through Fill, because only the caller knows where its
// counters live; InPlace takes none, the ACP slot already carries them).
// What stays here: refusing a blank summary (Usable) before any write.
package compact

import (
	"errors"
	"fmt"
	"strings"

	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// ErrEmptySummary is returned when the summariser answered successfully but
// with no text (an upstream 200 whose content is blank). Resetting onto it
// would replace the whole conversation with an empty bootstrap turn — the
// archive/snapshot would still hold the history, but the running context
// would be silently gone. Every compaction path refuses it before writing.
var ErrEmptySummary = errors.New("compact: summariser returned an empty summary")

// Usable reports whether summary can be compacted onto: nil, or
// ErrEmptySummary for a blank one. Lanes that reset the agent themselves
// (the TUI under --no-save) call it directly; ForkSnapshot and InPlace call
// it first thing.
func Usable(summary string) error {
	if strings.TrimSpace(summary) == "" {
		return ErrEmptySummary
	}
	return nil
}

// History is the slice of the agent this mechanism needs. Both
// *agent.Agent and the TUI's AgentClient satisfy it structurally.
type History interface {
	Messages() []deepseek.Message
	Reset(history []deepseek.Message)
}

// BootstrapUserPrefix is the user turn a compacted conversation continues
// from; the summary is appended to it. BootstrapAssistantReply is the
// assistant turn that follows. Upstream pi / Claude Code shape: the next
// real user message slots in after an assistant turn, so the API never sees
// two user turns back to back.
//
// The assistant turn is BootstrapAssistantReply followed by ReinjectBlock
// (reinject.go) — the deterministic, model-free restatement of the rules
// that otherwise ride only per-turn injections and would be missing until
// the next user prompt. BootstrapAssistantReply stays the stable opening
// the transcript readers and pins key on.
const (
	BootstrapUserPrefix     = "Here is a summary of our earlier conversation. Continue from this context:\n\n"
	BootstrapAssistantReply = "Understood — I have the context. Ready to continue."
)

// Bootstrap returns the history a compacted agent continues from.
// Agent.Reset re-prepends the system prompt itself, so the effective
// in-memory history is [system, bootstrap user, bootstrap assistant].
//
// The assistant turn is BootstrapAssistantContent() — ack + ReinjectBlock
// — and is a pure function of the summary (no clock, no model, no disk),
// so two calls on the same summary produce identical bytes.
func Bootstrap(summary string) []deepseek.Message {
	return []deepseek.Message{
		{Role: deepseek.RoleUser, Content: BootstrapUserPrefix + summary},
		{Role: deepseek.RoleAssistant, Content: BootstrapAssistantContent()},
	}
}

// Fill stamps the caller's own header fields onto the SNAPSHOT session
// before it is written (Turns, ToolCalls, Usage, Model, Yolo, Plan). It must
// NOT touch Messages — this package owns that field. Nil is allowed: the
// print lane's header is thin, and ForkSnapshot then writes only what the
// parent already carries.
//
// The CHILD's header is the caller's job too, through afterFork: a fork's
// counters start at zero (that is what Session.Fork does) and a lane that
// keeps a cumulative usage readout (both of today's do) stamps that there.
type Fill func(*session.Session)

// ForkSnapshot performs the fork-snapshot half of a compaction and returns
// the session the run continues on:
//
//  1. parent.Messages ← agent history; fill(parent); Save(parent)  (snapshot)
//  2. child = parent.Fork()  — fresh id, ParentID → parent, counters zeroed
//  3. afterFork(child)       — the caller adopts the child as its live
//     session and zeroes its own counters (so Fill stamps zeros)
//  4. agent.Reset(Bootstrap(summary))
//  5. child.Messages ← agent history; Save(child)
//
// parent is untouched in memory and intact on disk, so `--resume <parent.ID>`
// still reaches every message ever exchanged.
//
// Error posture: a blank summary is refused up front (nil, ErrEmptySummary),
// before any write. A failed parent Save ABORTS (nil, err) — without the
// snapshot the reset would destroy the only copy of the history. A failed
// child Save returns (child, err): the child already holds the summary pair
// in memory, so the run can finish; only its disk copy is stale, and both
// callers surface that as a warning rather than a failure.
//
// Effort and Goal are copied explicitly because Session.Fork deliberately
// does not inherit them (they are runtime state, not identity) — a compacted
// child that lost them would resume with the wrong reasoning effort, or
// silently drop a running /goal.
// withoutLeadingSystem returns history minus a leading system message.
func withoutLeadingSystem(history []deepseek.Message) []deepseek.Message {
	if len(history) > 0 && history[0].Role == deepseek.RoleSystem {
		return history[1:]
	}
	return history
}

func ForkSnapshot(parent *session.Session, store *session.Store, ag History, summary string, fill Fill, afterFork func(*session.Session)) (*session.Session, error) {
	if parent == nil || store == nil || ag == nil {
		return nil, fmt.Errorf("compact: fork-snapshot needs a session, a store and an agent")
	}
	if err := Usable(summary); err != nil {
		return nil, err
	}
	return forkSnapshot(parent, store, ag, ag.Messages(), Bootstrap(summary), fill, afterFork)
}

// forkSnapshot is the write sequence ForkSnapshot and ForkSnapshotMidTurn
// share — kept in one place because its ORDER is the load-bearing part
// (package doc): snapshot the full history under the parent id, fork,
// reset the agent onto next, save the child. history is what gets
// archived (the caller captured it BEFORE any validation-free write).
func forkSnapshot(parent *session.Session, store *session.Store, ag History, history, next []deepseek.Message, fill Fill, afterFork func(*session.Session)) (*session.Session, error) {
	parent.Messages = history
	if fill != nil {
		fill(parent)
	}
	if err := store.Save(parent); err != nil {
		return nil, fmt.Errorf("compact: save snapshot %s: %w", parent.ID, err)
	}

	child := parent.Fork()
	child.Effort = parent.Effort
	child.Goal = parent.Goal
	if afterFork != nil {
		afterFork(child)
	}

	ag.Reset(next)
	// The CHILD transcript carries the compacted head only — no system line.
	// The system prompt's one authority is the header's SystemPrompt field
	// (Agent.Reset / agent.New both re-prepend it in memory, and a resume of a
	// stored system message is skipped anyway). Keeping a second copy on disk
	// would only create a third place for prompt drift, and the two-message
	// child head is the shape scripts/transcript-stats uses to recognise a
	// compaction child.
	child.Messages = withoutLeadingSystem(ag.Messages())
	if fill != nil {
		fill(child)
	}
	if err := store.Save(child); err != nil {
		return child, fmt.Errorf("compact: save child %s: %w", child.ID, err)
	}
	return child, nil
}

// InPlace is ForkSnapshot with the ids swapped, for a lane whose session id
// is held by a client that cannot be told to switch (ACP: the sessionId the
// editor keeps sending IS the transcript id). The conversation stays on
// live.ID; the full history moves to a fresh archive id:
//
//  1. live.Messages ← agent history; archive = live.Archive(); Save(archive)
//  2. pin live.Title if it was only ever derived (see below)
//  3. agent.Reset(Bootstrap(summary))
//  4. live.Messages ← agent history; live.ParentID ← archive.ID;
//     counters zeroed; Save(live)
//
// On disk the result has the same shape as a ForkSnapshot child — a
// two-message bootstrap head whose ParentID names the session holding
// every message ever exchanged — so transcript readers that recognise a
// compaction child keep working. The archive inherits live's old ParentID,
// so a branch lineage stays a chain: live → archive → live's old parent.
//
// Title: an untitled session is labelled by its first human message
// (session.FirstUserTitle), and after the reset that message is gone — the
// bootstrap turn is machine-written and skipped, so the label would jump to
// whatever the user types next. The derived title is therefore written into
// the header before the reset; a header title already set is left alone.
//
// Error posture mirrors ForkSnapshot: a failed archive Save ABORTS
// (nil, err) before the agent is touched; a failed live Save returns
// (archive, err) — the agent already continues on the summary, and the
// lane's next per-turn save rewrites the live file anyway. A blank summary
// (an upstream that answered 200 with no content) is refused up front:
// resetting onto it would silently empty the conversation's context.
func InPlace(live *session.Session, store *session.Store, ag History, summary string) (*session.Session, error) {
	if live == nil || store == nil || ag == nil {
		return nil, fmt.Errorf("compact: in-place compaction needs a session, a store and an agent")
	}
	if err := Usable(summary); err != nil {
		return nil, err
	}

	return inPlace(live, store, ag, ag.Messages(), Bootstrap(summary))
}

// inPlace is the write sequence InPlace and InPlaceMidTurn share — kept
// in one place because its ORDER is the load-bearing part (package doc):
// archive history under a fresh id, pin a derived title, reset the agent
// onto next, then save live pointing at the archive.
func inPlace(live *session.Session, store *session.Store, ag History, history, next []deepseek.Message) (*session.Session, error) {
	live.Messages = history
	archive := live.Archive()
	if err := store.Save(archive); err != nil {
		return nil, fmt.Errorf("compact: save archive %s: %w", archive.ID, err)
	}

	if live.Title == "" {
		live.Title = session.FirstUserTitle(store.Dir(), archive.ID)
	}

	ag.Reset(next)
	live.Messages = withoutLeadingSystem(ag.Messages())
	live.ParentID = archive.ID
	live.Turns, live.ToolCalls, live.Usage = 0, 0, deepseek.Usage{}
	if err := store.Save(live); err != nil {
		return archive, fmt.Errorf("compact: save compacted %s: %w", live.ID, err)
	}
	return archive, nil
}
