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
	// Finish is the upstream finish_reason of the FINAL completed turn
	// ("stop" / "length" / "max_tokens" / "refusal" / "content_filter"
	// / …; lane-normalised vocabulary, never the "stream_error:" /
	// "decode_error:" prefixes), or one of the seek-side round-level
	// classifications below (FinishTokenBudget, FinishWallClock,
	// FinishMaxTurns) when the loop stopped on a bound rather than on a
	// model answer. It is the typed signal consumers use
	// to classify HOW the conversation ended — the ACP backend maps it
	// onto the protocol's stopReason (max_tokens for the
	// finish_reason=length family) instead of string-matching notice
	// text. Empty when the prompt was cancelled mid-turn (the turn
	// never completed, so there is no honest finish to report).
	Finish string
}

// TurnStart begins a single LLM call iteration. Turns are zero-indexed.
type TurnStart struct{ Index int }

// FinishEmptyResponse is the seek-side turn classification for a turn
// where the upstream returned no content at all (reasoning-only or
// completely empty). It is NOT an upstream finish_reason — the wire
// reason was "stop" — but the turn's assistant content is the in-band
// emptyResponseMarker placeholder, not an answer (card c_jxwsfz). Wire
// format: `--json` surfaces it as turn_end.finish_reason so programmatic
// consumers branch on a value instead of matching the Chinese marker
// text.
const FinishEmptyResponse = "empty_response"

// seek-side round-level finish classifications (AgentEnd.Finish only —
// never a TurnEnd value, since a turn that settles is an upstream
// event). Each marks a PLANNED stop at a turn boundary, not an error:
// no ErrorEvent fires, the transcript is legal and saved, and sending
// another prompt continues the conversation.

// FinishTokenBudget: the round's cumulative usage reached
// Config.MaxTotalTokens. Vocabulary follows internal/goal's StopBudget
// ("token_budget"). Wire format: `--json` surfaces it as
// agent_end.finish_reason.
const FinishTokenBudget = "token_budget"

// FinishWallClock: the round ran past Config.MaxWallClock (either an
// in-flight model call was cut by the derived deadline, or the turn
// boundary saw the deadline passed).
const FinishWallClock = "wall_clock"

// FinishMaxTurns: the round exhausted Config.MaxTurns without the model
// settling on a final answer (every iteration ended in a tool round or a
// continuation). Same vocabulary the Stop hook already reported
// ("max_turns"); AgentEnd.Finish used to leak the last tool turn's
// upstream "tool_calls" here, which made a cut round look like a
// finished one on every surface that classified by Finish.
const FinishMaxTurns = "max_turns"

// TurnEnd terminates a turn after the LLM response (and any tool calls)
// have settled. Usage is just this turn's; sum yourself if you want total.
type TurnEnd struct {
	Index     int
	Usage     deepseek.Usage
	ToolCalls int
	// Finish classifies how THIS turn ended. Normally the upstream
	// finish_reason ("stop" / "tool_calls" / "length" / "refusal" …,
	// same vocabulary as AgentEnd.Finish); FinishEmptyResponse when the
	// upstream produced no content and the turn was booked with the
	// in-band placeholder marker. Consumers that only need the run's
	// overall outcome keep reading AgentEnd.Finish.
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

// ToolDelta is an intermediate output chunk from a long-running
// streaming tool. The CallID and Name match
// the surrounding ToolExecStart/ToolExecEnd pair so the TUI can route
// deltas to the right live region. Reasoning=true means the delta is
// chain-of-thought (foldable); false means it's the tool's actual
// answer text.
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
	// Args mirrors ToolExecStart.Args (raw JSON the LLM produced).
	// Consumers that only see the end event — the ACP mapping, which
	// builds tool_call_update content (e.g. edit's diff block) from the
	// args — need it without re-plumbing the start event through.
	Args string
}

// ToolImageAttached reports the verdict on one image a tool offered
// (read on an image file; docs/prd/feature-read-vision.md §4.2). It fires
// after the batch is adjudicated in call order, before the batch's tool
// MessageStart events. Attached=true: the image rides the user message
// appended after the batch, stored as Asset. Attached=false: Reason says
// why (non-vision model, limits, decode failure) — the same text the
// model sees in the tool result's status line. ToolExecEnd is unchanged
// and still carries only the tool's own text.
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

// ModelMigrated reports that the provider retired the model this turn was
// issued on and the agent re-issued the SAME turn on the id the provider
// named as its replacement (llm.ModelDeprecatedError). It is an advisory
// notice, not an error: the round continues uninterrupted, and the only
// consumer-visible effect is that every later request in this session
// carries the new id.
//
// Consumers SHOULD update the surfaced model (TUI status bar / picker,
// ACP configOptions) so the user is not looking at a stale selection —
// the agent's own Model() already returns the new id by the time this
// event is emitted, and the session header is rewritten from it at the
// next save.
//
// Reason is the provider's own wording ("" when it sent none) — display
// only, never parsed.
type ModelMigrated struct {
	From   string
	To     string
	Reason string
}

// InjectedMessage reports that a user message queued via
// Agent.QueueUserMessage was committed to history at a turn boundary —
// i.e. between two LLM calls of the SAME Prompt round, not at its end.
//
// Consumers use it to show the user their text actually landed mid-round
// (the TUI prints one `↪ inserted` line), and to distinguish an injected
// turn boundary from the ordinary queue/steer path, which fires only
// after the whole round returns.
//
// Index is the turn the message was inserted BEFORE: the next LLM call
// will be turn Index. Message is the committed message verbatim (its
// Content already carries the mode reminder suffix, like every other
// user turn).
//
// Source says who authored it (InjectedSourceUser or
// InjectedSourceGuidance) — wire format for the TUI's rendering and for
// a trace report splitting human break-ins from machine hints.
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

// PlanProposalApproved fires when the propose tool returns and the user
// picked "approve". TUI consumers MUST switch permission policy to
// ModeAsk and update the mode reminder label to "plan-execute".
// Steps is the proposal verbatim (the same slice the model passed to
// propose.Tool); v2 panel rendering will subscribe to this event to
// render the approved scope.
//
// See docs/prd/archive/feature-plan-mode.md §2.3 for the broader contract.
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

// PlanStep is one row of the live plan task list. Status values match
// the `plan` tool's Status constants verbatim ("pending" / "in_progress"
// / "completed" / "skipped"); the string form keeps the agent event
// layer free of an import on internal/tools/plan.
type PlanStep struct {
	Text   string
	Status string
}

// PlanStepUpdated fires whenever the `plan` tool mutates the live task
// list (on Seed after propose-approval, or on each start/complete/skip
// call). TUI consumers should mirror Steps + CurrentIdx into their
// model and re-render. CurrentIdx is the 0-based index of the step
// currently in_progress, or -1 when no step is active.
type PlanStepUpdated struct {
	Steps      []PlanStep
	CurrentIdx int
}

// CompactStart: a mid-turn compaction is starting (midturn.go). Used is
// the reading that fired it (or, on the overflow fallback, the estimate
// of the rejected history); At is the effective trigger.
//
// The lane MUST call Ready once it has done its pre-summary work (the
// PreCompact hook): the out channel is buffered, so without this handshake
// the summariser request could race ahead of the hook. The round waits for
// Ready (or ctx) before summarising.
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
	// Images and Files are the prompt's own attachments. The prompt's
	// user message is summarised away (and the summary is text-only), so
	// the lane puts them on the continuation turn — a "match this
	// screenshot" task must still see the screenshot after compaction.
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
