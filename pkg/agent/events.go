package agent

import "github.com/whyiyhw/seek/pkg/deepseek"

// Event is the interface implemented by all agent events. Use a type switch
// at the consumer to dispatch — concrete types live below.
type Event interface{ isEvent() }

// AgentStart is emitted once when Prompt begins.
type AgentStart struct{}

// AgentEnd is emitted once when Prompt returns. The whole-conversation
// Usage is the sum across all turns.
type AgentEnd struct {
	Usage     deepseek.Usage
	Turns     int
	ToolCalls int
	// Finish is the final turn's upstream finish_reason (without
	// "stream_error:"/"decode_error:" prefixes) or FinishTokenBudget,
	// FinishWallClock or FinishMaxTurns; empty when cancelled mid-turn.
	Finish string
}

// TurnStart begins a single LLM call iteration. Turns are zero-indexed.
type TurnStart struct{ Index int }

// FinishEmptyResponse marks a turn with no content, booked as the placeholder
// marker; it is not an upstream finish_reason. `--json` surfaces it as
// turn_end.finish_reason.
const FinishEmptyResponse = "empty_response"

// Round-level finish values (AgentEnd only): planned stops at a turn boundary,
// not errors; the transcript stays legal and a new prompt continues.

// FinishTokenBudget: the round's cumulative usage reached
// Config.MaxTotalTokens. Wire format: `--json` surfaces it as
// agent_end.finish_reason.
const FinishTokenBudget = "token_budget"

// FinishWallClock: the round ran past Config.MaxWallClock (either an
// in-flight model call was cut by the derived deadline, or the turn
// boundary saw the deadline passed).
const FinishWallClock = "wall_clock"

// FinishMaxTurns: Config.MaxTurns ran out without a final answer.
const FinishMaxTurns = "max_turns"

// TurnEnd terminates a turn after the LLM response (and any tool calls)
// have settled. Usage is just this turn's; sum yourself if you want total.
type TurnEnd struct {
	Index     int
	Usage     deepseek.Usage
	ToolCalls int
	// Finish classifies how this turn ended: the upstream finish_reason, or
	// FinishEmptyResponse when there was no content.
	Finish string
}

// MessageStart announces the start of a new assistant or tool-result message.
type MessageStart struct{ Message deepseek.Message }

// MessageDelta carries an incremental text chunk for the in-flight assistant
// message. Reasoning=true means the chunk is from a V4 thinking-mode
// `reasoning_content` stream (CoT), not the final answer.
type MessageDelta struct {
	Delta     string
	Reasoning bool
}

// MessageEnd carries the fully-assembled assistant message.
type MessageEnd struct{ Message deepseek.Message }

// ToolExecStart fires once per tool call before the tool runs.
type ToolExecStart struct {
	CallID string
	Name   string
	Args   string // raw JSON the LLM produced
}

// ToolDelta is an intermediate output chunk from a long-running streaming
// tool. Reasoning=true means the delta is chain-of-thought (foldable); false
// means it's the tool's actual answer text.
type ToolDelta struct {
	CallID    string
	Name      string
	Delta     string
	Reasoning bool
}

// ToolExecEnd fires once per tool call when the tool has produced a result
// (or errored). Result is fed back to the LLM in the next turn.
type ToolExecEnd struct {
	CallID string
	Name   string
	Result string
	Err    error
	// Args mirrors ToolExecStart.Args (raw JSON), for consumers that only see
	// the end event.
	Args string
}

// ToolImageAttached reports whether one image a tool offered was attached
// (Reason says why not); it fires after the batch is adjudicated, before its
// tool MessageStart events.
type ToolImageAttached struct {
	CallID, Name, Path string
	Asset              string
	Width, Height      int // as attached (0 when unknown, e.g. WebP)
	OrigW, OrigH       int // source dimensions; differ when downscaled
	Bytes              int // attached bytes
	Attached           bool
	Reason             string
}

// ErrorEvent surfaces a non-recoverable error mid-stream. The channel will
// still be closed after the event is delivered.
type ErrorEvent struct{ Err error }

// ModelMigrated reports that the provider retired the model and the same turn
// was re-issued on the replacement id, which Model() already returns. Reason
// is display only, never parsed.
type ModelMigrated struct {
	From   string
	To     string
	Reason string
}

// InjectedMessage reports that a queued user message was committed between two
// LLM calls of the same Prompt; Index is the turn it was inserted before.
const (
	// InjectedSourceUser is text the human queued mid-round.
	InjectedSourceUser = "user"
	// InjectedSourceGuidance is a deterministic hint from
	// Agent.Config.Guidance (pkg/agent/guidance.go).
	InjectedSourceGuidance = "guidance"
)

type InjectedMessage struct {
	Index   int
	Message deepseek.Message
	// Source is InjectedSourceUser or InjectedSourceGuidance. Empty on
	// events from before the field existed — readers must treat it as
	// InjectedSourceUser.
	Source string
	// Rule names the guidance rule that spoke (GuidanceNamer), empty for
	// user injections and for nameless guidance implementations. Wire
	// format for per-rule firing counts.
	Rule string
}

// PlanProposalApproved fires when the user approves a proposal; consumers MUST
// switch the permission policy to ModeAsk and the mode label to
// "plan-execute".
type PlanProposalApproved struct {
	Steps []string
}

// PlanProposalAdjustRequested fires when the user picked "adjust" or
// typed free-text feedback via the Other row. Permission policy and
// mode label stay in plan-analyze; the propose tool's result string
// already instructs the model to re-think and re-propose.
type PlanProposalAdjustRequested struct {
	Feedback string
}

// PlanProposalCancelled fires when the user picked "cancel" or pressed
// Esc on the propose picker. TUI consumers MUST toggle /plan off
// (permission → ModeAsk, mode label → "").
type PlanProposalCancelled struct{}

// PlanStep is one row of the live plan task list; Status matches the `plan`
// tool's Status constants.
type PlanStep struct {
	Text   string
	Status string
}

// PlanStepUpdated fires whenever the `plan` tool mutates the live task list
// (on Seed after propose-approval, or on each start/complete/skip call).
// CurrentIdx is the 0-based index of the step currently in_progress, or -1
// when no step is active.
type PlanStepUpdated struct {
	Steps      []PlanStep
	CurrentIdx int
}

// CompactStart: a mid-turn compaction is starting. The lane MUST call Ready
// after its pre-summary work (the PreCompact hook); the round waits for it (or
// ctx) before summarising.
type CompactStart struct {
	Used  int
	At    int
	ready chan<- struct{}
}

// Ready releases the summary. Non-blocking and safe to call more than once
// or on a zero CompactStart.
func (c CompactStart) Ready() {
	select {
	case c.ready <- struct{}{}:
	default:
	}
}

// CompactCommit hands a mid-turn summary to the lane, which MUST archive
// and reset the agent (compact.InPlaceMidTurn) on its event goroutine and
// then call Ack — the round blocks until it does, even past a cancel
// (the lane may be resetting the history at that moment). Ack(nil)
// means the agent's history WAS replaced (even if a later save of the
// live file failed: that is the lane's warning, not a failed compaction);
// Ack(err) means it was not touched.
type CompactCommit struct {
	Summary string
	// Usage is the summariser call's own usage (not part of the round's).
	Usage deepseek.Usage
	// Request is what the human asked for in this round: the prompt plus
	// anything injected while it ran.
	Request string
	// Images and Files are the prompt's own attachments; the summary is
	// text-only, so the lane puts them on the continuation turn.
	Images []deepseek.ImagePart
	Files  []deepseek.FilePart
	// TailFrom indexes Messages() at the last tool round's assistant
	// message, or is -1 when the round has none.
	TailFrom int

	ack chan<- error
}

// Ack reports the lane's outcome. Only the first call counts.
func (c CompactCommit) Ack(err error) {
	select {
	case c.ack <- err:
	default:
	}
}

// CompactEnd closes a mid-turn compaction. Err nil: the history was
// replaced and Estimate approximates the next request's size in tokens —
// the reading that fired it, with the history part swapped for the new
// history's estimate (for an immediate context-meter update). Err non-nil: nothing changed and the
// round continues uncompacted.
type CompactEnd struct {
	Err      error
	Estimate int
}

func (AgentStart) isEvent()                  {}
func (AgentEnd) isEvent()                    {}
func (TurnStart) isEvent()                   {}
func (TurnEnd) isEvent()                     {}
func (MessageStart) isEvent()                {}
func (MessageDelta) isEvent()                {}
func (MessageEnd) isEvent()                  {}
func (ToolExecStart) isEvent()               {}
func (ToolDelta) isEvent()                   {}
func (ToolExecEnd) isEvent()                 {}
func (ToolImageAttached) isEvent()           {}
func (ErrorEvent) isEvent()                  {}
func (ModelMigrated) isEvent()               {}
func (InjectedMessage) isEvent()             {}
func (PlanProposalApproved) isEvent()        {}
func (PlanProposalAdjustRequested) isEvent() {}
func (PlanProposalCancelled) isEvent()       {}
func (PlanStepUpdated) isEvent()             {}
func (CompactStart) isEvent()                {}
func (CompactCommit) isEvent()               {}
func (CompactEnd) isEvent()                  {}
