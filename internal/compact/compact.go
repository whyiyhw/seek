// Package compact is the ONE implementation of what /compact does to a
// session: snapshot the full history under the CURRENT session id, fork a
// child whose ParentID points at that snapshot, replace the agent's
// in-memory history with the two-message bootstrap pair carrying the
// summary, then write the child.
//
// Two lanes drive it:
//
//   - the TUI, at an explicit /compact or at a turn end that crossed the
//     configured trigger (internal/tui handleCompactDone / maybeAutoCompact);
//   - the print/json lane, once at process end (cmd/seek's
//     maybeCompactAtProcessEnd), which is also how `seek serve`'s per-message
//     `seek -p … --json` child gets auto-compact at all.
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
// inline under a 60s ceiling) and the lane-owned header fields (Turns /
// ToolCalls / Usage / Model / Yolo / Plan — passed in through Fill, because
// only the caller knows where its counters live).
package compact

import (
	"fmt"

	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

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
const (
	BootstrapUserPrefix     = "Here is a summary of our earlier conversation. Continue from this context:\n\n"
	BootstrapAssistantReply = "Understood — I have the context. Ready to continue."
)

// Bootstrap returns the history a compacted agent continues from.
// Agent.Reset re-prepends the system prompt itself, so the effective
// in-memory history is [system, bootstrap user, bootstrap assistant].
func Bootstrap(summary string) []deepseek.Message {
	return []deepseek.Message{
		{Role: deepseek.RoleUser, Content: BootstrapUserPrefix + summary},
		{Role: deepseek.RoleAssistant, Content: BootstrapAssistantReply},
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
// Error posture: a failed parent Save ABORTS (nil, err) — without the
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

	parent.Messages = ag.Messages()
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

	ag.Reset(Bootstrap(summary))
	// The CHILD transcript carries the bootstrap pair only — no system line.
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
