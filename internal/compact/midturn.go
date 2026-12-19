package compact

// midturn.go — compaction in the MIDDLE of a turn (docs/design/midturn-compact.md).
//
// The turn-end shape (Bootstrap) assumes the conversation is at rest: the
// next thing on the wire is the human's next message. Mid-turn, the agent
// loop is about to send another request on its own, so the rewritten
// history has to carry what the model was in the middle of:
//
//	[system] [U: bootstrap+summary] [plan-state batches, verbatim] [A: ack]
//	[U: MidTurnContinue — the request being worked on] [the tail, verbatim]
//
// The plan batches sit BEFORE the continuation turn on purpose: they come
// from earlier turns, and DeepSeek's thinking mode demands reasoning_content
// on every tool-call assistant AFTER the last user message (measured
// 2026-12-18: the same reasoning-less call is accepted before the last user
// message, 400 after). A plan approved on a lane that records no reasoning
// would otherwise break the next request.
//
// The tail is the last tool round as it was appended (assistant with its
// tool_calls AND ReasoningContent — DeepSeek V4 rejects a replayed
// tool-call turn without its reasoning — every tool result, the read-vision
// image message, and anything committed after it). The plan batches are the
// ones plan.StateCallIndices names, so plan.ReconstructFromTranscript folds
// the same state from the compacted history as from the full one.

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/whyiyhw/seek/internal/machineuser"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/internal/tools/plan"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// MidTurnContinuePrefix opens the continuation turn. It is wire format:
// internal/machineuser recognises it (kind CompactMidTurn) so session
// readers never take it for the human's words — reword only by keeping
// the opening.
const MidTurnContinuePrefix = "[compact: mid-turn] "

// midTurnRequestCap bounds the quoted request: the continuation turn rides
// every later request of the session, and a pasted 200 KiB prompt is what
// the summary already covers.
const midTurnRequestCap = 4 << 10

// midTurnTruncMarker ends a capped request.
const midTurnTruncMarker = "…[truncated]"

// MidTurnContinue builds the continuation user turn. request is what the
// human asked for in this turn (the prompt plus anything injected while it
// ran); reminder is the agent's mode reminder, appended last like every
// other machine-written user turn. The lane then puts the prompt's own
// images and files on it (agent.CompactCommit.Images / .Files): the
// prompt's message is summarised away, and the summary is text-only.
func MidTurnContinue(request, reminder string) deepseek.Message {
	var b strings.Builder
	b.WriteString(MidTurnContinuePrefix)
	b.WriteString("Context was compacted in the middle of the current task; the summary above covers what came before.")
	if r := strings.TrimSpace(request); r != "" {
		b.WriteString(" The request you are working on was:\n\n")
		b.WriteString(capRequest(r))
		b.WriteString("\n\n")
	} else {
		b.WriteString(" ")
	}
	b.WriteString("Continue the task from where you left off. Any approved plan's calls appear verbatim above this message and your most recent tool round follows it — do not redo work they show as done.")
	b.WriteString(reminder)
	return deepseek.Message{Role: deepseek.RoleUser, Content: b.String()}
}

func capRequest(s string) string {
	if len(s) <= midTurnRequestCap {
		return s
	}
	cut := midTurnRequestCap
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + midTurnTruncMarker
}

// batchEnd returns the end (exclusive) of the tool batch whose assistant
// message sits at a: the contiguous tool results after it, plus the
// read-vision image message that follows them.
func batchEnd(msgs []deepseek.Message, a int) int {
	e := a + 1
	for e < len(msgs) && msgs[e].Role == deepseek.RoleTool {
		e++
	}
	if e < len(msgs) && machineuser.IsToolImage(msgs[e]) {
		e++
	}
	return e
}

// MidTurnCarry returns the plan-state batches of msgs, verbatim and in
// order: each assistant message plan.StateCallIndices names, with its
// whole tool batch (other calls in the same batch ride along so every
// tool_call keeps its result). Callers pass the history BEFORE the tail so
// nothing is carried twice. A leading system message is ignored.
func MidTurnCarry(msgs []deepseek.Message) []deepseek.Message {
	var out []deepseek.Message
	next := 0 // first index not yet copied: batches never overlap
	for _, a := range plan.StateCallIndices(msgs) {
		if a < next {
			continue
		}
		e := batchEnd(msgs, a)
		out = append(out, msgs[a:e]...)
		next = e
	}
	return out
}

// MidTurnBootstrap returns the history a mid-turn compaction continues
// from (Agent.Reset re-prepends the system prompt itself). The carry goes
// inside the bootstrap pair — between the summary turn and its ack — so it
// belongs to a finished turn (see the file comment), and the current turn
// starts cleanly at the continuation.
func MidTurnBootstrap(summary string, cont deepseek.Message, carry, tail []deepseek.Message) []deepseek.Message {
	boot := Bootstrap(summary)
	out := make([]deepseek.Message, 0, 3+len(carry)+len(tail))
	out = append(out, boot[0])
	out = append(out, carry...)
	out = append(out, boot[1], cont)
	out = append(out, tail...)
	return out
}

// splitTail validates tailFrom against history and returns the history
// before the tail and the tail itself. tailFrom < 0 means "no tool round
// to keep". A tail that does not start on an assistant message would
// strand tool results without their call — refused before any write.
func splitTail(history []deepseek.Message, tailFrom int) (before, tail []deepseek.Message, err error) {
	if tailFrom < 0 {
		return history, nil, nil
	}
	if tailFrom >= len(history) {
		return nil, nil, fmt.Errorf("compact: mid-turn tail index %d out of range (history %d)", tailFrom, len(history))
	}
	if history[tailFrom].Role != deepseek.RoleAssistant || len(history[tailFrom].ToolCalls) == 0 {
		return nil, nil, fmt.Errorf("compact: mid-turn tail index %d is a %s message, not a tool-call turn", tailFrom, history[tailFrom].Role)
	}
	return history[:tailFrom], history[tailFrom:], nil
}

// InPlaceMidTurn is InPlace for a turn still in flight: same order (archive
// saved → agent reset → live saved), same error posture, but the agent is
// reset onto MidTurnBootstrap so the running turn can send its next
// request at once. tailFrom indexes ag.Messages() (system message
// included) and must point at the last tool round's assistant message, or
// be < 0 when there is none.
//
// Every validation happens before the first write: a bad tail index or a
// blank summary returns (nil, err) with nothing touched.
func InPlaceMidTurn(live *session.Session, store *session.Store, ag History, summary string, cont deepseek.Message, tailFrom int) (*session.Session, error) {
	if live == nil || store == nil || ag == nil {
		return nil, fmt.Errorf("compact: mid-turn compaction needs a session, a store and an agent")
	}
	if err := Usable(summary); err != nil {
		return nil, err
	}
	history := ag.Messages()
	before, tail, err := splitTail(history, tailFrom)
	if err != nil {
		return nil, err
	}
	// MidTurnBootstrap builds a fresh slice, so the new history shares no
	// backing array with the archived one.
	return inPlace(live, store, ag, history, MidTurnBootstrap(summary, cont, MidTurnCarry(before), tail))
}

// ForkSnapshotMidTurn is ForkSnapshot for a turn still in flight (the TUI
// and print/json lanes): the conversation moves to a fresh CHILD session
// (parent untouched in memory, intact on disk under its own id), and the
// agent is reset onto MidTurnBootstrap so the running turn can send its
// next request at once. On disk the child carries the compacted head
// (summary turn, plan carry, ack, continuation, tail) with ParentID →
// parent; the parent keeps the full history.
//
// Validation (blank summary, tail index) happens before the first write:
// a bad tail index or a blank summary returns (nil, err) with nothing
// touched.
func ForkSnapshotMidTurn(parent *session.Session, store *session.Store, ag History, summary string, cont deepseek.Message, tailFrom int, fill Fill, afterFork func(*session.Session)) (*session.Session, error) {
	if parent == nil || store == nil || ag == nil {
		return nil, fmt.Errorf("compact: mid-turn compaction needs a session, a store and an agent")
	}
	if err := Usable(summary); err != nil {
		return nil, err
	}
	history := ag.Messages()
	before, tail, err := splitTail(history, tailFrom)
	if err != nil {
		return nil, err
	}
	return forkSnapshot(parent, store, ag, history, MidTurnBootstrap(summary, cont, MidTurnCarry(before), tail), fill, afterFork)
}
