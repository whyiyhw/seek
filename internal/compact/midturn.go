package compact

// Mid-turn compaction. Plan batches go before the continuation turn because
// DeepSeek thinking mode requires reasoning_content on every tool-call turn
// after the last user message; the tail keeps its ReasoningContent for the
// same reason.

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/whyiyhw/seek/internal/machineuser"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/internal/tools/plan"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// MidTurnContinuePrefix is wire format: internal/machineuser recognises it so
// readers never take it for the human's words.
const MidTurnContinuePrefix = "[compact: mid-turn] "

// midTurnRequestCap bounds the quoted request: the continuation turn rides
// every later request of the session, and a pasted 200 KiB prompt is what
// the summary already covers.
const midTurnRequestCap = 4 << 10

// midTurnTruncMarker ends a capped request.
const midTurnTruncMarker = "…[truncated]"

// MidTurnContinue builds the continuation user turn; the caller must attach
// the prompt's images and files, since the summary is text-only.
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

// MidTurnCarry returns the plan-state batches verbatim, whole batches so every
// tool_call keeps its result. Pass only the history before the tail.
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

// MidTurnBootstrap returns the history a mid-turn compaction continues from;
// carry sits inside the bootstrap pair so it belongs to a finished turn.
func MidTurnBootstrap(summary string, cont deepseek.Message, carry, tail []deepseek.Message) []deepseek.Message {
	boot := Bootstrap(summary)
	out := make([]deepseek.Message, 0, 3+len(carry)+len(tail))
	out = append(out, boot[0])
	out = append(out, carry...)
	out = append(out, boot[1], cont)
	out = append(out, tail...)
	return out
}

// tailFrom < 0 means no tool round; a tail not starting on an assistant
// message would strand tool results and is refused.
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

// InPlaceMidTurn is InPlace for an in-flight turn. tailFrom indexes
// ag.Messages() (system included) at the last tool round's assistant message,
// or < 0; validation precedes any write.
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

// ForkSnapshotMidTurn is ForkSnapshot for an in-flight turn; validation
// precedes any write.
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
