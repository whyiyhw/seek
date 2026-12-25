// Package agent is the DeepSeek-aware agent runtime: an LLM call + tool
// dispatch loop that emits a stream of typed Events on a channel.
//
// Two provider paths coexist (PRD §4.1):
//   - DeepSeek first-class: Config.Client != nil → full specialised path
//     with cache stats, reasoner stripping, and streaming tool-call assembly.
//   - Second-tier via llm.Provider: Config.Provider != nil → translates
//     deepseek.Message ↔ llm.Message and drives the generic ChatStream API.
//     DeepSeek-exclusive features (cache hit ratio, Reasoner) are not
//     available on this path; the TUI renders a banner to make that clear.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/whyiyhw/seek/internal/agenthook"
	"github.com/whyiyhw/seek/internal/budget"
	"github.com/whyiyhw/seek/internal/modelcap"
	"github.com/whyiyhw/seek/internal/redact"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/deepseek"
	"github.com/whyiyhw/seek/pkg/llm"
)

// Config configures a new Agent. Exactly one of Client or Provider must
// be set; they are mutually exclusive provider paths.
type Config struct {
	// Client is the DeepSeek first-class path (PRD §4.1). Set this for
	// DeepSeek models; all DeepSeek-specific features are available.
	Client *deepseek.Client
	// Provider is the second-tier path (Anthropic / OpenAI / Gemini /
	// compatible). DeepSeek-exclusive features are unavailable on this path.
	Provider llm.Provider

	Model        string          // defaults to deepseek.ModelV41Flash / provider default
	SystemPrompt string          // optional
	Tools        *tools.Registry // optional — nil means no tools
	MaxTurns     int             // safety bound; defaults to 200
	MaxTokens    int             // completion token cap per call; 0 → defaultMaxTokens
	// MaxTotalTokens caps the CUMULATIVE tokens one Prompt round may
	// spend (sum of every turn's usage). <= 0 → the built-in safety
	// default (defaultMaxTotalTokens). Checked at the turn boundary —
	// after a tool round's results are committed and before the next
	// model call is paid for — so a stop never leaves an assistant
	// tool_calls message without its tool results (that would poison
	// every later request), and a final answer turn that happens to
	// cross the line still settles normally. The stop is planned, not
	// an error: AgentEnd.Finish is FinishTokenBudget and no ErrorEvent
	// fires.
	MaxTotalTokens int
	// MaxWallClock caps the wall-clock duration of one Prompt round.
	// <= 0 → the built-in safety default (defaultMaxWallClock). A
	// deadline is derived from the caller's ctx so an in-flight model
	// call is bounded, and the turn boundary stops the loop before the
	// next one. A stop from this deadline reports AgentEnd.Finish =
	// FinishWallClock; a caller-side expiry (Esc, an outer driver
	// deadline) still takes the canceled path.
	MaxWallClock time.Duration

	AutoContinue bool // if true, inject autoContinueText on text-only turns so the model resumes mid-task without user input

	// Effort, when non-empty, is the per-request reasoning effort ("low" |
	// "high" | "max"; "" = no override). Sourced from the session header
	// so a /effort selection persists across resume (the CLI's --effort
	// can set "low", which the TUI picker doesn't offer — card c_trrsn7).
	// What each lane does with it:
	//   - DeepSeek path (Client != nil): sent as reasoning_effort and
	//     force-enables Thinking regardless of ShouldEnableThinking(Model).
	//   - second-tier path (Provider != nil): forwarded as
	//     llm.ChatRequest.ReasoningEffort; whether it reaches the wire is
	//     the adapter's choice. The OpenCode Go lane's client opts in
	//     (its gateway accepts the key); every other adapter ignores it,
	//     so their request bytes are unchanged. Anthropic / Gemini keep
	//     their own thinking knobs out of band.
	Effort string

	// Temperature, when non-nil, is the sampling temperature on every
	// request, both lanes. nil = the provider's own default and NO
	// temperature key on the wire, which is what keeps a session that
	// never sets it byte-identical to its pre-knob form (prefix-cache
	// discipline). A pointer, not a float: explicit 0 and "absent" are
	// different requests (0 is the determinism pin the judge lane wants,
	// and it must survive the zero-value collapse).
	//
	// Range validation lives at the boundary that accepts user input
	// (cmd/seek --temperature checks 0..2); the agent forwards verbatim
	// so a lane with a narrower range (Anthropic: 0..1) answers with the
	// vendor's own 400 instead of a silently clamped number.
	Temperature *float64

	// SafetyCheck, when non-empty, is sent as
	// deepseek.ChatRequest.SafetyCheck on every DeepSeek-lane request
	// ("high" — the only documented level; cmd/seek maps
	// config.SafetyCheckLevel() into it once per session). Empty = the
	// key is absent from the wire body so text-only requests stay
	// byte-identical (prefix-cache discipline). DeepSeek lane only: the
	// second-tier llm.ChatRequest has no such field. A fixed session
	// posture, not a per-turn knob — changing it mid-conversation would
	// alter every subsequent request body (the discipline /lang follows).
	//
	// When the check flags a response, runTurnDeepSeek records the
	// in-band safetyRefusalMarker instead of failing the turn.
	SafetyCheck string

	// ModeLabel is the current permission mode label for per-message
	// injection. Empty string → no reminder (the system-prompt tool
	// descriptions already cover Ask/Deny behaviour). Non-empty values
	// ("yolo", "plan") append a short mode reminder to every
	// user turn so the model immediately knows when /yolo or /plan
	// has changed the policy without invalidating the prefix
	// cache (the reminder is at the tail of the user message — only
	// those few bytes differ across turns).
	ModeLabel string

	// AskTools says whether this agent's registry carries the picker
	// tools (ask_user + propose). It does NOT gate anything — it picks
	// the WORDING of the plan-mode reminders: with the tools mounted
	// they name propose()/ask_user, and on a lane without them (print /
	// json / rpc / goal / autopilot / benchmark) they ask for the plan
	// as a prose answer instead. An instruction naming a tool the model
	// cannot call is an invitation to an "unknown tool" turn (card
	// c_agq2v4). A fixed per-session posture, like every other field
	// here: the reminder bytes must stay identical across turns.
	AskTools bool

	// SessionID, when non-nil, is read before every second-tier LLM
	// request and sent as ChatRequest.SessionID — which the openai
	// client emits as x-opencode-session, the OpenCode Go lane's
	// per-conversation routing/prompt-cache contract. A func, not a
	// string: /compact forks the session under a new ID while the
	// agent object lives on, so the value must be read live at each
	// call (same pattern as cmd/seek's planBridge.sessionID). nil or
	// "" = no session identity (deepseek path, --no-save, tests) and
	// the header is simply not sent.
	SessionID func() string

	// InitialMessages, if non-empty, seeds the agent's history.
	// Used by --resume / --continue to restore a saved session. The
	// SystemPrompt is still placed first; InitialMessages are
	// appended after, in order.
	InitialMessages []deepseek.Message

	// ImageLoader, when set, materialises Asset-only image parts
	// (feature-vision) into data: URLs on every DeepSeek-path request
	// — the send-time sibling of StripReasoningContent's cleanup
	// station. nil disables resolution: messages keep their Asset
	// references and the request fails fast at marshal time if any
	// unresolved images are present (defensive — main wires this
	// whenever a session exists).
	ImageLoader deepseek.ImageLoader

	// FileResolver, when set, materialises Asset-referenced documents
	// into live Files API ids on every DeepSeek-path request
	// (feature-deepseek-app-api F4) — lazily uploading a part that has
	// none and re-uploading one whose recorded expiry has passed. It is
	// the send-time sibling of ImageLoader and carries the session's
	// transport cache, so one instance must live as long as the
	// session's agent (cmd/seek builds it once). nil leaves file parts
	// untouched: live ids still send, anything unhealable degrades to an
	// in-band note inside ResolveFiles.
	FileResolver *deepseek.FileResolver

	// ToolImages turns on read-vision (docs/prd/feature-read-vision.md):
	// a tool that reads an image offers it through a ctx sink, and the
	// agent attaches it to a user message appended after the batch. The
	// zero value is OFF, and off means every tool result stays
	// byte-identical to before the feature. cmd/seek sets it from config
	// read.view_images (default on). When on but the model cannot see
	// images, or ImageLoader / ToolImageStore is nil, the image is not
	// attached and the tool result says why in one status line.
	ToolImages bool

	// ToolImageStore persists attached tool images as assets and sizes
	// assets for the session image budget (see ToolImageStore).
	ToolImageStore ToolImageStore

	// Hooks, when non-nil, receive lifecycle callbacks: PrePrompt /
	// PreToolUse decorators (synchronous, ordered, can mutate the
	// request) and PreTurn / PostTurn / PostToolUse / Stop observers
	// (read-only). In production this is a *hooks.Registry; the agent
	// sees only the kernel-side interface (internal/agenthook) so the
	// hook machinery stays out of the kernel. A nil interface is a
	// no-op (see Agent.hooks); a typed-nil *hooks.Registry is too, its
	// dispatch helpers being nil-receiver safe.
	//
	// Session lifecycle hooks (SessionStart / SessionEnd) are fired
	// by the caller (typically cmd/seek/main.go), not by the agent —
	// the agent doesn't know when its host program is "done".
	Hooks agenthook.Hooks

	// PrepareMessages, when non-nil, runs as the final transform on
	// the message slice immediately before every ChatRequest is sent
	// — AFTER deepseek.StripReasoningContent has cleaned up
	// reasoning_content / predicted_next, but BEFORE the bytes leave
	// the process.
	//
	// Used by v4 柱 D (internal/suggester.InjectCalibration) to insert
	// a synthetic system note before the latest user message when the
	// prior turn's prediction missed. Kept generic — any future
	// "tweak messages just before send" feature can use the same
	// hook without modifying agent internals.
	//
	// Contract: must be PURE (no side effects); returning the input
	// unchanged is a valid no-op; must not mutate the input slice
	// (caller may reuse it later).
	PrepareMessages func([]deepseek.Message) []deepseek.Message

	// Guidance, when non-nil, is consulted once per settled turn for a
	// deterministic hint to inject at the next turn boundary
	// (pkg/agent/guidance.go, internal/guidance). nil = off.
	//
	// It runs on the agent's goroutine between turns and must not
	// block. Returning "" is the normal case. A hint lands as a
	// user-role message at the tail, so the prefix cache keeps hitting;
	// a real user injection (QueueUserMessage) supersedes it in the
	// same boundary — the human's text is always the more specific
	// instruction.
	//
	// The interface is deliberately narrow (one call, one string): the
	// decision of WHEN a hint is worth saying is internal/guidance's,
	// and keeping it out of this package is what lets that judgement be
	// retuned against measured trace data without touching the loop.
	Guidance Guidance
}

// Completion-token budgets. defaultMaxTokens is the historical cap
// (4096 → 8192 → 16384, each predating thinking-mode semantics).
// effortMaxMaxTokens aligns /effort max with DeepSeek's own implicit
// budget: when max_tokens is omitted the API defaults to 8K
// non-thinking / 64K thinking (api-docs.deepseek.com, Chat
// Completions). Reasoning tokens draw from the same budget as content
// (pitfalls.md "side-channel suggested-reply"), so a max-effort turn
// under the 16K cap routinely truncates with all budget spent on
// hidden reasoning and an empty content field.
const (
	defaultMaxTokens   = 16384
	effortMaxMaxTokens = 65536
)

// Round-level safety bounds (Config.MaxTotalTokens / Config.MaxWallClock).
// A round is one Prompt() call — an agent can chain tool turns there for
// a long time with only MaxTurns as a backstop, and the measured tail
// (2026-12) is expensive: of ~1085 recent sessions the 95th-percentile
// round burned ~25M tokens and the worst ~177M. The defaults sit far
// above healthy work (>=100M fired on ~1-2 sessions in two months) so
// they act as a brake on runaways, not a working budget; callers that
// want a real budget pass an explicit value (cmd/seek --max-total-tokens
// / --max-wall-clock).
const (
	defaultMaxTotalTokens = 100_000_000   // ~100M cumulative tokens per Prompt round
	defaultMaxWallClock   = 2 * time.Hour // per Prompt round, model + tools
)

// Agent holds the persistent state for one conversation. It is NOT safe for
// concurrent calls to Prompt; one Prompt at a time per Agent.
type Agent struct {
	mu       sync.RWMutex
	cfg      Config
	messages []deepseek.Message

	// explicitMaxTokens records whether Config.MaxTokens carried a
	// real user value at New() time (vs the <=0 → default fill). It
	// gates turnMaxTokens' effort linkage: an explicit --max-tokens
	// must keep winning over any effort-derived budget.
	explicitMaxTokens bool

	// currentEvents is the event sink for the in-flight Prompt call.
	// Set at the start of Prompt's goroutine, cleared (via defer) when
	// the goroutine exits. EmitEvent reads this field to forward
	// out-of-band events from tools (e.g. propose's approve/adjust/
	// cancel side effects). nil when no Prompt is active — EmitEvent
	// is then a no-op.
	//
	// Concurrency: Prompt is single-threaded by contract (see type
	// comment); the goroutine that sets/clears this field is the same
	// one that dispatches tools and therefore the same one that calls
	// EmitEvent. No mutex needed.
	currentEvents chan<- Event

	// injectMu guards the mid-turn injection queue (inject.go). It is
	// the ONE field written from another goroutine than Prompt's — the
	// TUI calls QueueUserMessage while a turn streams. The rest of the
	// struct keeps the single-threaded contract; keeping this narrow is
	// what lets that contract stay true.
	injectMu     sync.Mutex
	injectQueue  []string
	injectActive bool

	// midTurn is the mid-turn compaction wiring (midturn.go); nil = off.
	// Written by SetMidTurnCompact under mu, read once per Prompt.
	midTurn *MidTurnCompact

	// redactor masks credential VALUES in tool output before they reach
	// a deepseek.Message (and therefore the session JSONL). Built ONCE
	// in New from the process environment — the childenv name set is
	// captured at the session boundary, never re-read per turn (the
	// session-date discipline). nil when the environment carries no
	// credential values, and a nil Redactor is a no-op.
	redactor *redact.Redactor
}

// SetModel changes the active model. Safe to call between (not during) turns.
// The change takes effect on the next Prompt call.
func (a *Agent) SetModel(model string) {
	a.cfg.Model = model
}

// SetLane swaps the whole provider lane — the (Provider, Client, Model)
// triple — in one step. Provider and Client are mutually exclusive by
// construction (nil Provider ⇒ first-class DeepSeek Client lane), so a
// mid-provider switch (deepseek ↔ glm) must rewrite both halves together
// or runTurn's dispatch (cfg.Provider != nil) would read a torn lane.
// Same contract as SetModel: safe to call between (not during) turns;
// takes effect on the next Prompt call. The ACP backend is the caller —
// the transport layer rejects session/set_config_option while a prompt
// is in flight, so no concurrent turn can observe the swap (see
// internal/acp/server.go dispatch for the happens-before argument).
// Downstream readers that resolve the lane at call time (runTurn,
// summariseLLM) follow automatically; consumers that captured a client
// reference at construction (subagent routes) deliberately do NOT.
func (a *Agent) SetLane(provider llm.Provider, client *deepseek.Client, model string) {
	a.cfg.Provider = provider
	a.cfg.Client = client
	a.cfg.Model = model
}

// Model returns the active model id. Mirrors Effort()'s role: callers
// that need the CURRENT model at a moment other than construction
// (e.g. the ACP backend routing pasted images, runPrint picking the
// vision gate) read it off the agent instead of holding a second copy.
func (a *Agent) Model() string {
	return a.cfg.Model
}

// SetEffort changes the reasoning_effort override. Empty string clears
// the override (model default behaviour). Safe to call between (not
// during) turns; takes effect on the next Prompt call.
func (a *Agent) SetEffort(effort string) {
	a.cfg.Effort = effort
}

// Effort returns the current reasoning_effort override ("" when none).
// Exposed so adjacent components can mirror the session-level setting
// without holding a second copy of the state.
func (a *Agent) Effort() string {
	return a.cfg.Effort
}

// MaxTurns returns the effective agent-loop turn bound (the filled default
// when Config.MaxTurns was <= 0). Read by stop notices that name the bound
// the round hit.
func (a *Agent) MaxTurns() int {
	return a.cfg.MaxTurns
}

// turnMaxTokens returns the completion cap for a turn request — the ONE
// authority, for BOTH lanes. It used to be DeepSeek-only: runTurnLLM read
// cfg.MaxTokens directly, so `/effort max` never raised the second-tier
// cap and every second-tier turn went out at a flat 16K regardless of the
// model's real ceiling (card c_rnhce7).
//
// Two steps:
//  1. the effort-linked base — an explicit --max-tokens wins unchanged
//     (it is a user's deliberate choice, and it already beats the effort
//     linkage by documented contract); otherwise /effort max gets the 64K
//     thinking budget DeepSeek itself would apply when max_tokens is
//     omitted, every other effort state keeps the historical 16K;
//  2. clamp ONLY the DERIVED base to the model's known output ceiling
//     (internal/budget — a model-keyed fact, same table shape as the
//     context window). 16K/64K are DeepSeek-calibrated numbers; on a lane
//     whose model caps output lower (gpt-4o 16K, gemini 8K, claude-3.5
//     8K) sending 64K is a hard 400 on the first turn — a number WE
//     invented must never be able to fail a request.
//
// An explicit --max-tokens is deliberately NOT clamped. Our ceiling table
// can be stale and under-report (the budget package accepts that: a
// conservative table is the safe direction for CONTEXT warnings). Silently
// shaving an explicit number would then hide a stale entry behind a
// mysterious truncation, while sending it produces the vendor's own
// clear "max_tokens too large" rejection the user can act on. An UNKNOWN
// model claims no ceiling either way and keeps the base untouched.
//
// Read inside the request-building block under the same between-turns
// contract as SetEffort.
func (a *Agent) turnMaxTokens() int {
	if a.explicitMaxTokens {
		return a.cfg.MaxTokens
	}
	base := defaultMaxTokens
	if a.cfg.Effort == "max" {
		base = effortMaxMaxTokens
	}
	return a.clampToModelLimit(base)
}

// clampToModelLimit caps a completion budget we DERIVED at the model's own
// advertised ceiling (internal/budget.OutputLimit). Unknown models claim no
// ceiling and pass through untouched — reporting 0 for "unknown" would zero
// the request. Never applied to an explicit --max-tokens: see turnMaxTokens
// for why a stale table must not silently shave a user's number.
func (a *Agent) clampToModelLimit(n int) int {
	if ceiling, ok := budget.OutputLimit(a.cfg.Model); ok && ceiling > 0 && n > ceiling {
		return ceiling
	}
	return n
}

// SetModeLabel sets the per-message mode reminder label. Safe between
// turns; takes effect on the next Prompt call. Call with "" to clear
// (no reminder — the system-prompt tool descriptions suffice for
// Ask/Deny behaviour).
func (a *Agent) SetModeLabel(label string) {
	a.cfg.ModeLabel = label
}

// EmitEvent forwards an out-of-band event from a tool's Execute path
// into the active Prompt's event channel. Used by tools whose normal
// `Result` return value is insufficient to convey their side effects
// — propose's approve/adjust/cancel is the canonical case: the TUI
// needs to switch permission policy / mode reminder, which can't be
// derived from the tool result string alone.
//
// Safe to call from inside a tool's Execute. Outside an active Prompt
// the call is a no-op (currentEvents is nil); the agent loop's
// single-threaded contract (see Agent type comment) means there's no
// race between checking and using the field.
//
// The send is blocking — same semantics as the agent's own internal
// event emissions (ToolExecStart / ToolExecEnd / etc.). A slow
// consumer therefore back-pressures the tool's Execute, which is the
// intended behaviour.
func (a *Agent) EmitEvent(e Event) {
	ch := a.currentEvents
	if ch == nil {
		return
	}
	ch <- e
}

// modeReminder returns a per-message mode reminder suffix for the
// current permission mode. Empty string = no reminder needed (the
// system-prompt tool descriptions already cover Ask/Deny behaviour).
// The reminder is placed at the end of the user turn so recency bias
// makes it effective immediately after a /yolo or /plan toggle.
//
// Plan substates ("plan-analyze" / "plan-execute") are emitted by the
// plan-mode workflow in PRD docs/prd/archive/feature-plan-mode.md. The TUI
// flips the label on PlanProposalApproved / PlanProposalAdjustRequested
// events from the propose tool; the ACP lane flips it synchronously from
// the plan bridge's substate hook (cmd/seek applyPlanSubstate). The literal "plan" label is preserved
// for back-compat with sessions and tests that pre-date the substate
// split — it's equivalent to plan-analyze.
func modeReminder(label string) string {
	switch label {
	case "yolo":
		return "\n\n[Mode: yolo — write, edit, and bash are unrestricted.]"
	case "plan":
		return "\n\n[Mode: plan — read-only. Do not call write, edit, or bash; produce a plan instead.]"
	case "plan-analyze":
		return "\n\n[Mode: plan-analyze — read context to define the problem and design a solution. Call propose(problem, steps) when you have enough context; use ask_user to clarify ambiguity. No writes until the user approves a plan.]"
	case "plan-execute":
		return "\n\n[Mode: plan-execute — the user approved your plan. Execute it step by step, narrating progress in chat. If the user signals disagreement, first summarize what's already done in chat, then call propose() again to re-plan. Stay within the approved scope; if you need to do something the plan didn't cover, re-propose before doing it.]"
	default:
		return ""
	}
}

// modeReminderFor picks the reminder wording for this agent. On a
// registry WITHOUT the picker tools (askTools=false) the plan reminders
// must not name propose()/ask_user — the model would call tools that
// answer ErrUnknownTool, burning a turn on a mechanical error. Same
// semantics (stay read-only, define the problem, design the solution),
// only the deliverable changes: a prose plan in the reply (card c_agq2v4).
func modeReminderFor(label string, askTools bool) string {
	if askTools {
		return modeReminder(label)
	}
	switch label {
	case "plan-analyze":
		// The legacy "plan" label needs no variant: its wording names no
		// tool ("produce a plan instead"), so it reads correctly either way.
		return "\n\n[Mode: plan-analyze — read context to define the problem and design a solution. Deliver the plan as a prose answer in your reply: this lane has no approval picker, so a plan is a message, not a tool call. No writes until the user accepts a plan.]"
	case "plan-execute":
		return "\n\n[Mode: plan-execute — the user approved your plan. Execute it step by step, narrating progress in chat. If the user signals disagreement, first summarize what's already done in chat, then re-state the revised plan as prose and wait for the user to accept it. Stay within the approved scope; if you need to do something the plan didn't cover, re-plan first.]"
	default:
		return modeReminder(label)
	}
}

// ModeReminder is the per-turn reminder suffix this session's config
// produces — the single read point for every injection site, so a
// picker-less lane can never leak the picker wording.
func (a *Agent) ModeReminder() string { return modeReminderFor(a.cfg.ModeLabel, a.cfg.AskTools) }

// hooks is the single read point for cfg.Hooks. A nil interface (the
// zero Config) maps to noHooks, which returns exactly what a nil
// *hooks.Registry returns — so "no hooks" behaves as it did when the
// field was a nil-safe pointer. Resolved per call, not once in New:
// tests (and any future rewiring) assign cfg.Hooks after construction.
func (a *Agent) hooks() agenthook.Hooks {
	if a.cfg.Hooks == nil {
		return noHooks{}
	}
	return a.cfg.Hooks
}

// noHooks is the nil-Hooks no-op. ApplyPrePrompt must echo UserText
// (the caller appends prePrompt.UserText verbatim — an empty echo would
// erase the user's message); ApplyPreToolUse returns a zero Out (no
// deny, nil Args = keep the original).
type noHooks struct{}

func (noHooks) ApplyPrePrompt(_ context.Context, in agenthook.PrePromptIn) (agenthook.PrePromptOut, error) {
	return agenthook.PrePromptOut{UserText: in.UserText}, nil
}

func (noHooks) ApplyPreToolUse(context.Context, agenthook.PreToolUseIn) (agenthook.PreToolUseOut, error) {
	return agenthook.PreToolUseOut{}, nil
}

func (noHooks) NotifyPreTurn(context.Context, agenthook.PreTurnEvent)         {}
func (noHooks) NotifyPostTurn(context.Context, agenthook.PostTurnEvent)       {}
func (noHooks) NotifyPostToolUse(context.Context, agenthook.PostToolUseEvent) {}
func (noHooks) NotifyStop(context.Context, agenthook.StopEvent)               {}

// New constructs an Agent and seeds the system prompt (if any).
func New(cfg Config) (*Agent, error) {
	if cfg.Client == nil && cfg.Provider == nil {
		return nil, errors.New("agent: Config.Client or Config.Provider is required")
	}
	if cfg.Client != nil && cfg.Provider != nil {
		return nil, errors.New("agent: Config.Client and Config.Provider are mutually exclusive")
	}
	if cfg.Model == "" {
		if cfg.Client != nil {
			cfg.Model = deepseek.ModelV41Flash
		}
		// Provider callers must set Model explicitly — no universal default.
	}
	if cfg.MaxTurns <= 0 {
		cfg.MaxTurns = 200
	}
	// Round-level safety bounds: <= 0 means the built-in default, the
	// same fill rule MaxTurns above uses.
	if cfg.MaxTotalTokens <= 0 {
		cfg.MaxTotalTokens = defaultMaxTotalTokens
	}
	if cfg.MaxWallClock <= 0 {
		cfg.MaxWallClock = defaultMaxWallClock
	}
	// Record explicitness BEFORE the default fill — an explicit
	// --max-tokens must keep winning over the effort linkage in
	// turnMaxTokens.
	explicitMaxTokens := cfg.MaxTokens > 0
	if cfg.MaxTokens <= 0 {
		cfg.MaxTokens = defaultMaxTokens
	}
	a := &Agent{cfg: cfg, explicitMaxTokens: explicitMaxTokens}
	// Output-side credential seam (card c_ple2ns): the values childenv
	// classifies as credentials, captured ONCE here from the environment
	// seek was started with (the child the bash tool spawns inherits a
	// scrubbed copy, but a tool can still echo a value it was handed
	// explicitly, or print one from a file it read). Redaction is
	// name-derived and value-matched — see internal/redact.
	a.redactor = redact.FromEnv()
	if cfg.SystemPrompt != "" {
		a.messages = append(a.messages, deepseek.Message{
			Role:    deepseek.RoleSystem,
			Content: cfg.SystemPrompt,
		})
	}
	// Restore prior conversation when resuming a session. We skip any
	// system message in the seed (we already added the current one
	// above; the saved one was for a previous run and may have
	// drifted — e.g. yolo state changed, CWD changed).
	for _, m := range cfg.InitialMessages {
		if m.Role == deepseek.RoleSystem {
			continue
		}
		a.messages = append(a.messages, m)
	}
	return a, nil
}

// appendMessage appends one or more messages to the agent's history under a
// write lock. Safe to call from the Prompt goroutine while Messages() is being
// read by the TUI goroutine.
func (a *Agent) appendMessage(msgs ...deepseek.Message) {
	a.mu.Lock()
	a.messages = append(a.messages, msgs...)
	a.mu.Unlock()
}

// Messages returns a copy of the current conversation history.
func (a *Agent) Messages() []deepseek.Message {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]deepseek.Message, len(a.messages))
	copy(out, a.messages)
	return out
}

// AttachPredictedNext writes text onto the PredictedNext field of the
// most recent text-content assistant message (i.e. the one that ended
// the last turn — len(ToolCalls)==0). No-op when no such message
// exists. Used by v4 柱 D's TUI suggester integration to persist a
// side-channel prediction so it round-trips through session save +
// resume and so the next turn's calibration check can read it back.
//
// PRD docs/prd/archive/feature-suggested-reply.md §4.5.
func (a *Agent) AttachPredictedNext(text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, v := range slices.Backward(a.messages) {
		if v.Role == deepseek.RoleAssistant && len(v.ToolCalls) == 0 {
			// Write through the index: v is a copy of the slice element.
			a.messages[i].PredictedNext = text
			return
		}
	}
}

// Reset replaces the agent's non-system message history with the
// provided slice. The configured SystemPrompt is re-prepended verbatim;
// any system messages in `history` are dropped (mirrors New()'s rule
// — system role belongs to the agent config, not the conversation).
//
// Used by /compact to swap a long history for a short summary, and
// any future "rewind" UI. NOT safe to call while a Prompt is in flight.
func (a *Agent) Reset(history []deepseek.Message) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.messages = a.messages[:0]
	if a.cfg.SystemPrompt != "" {
		a.messages = append(a.messages, deepseek.Message{
			Role:    deepseek.RoleSystem,
			Content: a.cfg.SystemPrompt,
		})
	}
	for _, m := range history {
		if m.Role == deepseek.RoleSystem {
			continue
		}
		a.messages = append(a.messages, m)
	}
}

// workflowReminder is appended to every user message before it is sent to
// the LLM. Placing it at the end of the user turn keeps it in the recent
// context (recency bias makes it more effective than a system-prompt-only
// rule) while remaining a CONSTANT string so DeepSeek's prefix cache is
// not perturbed — the bytes are identical across every turn.
const workflowReminder = "\n\n[Workflow: grep→read(offset,limit≤50). edit→read first.]"

// summariserPrompt is appended as a user turn for the one-shot Chat
// call that produces a /compact summary. Tuned for ~400 words — long
// enough to preserve goals and decisions, short enough that the
// compacted history fits comfortably in the cache prefix.
//
// The "task in progress" line (docs/design/midturn-compact.md D3): a
// briefing that only listed open items left a bare "continue" after
// compaction to re-derive what was being done — a field session spent
// ~66k tokens re-orienting (board, git log, re-reading files) before
// acting. Naming the step in flight and the next action is what lets a
// compacted conversation, mid-turn or at rest, pick the work back up.
//
// A side-channel request: its bytes are not part of any main-conversation
// prefix, so rewording it changes no cache hit — but it is still a prompt,
// pinned by TestSummariserPrompt_Pinned.
const summariserPrompt = `Summarise the conversation so far into a compact briefing that lets a fresh assistant pick up where we left off:
- The user's overall goal and any constraints they mentioned.
- Key files, commands, or decisions made — name them explicitly.
- The task in progress right now: what was just done, and the single next action to take.
- Outstanding questions or remaining steps.

Keep it under ~400 words. Bullet points where they help. Do not narrate that you are summarising; output only the briefing.`

// Summarise runs a one-shot non-tool Chat over the current history and
// returns the model's summary plus usage. The agent's own history is
// NOT modified — callers decide whether to swap in via Reset(). Tools
// are intentionally omitted from the request: we want prose, not a
// function call.
//
// When the history overflows the model's context window — the state
// /compact exists to rescue — the full-history request itself cannot
// fit, so the call degrades instead of failing: oversized bodies are
// truncated and the oldest messages dropped until the request fits
// (compact_rescue.go). Fitting histories go out byte-identical to the
// pre-rescue shape.
func (a *Agent) Summarise(ctx context.Context) (string, deepseek.Usage, error) {
	if a.cfg.Provider != nil {
		return a.summariseLLM(ctx)
	}
	history := append([]deepseek.Message{}, a.messages...)
	history = append(history, deepseek.Message{
		Role:    deepseek.RoleUser,
		Content: summariserPrompt,
	})

	// Attachments stripped: the briefing only needs prior TEXT (the
	// attached-image / attached-document markers live in Content),
	// and this side-channel call must not pay for — or depend on
	// resolving — image bytes or document ids.
	msgs := deepseek.WithoutFiles(deepseek.WithoutImages(deepseek.StripReasoningContent(history)))
	budgetTokens := rescueBudget(a.cfg.Model, a.cfg.MaxTokens)
	// Temperature is deliberately NOT inherited here: the summariser is a
	// mechanical compression task and the session knob describes the
	// user's main conversation, not this side channel. Same posture for
	// every other side-channel caller (goal judge, distill).
	req := &deepseek.ChatRequest{
		Model:    a.cfg.Model,
		Messages: prepareSummariseMessages(msgs, budgetTokens),
	}
	resp, err := a.cfg.Client.Chat(ctx, req)
	if isContextOverflowError(err) {
		// The estimator said the request fit; the API disagrees. Retry
		// once at half budget — one halving absorbs far more than the
		// estimator's worst-case drift, and both attempts failing
		// surfaces the error unchanged. Re-derives from the original
		// msgs so the elision note is never doubled.
		retry := *req
		retry.Messages = prepareSummariseMessages(msgs, budgetTokens/2)
		resp, err = a.cfg.Client.Chat(ctx, &retry)
	}
	if err != nil {
		return "", deepseek.Usage{}, err
	}
	if len(resp.Choices) == 0 {
		return "", resp.Usage, errors.New("agent: summarise returned no choices")
	}
	return resp.Choices[0].Message.Content, resp.Usage, nil
}

// summariseLLM is the second-tier path for Summarise: uses ChatStream
// (no non-streaming equivalent in the llm.Provider interface). Carries
// the same compact-overflow rescue as the DeepSeek path — the deadlock
// shape (full history through an overflowing window) is lane-agnostic.
func (a *Agent) summariseLLM(ctx context.Context) (string, deepseek.Usage, error) {
	src := append([]deepseek.Message{}, a.messages...)
	src = append(src, deepseek.Message{Role: deepseek.RoleUser, Content: summariserPrompt})
	budgetTokens := rescueBudget(a.cfg.Model, a.turnMaxTokens())

	req := llm.ChatRequest{
		Model:     a.cfg.Model,
		Messages:  msgsToLLM(prepareSummariseMessages(src, budgetTokens)),
		MaxTokens: a.turnMaxTokens(),
		SessionID: a.sessionID(),
	}
	summary, usage, err := drainSummariseStream(ctx, a.cfg.Provider, req)
	if isContextOverflowError(err) {
		// Same reactive story as the DeepSeek path: one retry at half
		// budget, re-derived from the original messages.
		retry := req
		retry.Messages = msgsToLLM(prepareSummariseMessages(src, budgetTokens/2))
		summary, usage, err = drainSummariseStream(ctx, a.cfg.Provider, retry)
	}
	return summary, usage, err
}

// drainSummariseStream runs one second-tier ChatStream summariser
// request to completion, collecting text deltas and usage.
func drainSummariseStream(ctx context.Context, p llm.Provider, req llm.ChatRequest) (string, deepseek.Usage, error) {
	stream, err := p.ChatStream(ctx, req)
	if err != nil {
		return "", deepseek.Usage{}, err
	}
	var sb strings.Builder
	var inputTokens, outputTokens int
	for ev := range stream {
		switch e := ev.(type) {
		case llm.TextDelta:
			sb.WriteString(e.Delta)
		case llm.TurnDone:
			inputTokens = e.InputTokens
			outputTokens = e.OutputTokens
		case llm.ErrorEvent:
			return "", deepseek.Usage{}, e.Err
		}
	}
	if ctx.Err() != nil {
		return "", deepseek.Usage{}, ctx.Err()
	}
	usage := deepseek.Usage{
		PromptTokens:     inputTokens,
		CompletionTokens: outputTokens,
		TotalTokens:      inputTokens + outputTokens,
	}
	return sb.String(), usage, nil
}

// Prompt appends a user message and runs the agent loop. Events are emitted
// on the returned channel; the channel is closed when the loop terminates
// (final answer reached, max turns hit, ctx cancelled, or fatal error).
//
// The loop:
//  1. Append the user message.
//  2. Call ChatStream; assemble assistant message + any tool_call deltas.
//  3. If finish_reason="tool_calls": dispatch the batch PARTITIONED —
//     read-only calls concurrently, the rest sequentially in original
//     order, the two streams overlapping — then append tool result
//     messages in original call order, loop. When a lane armed
//     SetMidTurnCompact and the round's context crossed the trigger, it
//     is compacted here (CompactCommit handshake, midturn.go) and the
//     loop continues on the compacted history.
//  4. Otherwise: terminate.
//
// images (feature-vision) are attached to THIS user message only —
// the API accepts images on user messages exclusively, and this is
// the single user-message construction site. Callers that don't pass
// images are unaffected (variadic keeps every existing call site
// source-compatible).
func (a *Agent) Prompt(ctx context.Context, userText string, images ...deepseek.ImagePart) <-chan Event {
	return a.PromptFiles(ctx, userText, images, nil)
}

// PromptFiles is Prompt with document parts joined on the same user
// message (feature-deepseek-app-api F3): images and files are sibling
// attachment families, legal on user messages only. Prompt keeps its
// variadic signature for every existing caller; this slice-shaped
// sibling is the one new attachment surfaces route through (Go allows
// only one variadic, so the sibling is the non-breaking shape).
func (a *Agent) PromptFiles(ctx context.Context, userText string, images []deepseek.ImagePart, files []deepseek.FilePart) <-chan Event {
	out := make(chan Event, 32)
	if ctx == nil {
		ctx = context.Background()
	}

	// Mark the round in flight BEFORE spawning, so a QueueUserMessage
	// racing this call lands in this round or is rejected — it can never
	// leak into the next one.
	a.beginTurnSession()

	go func() {
		defer close(out)
		// Clears the in-flight flag so a late QueueUserMessage reports
		// false instead of queueing into a dead round.
		defer a.endTurnSession()
		// Round-level wall-clock bound (Config.MaxWallClock): derive a
		// deadline from the caller's ctx so an in-flight model call is
		// cut at the bound, and wallClockHit can tell OUR deadline
		// (FinishWallClock, a planned stop) from the caller's own
		// cancellation (the canceled path below). New fills <=0 with
		// defaultMaxWallClock.
		callerCtx := ctx
		roundCtx, cancelRound := context.WithTimeout(callerCtx, a.cfg.MaxWallClock)
		defer cancelRound()
		ctx = roundCtx
		wallClockHit := func() bool {
			return roundCtx.Err() != nil && callerCtx.Err() == nil
		}
		// Stop observer (feature-orchestration D15): fires ONCE per
		// Prompt() round after the reply fully settles — final answer,
		// max turns, ctx cancel, or fatal error. Distinct granularity
		// from PostTurn (per model turn).
		//
		// Defer order (LIFO): currentEvents cleared → panic recover →
		// Stop → close(out). Stop still lands before the channel closes
		// (callers see the hook side effect) and after the sink is
		// detached; the recover sits between them only so a recovered
		// panic can set stopFinish="error" before the observer reads it.
		// The defer closes over these vars, so it reads their FINAL
		// values (passing the values inline would capture the zero
		// value — the classic defer-argument trap).
		settledTurns := 0
		stopFinish := "max_turns"
		defer func() {
			hookCtx := ctx
			if hookCtx == nil {
				hookCtx = context.Background()
			}
			// WithoutCancel: a cancelled turn must still report its
			// Stop event — the hook observes the outcome, it does not
			// inherit the cancellation that produced it.
			a.hooks().NotifyStop(context.WithoutCancel(hookCtx), agenthook.StopEvent{
				Turns:  settledTurns,
				Finish: stopFinish,
			})
		}()
		// Panic containment (c_vfgeam termination inventory): a panic
		// anywhere in the turn used to take the whole process down — on
		// the unattended ACP lane that is a silent death the client can
		// only attribute to a timeout. Recovered here it becomes a
		// first-class ErrorEvent, which every consumer already routes:
		// the TUI error view, and the ACP stopReason classifier
		// (internal_error, stack in the detail). Registered after the
		// Stop observer so LIFO runs it FIRST — a recovered panic still
		// reaches NotifyStop with Finish="error", and both land before
		// close(out).
		defer func() {
			if r := recover(); r != nil {
				stopFinish = "error"
				out <- ErrorEvent{Err: fmt.Errorf("agent: recovered from panic: %v\n%s", r, debug.Stack())}
			}
		}()
		// Expose the channel so tools can EmitEvent during their
		// Execute (e.g. propose pushes Plan* events on user choice).
		// Cleared before close(out) runs (LIFO defer order) so a
		// stale EmitEvent can't write to a soon-to-be-closed channel.
		a.currentEvents = out
		defer func() { a.currentEvents = nil }()

		// PrePromptHook: memory injection, context blocks, prompt
		// rewriting. Decorators are synchronous and ordered; an error
		// from any hook aborts the prompt before the user message is
		// committed to history.
		prePrompt, err := a.hooks().ApplyPrePrompt(ctx, agenthook.PrePromptIn{
			UserText: userText,
			History:  append([]deepseek.Message{}, a.messages...),
		})
		if err != nil {
			stopFinish = "error"
			out <- ErrorEvent{Err: err}
			return
		}
		for _, m := range prePrompt.Prepend {
			a.appendMessage(m)
		}
		userContent := prePrompt.UserText + a.ModeReminder() + workflowReminder
		userMsg := deepseek.Message{
			Role:    deepseek.RoleUser,
			Content: userContent,
		}
		if len(images) > 0 {
			userMsg.Images = images
		}
		if len(files) > 0 {
			userMsg.Files = files
		}
		a.appendMessage(userMsg)
		out <- AgentStart{}
		// Mid-turn compaction bookkeeping (midturn.go): nil-safe, inert
		// unless the lane armed it with SetMidTurnCompact.
		mt := newMidTurnState(a.midTurnConfig(), prePrompt.UserText, userMsg)

		var (
			totalUsage     deepseek.Usage
			totalToolCalls int
			turns          int
			// lastFinish carries the most recent COMPLETED turn's finish
			// reason out of the loop for AgentEnd.Finish (turn-local
			// `finish` goes out of scope each iteration).
			lastFinish string
			// settled is set at the settle point (a turn that produced no
			// tool calls and is about to return). When the loop falls off
			// MaxTurns without it, the round did NOT settle on a model
			// answer — AgentEnd.Finish is FinishMaxTurns, never the last
			// tool turn's upstream "tool_calls".
			settled bool
			// emptyPlaceholders counts CONSECUTIVE turns that closed with
			// emptyResponseMarker. Any turn that produces real content
			// resets it (see the reset below the retry loop).
			emptyPlaceholders int
			// truncationStreak counts CONSECUTIVE turns whose tool_calls
			// were salvaged after a finish_reason="length" cut. Any turn
			// that was not truncated resets it (same rule).
			truncationStreak int
			// lastBrief is the shape of the most recently settled turn,
			// handed to cfg.Guidance at the next boundary (guidance.go).
			// Zero until the first turn settles.
			lastBrief TurnBrief
			haveBrief bool
		)

		for turn := 0; turn < a.cfg.MaxTurns; turn++ {
			// Round-level bounds, checked at the turn boundary before
			// the next model call is paid for: cumulative usage reached
			// Config.MaxTotalTokens, or the wall-clock deadline passed.
			// A planned stop (no ErrorEvent) whose Finish names the
			// bound; the turns that already settled keep their TurnEnd.
			// Checked here so the placeholder / auto-continue / injected
			// continuations are bounded too, not only tool rounds.
			if turn > 0 {
				if reason := a.roundStopReason(totalUsage, wallClockHit()); reason != "" {
					stopFinish = reason
					out <- AgentEnd{Usage: totalUsage, Turns: turns, ToolCalls: totalToolCalls, Finish: reason}
					return
				}
			}
			turns = turn + 1
			// Mid-turn injection drain (inject.go). Turn 0 is the user's
			// own prompt, so nothing injected may preempt it; every later
			// turn begins after a tool batch has been committed, which is
			// the boundary where a user message is legal (assistant
			// tool_calls are already paired with their tool results).
			if turn > 0 {
				// A human break-in supersedes a machine hint: the user's
				// text is the more specific instruction, and saying both
				// in one breath dilutes the human one. Guidance only
				// gets the boundary when nothing was injected.
				if injected := a.commitInjected(turn, out); len(injected) > 0 {
					mt.addRequest(injected)
				} else if haveBrief {
					a.commitGuidance(turn, lastBrief, out)
				}
			}
			out <- TurnStart{Index: turn}
			a.hooks().NotifyPreTurn(ctx, agenthook.PreTurnEvent{
				Index:   turn,
				History: append([]deepseek.Message{}, a.messages...),
			})

			// Retry loop. Two shapes are retryable within the same
			// budget (1 retry = 2 attempts) and backoff:
			//   1. stream cuts (unexpected EOF, SSE decode failures)
			//      that died mid-tool-call — the tool_call_ids are
			//      unverified, so the partial turn is NOT committed to
			//      history;
			//   2. a clean empty response (errEmptyResponse) — the
			//      server completed the stream with nothing in it.
			//      DeepSeek's guidance for empty completions is to
			//      retry, and runTurn returns the sentinel only when
			//      NOTHING reached the UI, so a retry cannot duplicate
			//      visible output.
			// Plain text streams cut off are NOT retried here; the
			// partial text is already visible and the user can say
			// "continue".
			const agentStreamRetries = 1
			const agentRetryBackoff = 500 * time.Millisecond

			var (
				assistant deepseek.Message
				usage     deepseek.Usage
				finish    string
				err       error
				// truncatedCalls is set by the finish=length salvage
				// below and read by the settle branch, so the nudge can
				// name how many calls were dropped.
				truncatedCalls int
				// migrations counts model-retirement swaps applied to THIS
				// turn. One is the budget: a gateway answering 410 for the
				// id it just named must surface the error, not spin.
				migrations int
			)

			for attempt := 0; attempt <= agentStreamRetries; attempt++ {
				assistant, usage, finish, err = a.runTurn(ctx, out)

				canRetry := false
				switch {
				case err != nil:
					// Clean empty response — safe to re-issue.
					canRetry = errors.Is(err, errEmptyResponse)
				default:
					// Only retry when the stream died while the model
					// was emitting tool calls.
					canRetry = len(assistant.ToolCalls) > 0 &&
						finish != "tool_calls" &&
						(strings.HasPrefix(finish, "stream_error:") ||
							strings.HasPrefix(finish, "decode_error:"))
				}
				canRetry = canRetry && attempt < agentStreamRetries && ctx.Err() == nil

				// Model retirement (HTTP 410, llm.ModelDeprecatedError):
				// the provider renamed the id out from under a saved
				// session. The gateway names its replacement, so migrate
				// the session onto it and re-issue the SAME turn — without
				// spending the stream-retry budget, because the request
				// being re-issued is a DIFFERENT one (a new model id, not
				// a second attempt at the id that just failed).
				//
				// Only the VENDOR's own instruction is followed. A 410
				// that names no replacement is surfaced, not guessed at:
				// silently swapping the user's model for "whatever this
				// lane defaults to" would answer a question nobody asked.
				//
				// Bounded by migrations (one per turn): a gateway that
				// answers 410 for the id it just told us to use must
				// surface the error rather than spin.
				if dep, ok := asModelDeprecated(err); ok {
					// The envelope often omits metadata.model (only the
					// replacement is named). Fill it from the request so
					// the surfaced error names the id the user was on.
					if dep.Model == "" {
						dep.Model = a.cfg.Model
					}
					if dep.Replacement != "" && dep.Replacement != a.cfg.Model &&
						migrations == 0 && ctx.Err() == nil {
						from := a.cfg.Model
						a.cfg.Model = dep.Replacement
						migrations++
						out <- ModelMigrated{From: from, To: dep.Replacement, Reason: dep.Detail}
						// Same attempt slot: the loop's post statement
						// restores it, so this re-issue costs no retry
						// budget.
						attempt--
						continue
					}
				}

				// Mid-turn compaction's overflow fallback (midturn.go):
				// the request no longer fits the window, so compact and
				// re-issue the SAME turn once. The failed attempt
				// appended nothing, so the history is still legal; like
				// the migration above it costs no retry budget, and
				// justCompacted makes a second overflow surface.
				if err != nil && a.midTurnOnOverflow(ctx, out, mt, turn, err) {
					attempt--
					continue
				}

				if !canRetry {
					break
				}

				// Brief backoff so the upstream can recover.
				select {
				case <-ctx.Done():
					err = ctx.Err()
				case <-time.After(agentRetryBackoff):
				}
				if ctx.Err() != nil {
					break
				}
			}

			// Empty-completion exhaustion (card c_jdel6u): the retry
			// budget is spent and the upstream still produced nothing.
			// Returning an error here used to kill the whole turn — in
			// practice the whole session, since the run that hit it was
			// mid-task and half its context was unrecoverable (11-20
			// opencode:deepseek-v4.1-flash lane, 8+ occurrences).
			//
			// Instead record emptyResponseMarker as a REAL assistant
			// message and let the turn end normally. Two properties
			// matter:
			//   - the transcript stays valid: an assistant message with
			//     non-empty content satisfies DeepSeek's "content or
			//     tool_calls must be set" contract, so the next request
			//     is a legal continuation instead of a 400;
			//   - it is visible: the sentinel guarantees nothing streamed,
			//     so the UI block was never opened — open it and emit the
			//     marker as a delta (the TUI commits deltas, not
			//     MessageEnd's content, same as safetyRefusalMarker).
			//
			// Third member of the family (card c_lh6tlq):
			// errBudgetExhaustedEmpty — nothing streamed AND finish was
			// not stop (in practice "length": the whole completion budget
			// went into hidden reasoning). It is booked with its own
			// marker, because emptyResponseMarker asserts a retry that
			// this shape never gets.
			placeholderTurn := false
			reasoningOnly := err != nil && errors.Is(err, errReasoningOnlyEmpty)
			budgetEmpty := err != nil && errors.Is(err, errBudgetExhaustedEmpty)
			bookedMarker := emptyResponseMarker
			if err != nil && ctx.Err() == nil &&
				(errors.Is(err, errEmptyResponse) || reasoningOnly || budgetEmpty) {
				if budgetEmpty {
					bookedMarker = budgetExhaustedMarker
				}
				// Reasoning-only (card c_7kco3z, defect 2): the thinking
				// block already streamed and was really billed, so
				// runTurn has ALREADY booked the marker as the content
				// and emitted the delta (it is the only place that
				// knows whether the block was open — same shape as
				// safetyRefusalMarker). Here we only do the loop
				// bookkeeping: no MessageStart, or the TUI would render
				// a second assistant block.
				if !reasoningOnly {
					assistant = deepseek.Message{
						Role:    deepseek.RoleAssistant,
						Content: bookedMarker,
					}
					out <- MessageStart{Message: assistant}
					out <- MessageDelta{Delta: bookedMarker}
				}
				// Keep usage (it was really billed) but the response is
				// complete-as-far-as-it-goes: finish=stop, no error.
				finish = "stop"
				err = nil
				placeholderTurn = true
			}
			if placeholderTurn {
				emptyPlaceholders++
			} else {
				// Any turn that produced something (text, tool_calls)
				// resets the streak: the gate is about CONSECUTIVE
				// placeholders, not a lifetime tally.
				emptyPlaceholders = 0
			}

			if err != nil {
				// User-initiated cancellation (Esc / Ctrl+C) is the
				// common case here. We must NOT append the partial
				// assistant message: if it contains tool_calls (even
				// half-streamed ones), the conversation history ends
				// up with orphan tool_call_ids that have no matching
				// tool result messages, and DeepSeek rejects every
				// subsequent turn with "tool_calls must be followed
				// by tool messages". Drop the turn entirely and let
				// the user continue from the prior valid state.
				if errors.Is(err, context.Canceled) || ctx.Err() != nil {
					// Our own round deadline (not the caller's ctx) cut
					// the in-flight model call: that is the planned
					// wall-clock stop, not a user cancel. wallClockHit
					// is true only when the caller's ctx is still live,
					// so an external deadline keeps the canceled path.
					if wallClockHit() {
						stopFinish = FinishWallClock
						out <- AgentEnd{Usage: totalUsage, Turns: turns - 1, ToolCalls: totalToolCalls, Finish: FinishWallClock}
						return
					}
					stopFinish = "canceled"
					out <- AgentEnd{Usage: totalUsage, Turns: turns - 1, ToolCalls: totalToolCalls}
					return
				}
				stopFinish = "error"
				out <- ErrorEvent{Err: err}
				return
			}
			totalUsage = sumUsage(totalUsage, usage)

			// Invariant: tool_calls in the assistant message MUST be
			// confirmed by finish_reason="tool_calls". Anything else
			// (server hang-up before [DONE], SSE decode error, server
			// emitting finish="stop" alongside tool_calls) means the
			// tool_call_ids are unverified and persisting them would
			// orphan them — DeepSeek then rejects every subsequent
			// turn with "An assistant message with 'tool_calls' must
			// be followed by tool messages …". Drop the whole turn
			// and surface an error; the user can retry.
			//
			// The ctx-cancel path above is the gentle case (no error
			// surfaced because the user already knows they hit Esc);
			// this branch handles every other path to the same bad
			// state (including exhausted retries).
			//
			// finish_reason="length" is the ONE salvageable variant (card
			// c_7kco3z): the stream ended cleanly and the API told us why
			// — the output budget ran out mid-tool-call (11-21 session
			// 628903ab on the flash lane: two big Write calls hit the 16K
			// default). The unverified calls are still dropped (invariant
			// unchanged), but the turn is booked with a marker and the
			// loop nudges the model to resend smaller instead of killing
			// the session. Every other mismatched finish (stop/hang-up/
			// decode error) keeps the original death sentence.
			truncationSalvage := false
			if len(assistant.ToolCalls) > 0 && finish != "tool_calls" {
				if finish != "length" {
					stopFinish = "error"
					out <- ErrorEvent{Err: fmt.Errorf(
						"agent: refusing to commit turn — assistant emitted %d tool_call(s) but stream ended with finish_reason=%q",
						len(assistant.ToolCalls), finish)}
					return
				}
				truncationSalvage = true
				truncatedCalls = len(assistant.ToolCalls)
				// Drop the unverified calls, keep the text that really
				// streamed; if the budget went entirely into arguments
				// the block is open but blank, so stamp the in-band
				// marker (wire format, same discipline as
				// emptyResponseMarker) and stream it as a delta —
				// MessageStart already fired on the first tool_call
				// delta, so re-opening it would double the block.
				assistant.ToolCalls = nil
				if assistant.Content == "" {
					assistant.Content = truncationMarker
					out <- MessageDelta{Delta: truncationMarker}
				}
			}

			// Where this turn's assistant message lands: if the turn
			// becomes a tool round, this is where its verbatim tail
			// starts for a mid-turn compaction (midturn.go).
			assistantAt := a.historyLen()
			a.appendMessage(assistant)
			out <- MessageEnd{Message: assistant}

			// Surface a visible notice when the completion was cut by
			// the token limit so the user knows the response is
			// incomplete rather than seeing a silent truncation.
			//
			// The wording names no command (card c_bhoej5): every lane
			// renders this text, and the one it used to name — /compact —
			// exists in the TUI only. On the ACP lane that advice pointed
			// at a verb the client never advertised, while the user's
			// context sat at 100%. Two moves are lawful everywhere: ask
			// for a continuation, or start a fresh conversation.
			if finish == "length" {
				out <- ErrorEvent{Err: fmt.Errorf(
					"agent: response truncated (finish_reason=length, max_tokens=%d) — the answer above is incomplete; say \"continue\" to carry on from here, or start a new conversation if the context is full",
					a.turnMaxTokens())}
			}

			toolCount := len(assistant.ToolCalls)
			if toolCount == 0 || finish != "tool_calls" {
				// turnFinish is the PER-TURN classification (card
				// c_jxwsfz): a placeholder turn's only content is the
				// in-band emptyResponseMarker, so reporting the upstream
				// "stop" would make "the model answered" and "the model
				// said nothing" indistinguishable to a program. lastFinish
				// keeps the upstream vocabulary for AgentEnd.Finish (the
				// ACP stopReason mapping and hooks consume that one).
				turnFinish := finish
				if placeholderTurn {
					turnFinish = FinishEmptyResponse
				}
				lastFinish = finish
				out <- TurnEnd{Index: turn, Usage: usage, ToolCalls: 0, Finish: turnFinish}
				a.hooks().NotifyPostTurn(ctx, agenthook.PostTurnEvent{
					Index:     turn,
					Usage:     usage,
					ToolCalls: 0,
					Finish:    finish,
				})
				settledTurns++
				// Truncated-tool_calls salvage (card c_7kco3z, defect 1):
				// the marker (or the text that did stream) is already
				// committed, so history is a legal continuation. Nudge
				// the model instead of dying: the point of the self-heal
				// is the corrective signal ("resend, one call at a time,
				// smaller arguments"), not carrying on silently. Two in
				// a row means the model can't fit its plan into the
				// budget at all — stop loudly rather than pad forever.
				if truncationSalvage {
					truncationStreak++
					if truncationStreak >= truncationHardStop {
						out <- ErrorEvent{Err: fmt.Errorf(
							"agent: 连续 %d 次 tool_calls 被输出上限截断（max_tokens=%d，已丢弃未确认调用并按 %s 记账）—— 输出预算不足以承载工具调用，停止本回合",
							truncationStreak, a.turnMaxTokens(), truncationMarker)}
						return
					}
					if turn < a.cfg.MaxTurns-1 {
						a.appendMessage(deepseek.Message{
							Role: deepseek.RoleUser,
							Content: truncationNoticePrefix + fmt.Sprintf(
								"（max_tokens=%d），共 %d 个调用未被执行。重发时一次一个调用、参数拆小（大文件分块写、大 JSON 分段提交），不要在同一条回复里堆多个大参数调用。",
								a.turnMaxTokens(), truncatedCalls) + a.ModeReminder(),
						})
					}
					continue
				}
				if !placeholderTurn {
					// A turn that produced real text resets the streak; a
					// placeholder turn is not productive output, so
					// truncation → placeholder → truncation still counts
					// as two consecutive truncations upstream.
					truncationStreak = 0
				}
				// Placeholder turn: the marker is already committed above,
				// so history is non-empty and the next request is legal.
				// Keep going without asking the user — the point of the
				// self-heal is that a flaky upstream stops costing a whole
				// session. Give up after emptyPlaceholderHardStop
				// CONSECUTIVE placeholders: at that point the upstream is
				// not flaking, it is broken, and silently padding the
				// transcript forever is worse than a clear error.
				if placeholderTurn {
					if emptyPlaceholders >= emptyPlaceholderHardStop {
						out <- ErrorEvent{Err: fmt.Errorf(
							"agent: 连续空补全占位 %d 次 —— 上游持续返回空补全（已按 %s 记账），停止本回合",
							emptyPlaceholders, bookedMarker)}
						return
					}
					// The placeholder is an assistant message, so history
					// now ENDS with assistant. DeepSeek rejects a request
					// whose last message is assistant unless beta prefix
					// mode is on ("The last message … must be a user
					// message, or an assistant message with prefix mode
					// on"), so the continuation has to be a user turn —
					// exactly what AutoContinue does. Without it the
					// self-heal would trade a 502-ish empty response for
					// a 400.
					if turn < a.cfg.MaxTurns-1 {
						a.appendMessage(deepseek.Message{
							Role:    deepseek.RoleUser,
							Content: autoContinueText + a.ModeReminder(),
						})
					}
					continue
				}
				if a.cfg.AutoContinue && finish == "stop" && turn < a.cfg.MaxTurns-1 {
					a.appendMessage(deepseek.Message{
						Role:    deepseek.RoleUser,
						Content: autoContinueText + a.ModeReminder(),
					})
					continue
				}
				// Settle-point drain (inject.go): a message queued while
				// this turn streamed arrives here when the model wanted
				// to stop. Turning "about to return" into "one more
				// turn" is the whole point — dropping the text silently
				// would make the API's false return and the TUI's
				// "queue" feel identical to a lost message.
				// Guidance deliberately does NOT get the settle point.
				// A machine hint must never extend a round: the model
				// just decided it was done, and an infinite loop is
				// exactly what happens when a hint keeps answering
				// "not yet" — every extra turn produces a fresh brief
				// that qualifies again. Only a HUMAN injection earns
				// one more turn (the user asked for something).
				if turn < a.cfg.MaxTurns-1 {
					if injected := a.commitInjected(turn+1, out); len(injected) > 0 {
						mt.addRequest(injected)
						continue
					}
				}
				// The round settles HERE: this turn produced no tool
				// calls, so Prompt() is about to return. finish is the
				// model's own reason ("stop" for a real answer,
				// "length" for a truncated one).
				stopFinish = finish
				if stopFinish == "" {
					stopFinish = "stop"
				}
				settled = true
				break
			}

			totalToolCalls += toolCount
			// A real tool-call turn is a normal productive turn: the
			// truncation streak is about CONSECUTIVE cuts.
			truncationStreak = 0

			// Partitioned dispatch: read-only calls run concurrently
			// (one goroutine each, writing its own index) while every
			// other call runs on ONE sequential goroutine in original
			// order — mutating tools keep their relative order among
			// themselves and permission prompts stay naturally serial.
			// The two streams overlap: the model issuing calls in one
			// batch declares them independent. Results append in
			// ORIGINAL call order after Wait so the conversation
			// prefix stays deterministic. StreamingTool safety: the
			// streaming tools are not ReadOnlyTool-marked (pinned by
			// TestNoToolStreamsAndIsReadOnly), so ToolDelta never fires
			// from the concurrent set and the TUI's shared live
			// buffers always have at most one writer.
			toolMsgs := make([]deepseek.Message, len(assistant.ToolCalls))
			// toolErrs parallels toolMsgs for the guidance seam: the
			// message content carries the error text (buildToolResultMsg
			// folds it in with ToolErrorPrefix), but a rule that wants to
			// count failures should not re-parse strings.
			toolErrs := make([]error, len(assistant.ToolCalls))
			partitioned := len(assistant.ToolCalls) >= 2
			// Read-vision: each call gets its own image sink (or a
			// cleared one when viewing is off); offers are adjudicated
			// in call order after Wait (toolimage.go).
			images := a.newImageBatch(len(assistant.ToolCalls))
			var seqIdx []int
			var wg sync.WaitGroup
			for i, tc := range assistant.ToolCalls {
				if partitioned && readOnlyCall(tc, a.cfg.Tools) {
					wg.Add(1)
					go func(i int, tc deepseek.ToolCall) {
						defer wg.Done()
						result, terr := a.dispatchTool(a.sinkCtx(ctx, images, i), tc, out)
						toolMsgs[i] = buildToolResultMsg(tc.ID, result, terr, a.redactor)
						toolErrs[i] = terr
					}(i, tc)
				} else {
					seqIdx = append(seqIdx, i)
				}
			}
			if len(seqIdx) > 0 {
				wg.Go(func() {
					for _, i := range seqIdx {
						tc := assistant.ToolCalls[i]
						result, terr := a.dispatchTool(a.sinkCtx(ctx, images, i), tc, out)
						toolMsgs[i] = buildToolResultMsg(tc.ID, result, terr, a.redactor)
						toolErrs[i] = terr
					}
				})
			}
			wg.Wait()
			// One append for the whole batch plus its image message:
			// a snapshot (session save, Messages()) sees all of it or
			// none of it — never a tool result promising an image the
			// history does not hold.
			batch := toolMsgs
			if img := a.adjudicateToolImages(images, assistant.ToolCalls, toolMsgs, toolErrs, out); img != nil {
				batch = append(slices.Clip(toolMsgs), *img)
			}
			a.appendMessage(batch...)
			mt.setTail(assistantAt)
			for _, msg := range batch {
				out <- MessageStart{Message: msg}
				out <- MessageEnd{Message: msg}
			}

			// Record this turn's shape for the guidance seam. ToolBrief
			// keeps the raw args (a rule needing canonical form calls
			// tools.CanonicalArgs itself) and the result text as the
			// model will see it, reminder suffixes included.
			lastBrief.Tools = lastBrief.Tools[:0]
			for i, tc := range assistant.ToolCalls {
				if i >= len(toolMsgs) {
					break
				}
				lastBrief.Tools = append(lastBrief.Tools, ToolBrief{
					Name:   tc.Function.Name,
					Args:   tc.Function.Arguments,
					Result: toolMsgs[i].Content,
					Err:    toolErrs[i],
				})
			}
			lastBrief.TextChars = len(assistant.Content)
			lastBrief.Index = turn
			haveBrief = true

			lastFinish = finish
			out <- TurnEnd{Index: turn, Usage: usage, ToolCalls: toolCount, Finish: finish}
			a.hooks().NotifyPostTurn(ctx, agenthook.PostTurnEvent{
				Index:     turn,
				Usage:     usage,
				ToolCalls: toolCount,
				Finish:    finish,
			})
			settledTurns++
			// Mid-turn compaction (midturn.go): judged here — after this
			// round's results are in history and TurnEnd is out (the lane
			// has saved it), BEFORE the next iteration's injection drain,
			// so a queued human message lands after the compacted tail
			// instead of being summarised away.
			a.midTurnAfterToolRound(ctx, out, mt, turn, usage, batch)
			// Same round-bound check right after a tool round: the
			// results are committed above, so stopping here never
			// leaves an assistant tool_calls message without its tool
			// results — and it also covers the final MaxTurns
			// iteration, which has no next top-of-loop check.
			if reason := a.roundStopReason(totalUsage, wallClockHit()); reason != "" {
				stopFinish = reason
				out <- AgentEnd{Usage: totalUsage, Turns: turns, ToolCalls: totalToolCalls, Finish: reason}
				return
			}
		}

		// Loop exit. A round that settled (break at the settle point)
		// reports the model's own finish. Falling off the end without
		// settling means every one of the MaxTurns iterations ended in a
		// tool round or a continuation: the round was CUT by MaxTurns, so
		// Finish names that bound (same vocabulary the Stop hook reports)
		// instead of passing the last tool turn's "tool_calls" off as if
		// the model had answered. Same FinishMaxTurns default stopFinish
		// was seeded with — both surfaces tell one story.
		fin := lastFinish
		if !settled {
			fin = FinishMaxTurns
			stopFinish = FinishMaxTurns
		}
		out <- AgentEnd{Usage: totalUsage, Turns: turns, ToolCalls: totalToolCalls, Finish: fin}
	}()

	return out
}

// asModelDeprecated reports whether err is the provider's "this model id
// is retired" answer, and if so, which id it says to use. Kept as one
// helper so the migration branch in Prompt reads as one condition and a
// future lane (a gateway that keeps the detail somewhere else in its
// envelope) only has to change this.
func asModelDeprecated(err error) (*llm.ModelDeprecatedError, bool) {
	var dep *llm.ModelDeprecatedError
	if err != nil && errors.As(err, &dep) {
		return dep, true
	}
	return nil, false
}

// errEmptyResponse marks a completed stream that carried no content and
// no tool calls — and emitted no events either. runTurn returns it only
// in that shape, which is what makes it safe for the retry loop in
// Prompt to re-issue the request: nothing reached the screen, so a
// retry cannot duplicate visible output.
//
// The reasoning-only variant (thinking streamed, then the response ended
// with no content) has its own sentinel, errReasoningOnlyEmpty: same text,
// separate identity, so the retry loop keeps re-issuing ONLY the clean
// variant (nothing was rendered, a retry can't duplicate) while Prompt's
// self-heal gate accepts both. finish=length is excluded from both: the
// budget was the problem, and an identical retry would be deterministic
// waste.
var errEmptyResponse = errors.New("agent: model returned an empty response (no content and no tool calls)")

// errReasoningOnlyEmpty marks the sibling shape: thinking streamed (so the
// UI block is already open and the tokens were really billed) and then the
// response ended with no content and no tool calls. Same sentinel text as
// errEmptyResponse, deliberately NOT retried — a retry would render the
// reasoning twice (card c_geyjoo: the flash lane's natural failure pose;
// it used to be a hard error, i.e. a session death sentence). Prompt's
// self-heal gate accepts it alongside errEmptyResponse and books
// emptyResponseMarker as the content.
var errReasoningOnlyEmpty = errors.New("agent: model returned an empty response (no content and no tool calls)")

// errBudgetExhaustedEmpty marks the third empty shape: nothing streamed
// (the UI block was never opened) AND the response closed with a
// non-stop finish reason. In practice that is finish_reason="length"
// with zero deltas — every completion token went into the provider's
// hidden reasoning that the lane cannot see. The openai-compatible
// adapter now streams reasoning as llm.ReasoningDelta (card c_7caqcj), so
// there a visible-reasoning turn takes the salvage path instead; the
// anthropic / gemini adapters still map no reasoning event.
//
// Same sentinel TEXT as its siblings on purpose: it is the same user-
// visible failure. Separate IDENTITY because both the retry decision and
// the marker differ — an identical retry is deterministic waste (the
// budget was the problem), and pricing it as "已重试1次" would lie.
//
// Before card c_lh6tlq this shape hit the `errors.New` fallback below,
// which no errors.Is could match: Prompt's self-heal gate missed it and
// the whole session died with `internal_error` (opencode:deepseek-v4.1-flash,
// 11-20 ×8+, 11-24 ×2, 11-25 c_trrsn7).
var errBudgetExhaustedEmpty = errors.New("agent: model returned an empty response (no content and no tool calls)")

// budgetExhaustedMarker is the in-band booking for errBudgetExhaustedEmpty.
// Wire format, same discipline as emptyResponseMarker — it lands in the
// transcript and the next request carries it as ordinary assistant text.
// Deliberately says WHICH shape this was: the clean-empty marker claims a
// retry happened ("已重试1次"), and this shape is never retried, so reusing
// it would misreport the transcript to every later reader (resume, judge,
// --json consumers). No finish reason is baked in on purpose — the sentinel
// covers any non-stop finish, and hardcoding "length" would lie whenever it
// is another one.
const budgetExhaustedMarker = "[empty: 上游结束原因非 stop 且零内容（多为输出预算耗尽于隐藏思考），未重试]"

// emptyResponseMarker is the in-band assistant content recorded when the
// clean-empty retry budget is exhausted and the upstream still returns
// nothing. Like safetyRefusalMarker it is wire format for the transcript —
// resume replays assistant content verbatim and the next request's history
// carries it as ordinary text, so change the text only with a migration in
// mind (same rule as the `[plan: …]` markers). Non-empty on purpose: an
// assistant message with neither content nor tool_calls makes DeepSeek
// reject the following request with "content or tool_calls must be set",
// which is exactly the 400 this placeholder exists to prevent.
const emptyResponseMarker = "[empty: 上游空补全，已重试1次]"

// emptyPlaceholderHardStop is the number of CONSECUTIVE placeholder turns
// allowed before Prompt gives up. A single flake is worth self-healing
// through; two in a row means the upstream is not flaking, and padding the
// transcript with markers indefinitely only hides a broken lane.
const emptyPlaceholderHardStop = 2

// truncationMarker is the in-band assistant content recorded when a turn
// ended with finish_reason="length" mid-tool_call and no text had
// streamed before the cut. Same wire-format discipline as
// emptyResponseMarker: it lands in the transcript, so change the text
// only with a migration in mind. Its job is to keep the assistant
// message non-empty ("content or tool_calls must be set") and to make
// the truncation visible in the transcript rather than implicit.
const truncationMarker = "[truncated: 输出上限截断，未确认的 tool_calls 已丢弃]"

// truncationHardStop is the number of CONSECUTIVE finish=length salvages
// allowed before Prompt gives up. Signalled upstream triage; two in a
// row means the model cannot fit its next step into the budget at all.
const truncationHardStop = 2

// runTurn routes to the DeepSeek or second-tier path depending on which
// provider was configured.
func (a *Agent) runTurn(ctx context.Context, out chan<- Event) (deepseek.Message, deepseek.Usage, string, error) {
	if a.cfg.Provider != nil {
		return a.runTurnLLM(ctx, out)
	}
	return a.runTurnDeepSeek(ctx, out)
}

// safetyRefusalMarker is the in-band assistant content recorded when
// DeepSeek's model safety check refuses a response instead of producing
// prose. It is wire format for the transcript — resume replays assistant
// content verbatim, and `seek -resume` users (plus internal consumers
// like the /goal judge) read it as "the model declined"; change the text
// only with a migration in mind (same rule as the `[plan: …]` markers).
const safetyRefusalMarker = "[safety: 拒答（safety_check 命中）]"

// isSafetyRefusal reports whether a finish_reason means "the model's
// safety filter stopped this response". DeepSeek documents "refusal"
// (the safety_check hit signal); "content_filter" is the same class of
// terminal outcome on adjacent OpenAI-compatible shapes. Applied in
// runTurnDeepSeek — the lane the safety_check parameter belongs to; the
// second-tier path passes provider stop reasons through untouched.
func isSafetyRefusal(finish string) bool {
	return finish == "refusal" || finish == "content_filter"
}

// runTurnDeepSeek is the original DeepSeek-specific streaming path.
func (a *Agent) runTurnDeepSeek(ctx context.Context, out chan<- Event) (deepseek.Message, deepseek.Usage, string, error) {
	msgs := deepseek.StripReasoningContent(a.messages)
	// Capability gate on history replay: images are only ever legal on
	// a vision model. The submit-time router guards NEW attachments,
	// but /model can switch a session to a non-vision model while
	// image-bearing messages sit in history — sending them would 400
	// the whole turn. Drop them (in-band markers stay in Content, so
	// the transcript remains self-describing). modelcap is the single
	// capability authority; its static table + the OpenCode catalogue
	// override cover every lane, not just this one.
	if len(msgs) > 0 && !modelcap.Vision(a.cfg.Model) {
		msgs = deepseek.WithoutImages(msgs)
	}
	// feature-vision: materialise Asset references into data URLs at
	// the same send-time station. Load failures degrade in-band inside
	// ResolveImages — they never abort the turn.
	if a.cfg.ImageLoader != nil {
		msgs = deepseek.ResolveImages(msgs, a.cfg.ImageLoader)
	}
	// feature-deepseek-app-api F4: same station for documents — lazily
	// upload a missing file_id, re-upload an expired one from the local
	// asset, degrade in-band on failure. Never aborts the turn.
	if a.cfg.FileResolver != nil {
		msgs = deepseek.ResolveFiles(ctx, msgs, a.cfg.FileResolver)
	}
	if a.cfg.PrepareMessages != nil {
		msgs = a.cfg.PrepareMessages(msgs)
	}
	req := &deepseek.ChatRequest{
		Model:       a.cfg.Model,
		Messages:    msgs,
		MaxTokens:   a.turnMaxTokens(),
		Temperature: a.cfg.Temperature,
	}
	// V4 shipped Thinking as a request parameter rather than a separate
	// model id. Pre-V4, DeepSeek routed the "deepseek-reasoner" alias
	// (removed 2026-07-24) to a V4 model without setting Thinking,
	// silently falling back to non-reasoning V4-Flash behaviour — the
	// bug users hit when they picked "reasoner" expecting CoT and got
	// fast-chat. Opt reasoning models in here so the picker label
	// matches reality.
	if deepseek.ShouldEnableThinking(a.cfg.Model) {
		req.Thinking = &deepseek.ThinkingMode{Type: "enabled"}
	}
	// /effort overrides the model-implied default: a user pick of
	// high/max wins over ShouldEnableThinking's silence on V4-Flash,
	// because the explicit intent ("I want this turn to think harder")
	// trumps the model's stock behaviour. Empty Effort = no override.
	if a.cfg.Effort != "" {
		req.ReasoningEffort = a.cfg.Effort
		req.Thinking = &deepseek.ThinkingMode{Type: "enabled"}
	}
	if a.cfg.Tools != nil {
		req.Tools = a.cfg.Tools.Wire()
	}
	// Model safety check (config `safety_check: "high"`, read once at
	// session startup). Absent when off, keeping the body byte-identical
	// to a pre-SC1 request — the prefix cache keys on those bytes.
	if a.cfg.SafetyCheck != "" {
		req.SafetyCheck = &deepseek.SafetyCheck{Level: a.cfg.SafetyCheck}
	}

	stream, err := a.cfg.Client.ChatStream(ctx, req)
	if err != nil {
		return deepseek.Message{}, deepseek.Usage{}, "", err
	}

	assistant := deepseek.Message{Role: deepseek.RoleAssistant}
	started := false

	// Tool-call assembly: DeepSeek streams tool_calls as deltas keyed by
	// `index`. The first delta for an index has id/type/name; subsequent
	// deltas just append to function.arguments.
	pending := map[int]*deepseek.ToolCall{}
	maxIdx := -1

	var (
		usage  deepseek.Usage
		finish string
	)

	for ev := range stream {
		switch ev.Type {
		case deepseek.EventDelta:
			if !started {
				out <- MessageStart{Message: assistant}
				started = true
			}
			assistant.Content += ev.Delta
			out <- MessageDelta{Delta: ev.Delta, Reasoning: false}

		case deepseek.EventReasoningDelta:
			if !started {
				out <- MessageStart{Message: assistant}
				started = true
			}
			assistant.ReasoningContent += ev.Delta
			out <- MessageDelta{Delta: ev.Delta, Reasoning: true}

		case deepseek.EventToolCallDelta:
			if !started {
				out <- MessageStart{Message: assistant}
				started = true
			}
			tc := ev.ToolCall
			cur, ok := pending[tc.Index]
			if !ok {
				cur = &deepseek.ToolCall{Index: tc.Index, Type: "function"}
				pending[tc.Index] = cur
				if tc.Index > maxIdx {
					maxIdx = tc.Index
				}
			}
			if tc.ID != "" {
				cur.ID = tc.ID
			}
			if tc.Type != "" {
				cur.Type = tc.Type
			}
			if tc.Function.Name != "" {
				cur.Function.Name = tc.Function.Name
			}
			if tc.Function.Arguments != "" {
				cur.Function.Arguments += tc.Function.Arguments
			}

		case deepseek.EventDone:
			usage = ev.Usage
			finish = ev.FinishReason
		}
	}

	if maxIdx >= 0 {
		assistant.ToolCalls = make([]deepseek.ToolCall, 0, maxIdx+1)
		for i := 0; i <= maxIdx; i++ {
			tc, ok := pending[i]
			if !ok {
				continue
			}
			// Clear Index on the persisted message — it's a stream-only
			// field; storing it would leak into subsequent request bodies.
			tc.Index = 0
			assistant.ToolCalls = append(assistant.ToolCalls, *tc)
		}
	}

	// Surface context cancellation as an explicit error so the agent
	// loop can drop the partial turn (see the user-cancel branch in
	// Prompt). Without this, a stream interrupted by Esc returns a
	// nil error here, the partial assistant message gets appended,
	// and any tool_calls it contains have no matching tool results —
	// poisoning the next API request.
	if err := ctx.Err(); err != nil {
		return assistant, usage, finish, err
	}

	// Safety refusal (config `safety_check: "high"`): the model declined
	// to answer and the API terminated the stream with finish_reason
	// "refusal". That is a legitimate terminal outcome, NOT a stream
	// failure — the documented client contract is to replace whatever
	// was shown with the refusal text. Record the in-band marker as the
	// assistant content and let the turn end normally: no ErrorEvent, no
	// retry (a retried refusal just re-triggers the filter and burns
	// tokens). Placed BEFORE the empty-response guard so a contentless
	// refusal isn't mistaken for a silent model.
	if isSafetyRefusal(finish) {
		assistant.Content = safetyRefusalMarker
		// A refusal has no answer to act on. Drop any half-streamed
		// tool_calls — Prompt's invariant check requires
		// tool_calls ⇔ finish_reason="tool_calls", and a refusal can
		// never carry that pairing.
		assistant.ToolCalls = nil
		if !started {
			out <- MessageStart{Message: assistant}
			started = true
		}
		// Surface the marker in the live stream too: usually nothing
		// streamed before the refusal, so without this delta the TUI
		// would commit an empty assistant block and the turn would end
		// silently on screen. (If a partial answer did stream, the
		// marker follows it as the "this was replaced" notice.)
		out <- MessageDelta{Delta: safetyRefusalMarker}
	}

	// Empty-response guard: the assistant message has nothing to say.
	// Committing it would leave an orphan assistant turn with no content
	// and no tool_calls, which DeepSeek rejects on the next request as
	// "Invalid assistant message: content or tool_calls must be set"
	// (PRD §4.5.1, pitfalls/message-contract.md).
	//
	// Split on `started` (did any event reach `out`?):
	//   - nothing streamed + normal finish → retryable sentinel; the
	//     retry loop re-issues the request, and since attempt 1 emitted
	//     no events there is nothing to duplicate on screen;
	//   - reasoning streamed, then silence → the partial block is
	//     already visible, so it is NOT retried (a retry would
	//     double-render the thinking). Since card c_7kco3z it is no
	//     longer a hard error either: it returns errReasoningOnlyEmpty
	//     after booking emptyResponseMarker as the content, which
	//     Prompt's self-heal gate treats like the clean-empty case. The
	//     reasoning_content stays on the message (it was really billed
	//     and already rendered; the send path strips it, so no wire
	//     cost). The marker delta goes out HERE, next to the block that
	//     is open — emitting a MessageStart would open a second
	//     assistant block in the TUI.
	if assistant.Content == "" && len(assistant.ToolCalls) == 0 {
		if !started && (finish == "" || finish == "stop") {
			return assistant, usage, finish, errEmptyResponse
		}
		// Only the STARTED shape is the reasoning-only salvage. A
		// !started empty with some other finish (e.g. "length") emitted
		// nothing at all, so there is no open block to keep — but it is
		// still not a session death sentence: the budget went into
		// hidden reasoning the client cannot see. Return the dedicated
		// sentinel and let Prompt book budgetExhaustedMarker via the
		// normal MessageStart path. (Card c_lh6tlq: this used to be a
		// hand-built errors.New, which no errors.Is could match, so the
		// self-heal gate missed it and the session died.)
		if started {
			assistant.Content = emptyResponseMarker
			out <- MessageDelta{Delta: emptyResponseMarker}
			return assistant, usage, finish, errReasoningOnlyEmpty
		}
		return assistant, usage, finish, errBudgetExhaustedEmpty
	}

	if !started {
		// Defensive: unreachable today — every emission path sets
		// `started`, so !started implies the guard above returned. Kept
		// so a future emission channel that forgets to set it still
		// opens the UI's assistant block instead of rendering nothing.
		out <- MessageStart{Message: assistant}
	}

	return assistant, usage, finish, nil
}

// sessionID returns the live conversation identity for
// ChatRequest.SessionID (x-opencode-session on the OpenCode lane); ""
// when Config.SessionID is unset.
func (a *Agent) sessionID() string {
	if a.cfg.SessionID == nil {
		return ""
	}
	return a.cfg.SessionID()
}

// runTurnLLM is the second-tier streaming path using llm.Provider.
// It translates messages to/from the generic format and reassembles the
// assistant turn as a deepseek.Message so the rest of the agent loop
// (history, session save, TUI rendering) is unchanged.
func (a *Agent) runTurnLLM(ctx context.Context, out chan<- Event) (deepseek.Message, deepseek.Usage, string, error) {
	// Same attachment station as the DeepSeek path (see
	// runTurnDeepSeek), in the same order: capability gate → resolve
	// assets → PrepareMessages → convert. The gates are evaluated here,
	// at send time, because /model can swap the model (and ACP the
	// whole lane) between the submit and this request.
	prepared := a.messages
	vision := modelcap.Vision(a.cfg.Model)
	docs := modelcap.Files(a.cfg.Model)
	if len(prepared) > 0 && !vision {
		prepared = deepseek.WithoutImages(prepared)
	}
	if a.cfg.ImageLoader != nil {
		prepared = deepseek.ResolveImages(prepared, a.cfg.ImageLoader)
	}
	// Documents on the second-tier path materialise as data: URLs (the
	// Files API's file_id is DeepSeek-wire-only). The FileResolver's
	// loader is wired on every lane; its Upload half stays nil here.
	if docs && a.cfg.FileResolver != nil && a.cfg.FileResolver.Load != nil {
		prepared = deepseek.ResolveFileData(prepared, a.cfg.FileResolver.Load)
	}
	if a.cfg.PrepareMessages != nil {
		prepared = a.cfg.PrepareMessages(prepared)
	}
	// msgsToLLMWithAttachments is the byte-shape conversion; it shouldn't
	// know about calibration semantics — and it must not decide
	// capability itself (the gates above already did).
	req := llm.ChatRequest{
		Model:    a.cfg.Model,
		Messages: msgsToLLMWithAttachments(prepared, vision, docs),
		Tools:    toolsToLLM(a.cfg.Tools),
		// Same cap authority as the DeepSeek path (card c_rnhce7). This
		// used to read cfg.MaxTokens, which silently pinned every
		// second-tier turn at 16K: /effort max could not raise it, and
		// the value was never clamped to the model's real ceiling either.
		MaxTokens: a.turnMaxTokens(),
		// Same single-source discipline as MaxTokens: the session's
		// temperature knob, forwarded on every second-tier lane too.
		// nil = key absent = the pre-knob bytes.
		Temperature: a.cfg.Temperature,
		// Same discipline for the effort pick. "" is the common
		// default (no override) and stays absent on every wire; an
		// adapter whose endpoint does not take the key drops it
		// (openai.Client forwards it only when opted in).
		ReasoningEffort: a.cfg.Effort,
		SessionID:       a.sessionID(),
	}

	stream, err := a.cfg.Provider.ChatStream(ctx, req)
	if err != nil {
		return deepseek.Message{}, deepseek.Usage{}, "", err
	}

	assistant := deepseek.Message{Role: deepseek.RoleAssistant}
	started := false
	var finish string
	var inputTokens, outputTokens, cachedInput int

	for ev := range stream {
		switch e := ev.(type) {
		case llm.ReasoningDelta:
			// Chain-of-thought, same shape as the DeepSeek lane's
			// EventReasoningDelta: it accumulates on the assistant
			// message (persisted, replayed by ACP session/load) and
			// streams with Reasoning=true (TUI reasoning region, ACP
			// agent_thought_chunk). It never reaches this lane's wire:
			// msgsToLLMWithAttachments has no reasoning slot to copy
			// it into, so request bytes are unchanged.
			if !started {
				out <- MessageStart{Message: assistant}
				started = true
			}
			assistant.ReasoningContent += e.Delta
			out <- MessageDelta{Delta: e.Delta, Reasoning: true}

		case llm.TextDelta:
			if !started {
				out <- MessageStart{Message: assistant}
				started = true
			}
			assistant.Content += e.Delta
			out <- MessageDelta{Delta: e.Delta, Reasoning: false}

		case llm.ToolCallDone:
			if !started {
				out <- MessageStart{Message: assistant}
				started = true
			}
			assistant.ToolCalls = append(assistant.ToolCalls, deepseek.ToolCall{
				ID:   e.ID,
				Type: "function",
				Function: deepseek.ToolCallFunc{
					Name:      e.Name,
					Arguments: e.Arguments,
				},
			})

		case llm.TurnDone:
			finish = e.FinishReason
			inputTokens = e.InputTokens
			outputTokens = e.OutputTokens
			cachedInput = e.CachedInputTokens

		case llm.ErrorEvent:
			return assistant, deepseek.Usage{}, "", e.Err
		}
	}

	if ctx.Err() != nil {
		return assistant, deepseek.Usage{}, finish, ctx.Err()
	}

	// Safety refusal: same terminal outcome as the DeepSeek path, and the
	// same placement rule — BEFORE the empty guard, or a contentless
	// refusal gets mistaken for a silent upstream. The second-tier lanes
	// pass provider stop reasons through verbatim ("refusal" from
	// Anthropic, "content_filter" from OpenAI-compatible backends), so
	// this branch is reachable on every one of them; leaving it out made
	// a deliberate refusal a session death sentence (card c_lh6tlq).
	if isSafetyRefusal(finish) {
		assistant.Content = safetyRefusalMarker
		assistant.ToolCalls = nil
		if !started {
			out <- MessageStart{Message: assistant}
			started = true
		}
		out <- MessageDelta{Delta: safetyRefusalMarker}
	}

	// Empty-response guard: same rationale AND same three-shape split as
	// runTurnDeepSeek — a clean empty returns the retryable sentinel
	// (nothing was emitted); the started-but-empty shape is not retried
	// and, since card c_7kco3z, returns errReasoningOnlyEmpty with the
	// marker booked as content so Prompt self-heals instead of dying; the
	// !started + odd-finish shape is errBudgetExhaustedEmpty, which books
	// budgetExhaustedMarker through the loop's MessageStart path (card
	// c_lh6tlq — hidden thinking burns the budget, no delta arrives,
	// `started` stays false, finish is "length". Since llm.ReasoningDelta
	// (card c_7caqcj) a compatible gateway that streams its reasoning
	// opens the block instead and lands in the salvage branch.)
	if assistant.Content == "" && len(assistant.ToolCalls) == 0 {
		if !started && (finish == "" || finish == "stop") {
			return assistant, deepseek.Usage{}, finish, errEmptyResponse
		}
		if started {
			// Reasoning already streamed (llm.ReasoningDelta): the block
			// is open and the thinking is on screen, so this is the
			// reasoning-only salvage, not a budget-exhausted empty. The
			// reasoning stays on the message (billed and rendered; this
			// lane never sends it back).
			assistant.Content = emptyResponseMarker
			out <- MessageDelta{Delta: emptyResponseMarker}
			return assistant, deepseek.Usage{}, finish, errReasoningOnlyEmpty
		}
		return assistant, deepseek.Usage{}, finish, errBudgetExhaustedEmpty
	}

	if !started {
		// Defensive: see runTurnDeepSeek — unreachable by construction.
		out <- MessageStart{Message: assistant}
	}

	// Map the provider's usage onto deepseek.Usage's cache-hit/miss
	// split so pricing.Cost prices all three buckets. Without this the
	// hit/miss fields stay 0 and Cost — which bills input ONLY via those
	// two buckets — reports input cost $0 on every second-tier turn
	// (the GLM lane's "$0 statistics" bug). Providers that report no
	// cache detail (CachedInputTokens=0) price the full input at the
	// miss rate: conservative, never under-bills.
	cached := min(cachedInput, inputTokens)
	usage := deepseek.Usage{
		PromptTokens:          inputTokens,
		CompletionTokens:      outputTokens,
		TotalTokens:           inputTokens + outputTokens,
		PromptCacheHitTokens:  cached,
		PromptCacheMissTokens: inputTokens - cached,
	}
	return assistant, usage, finish, nil
}

// dispatchTool emits ToolExecStart/End around a single tool invocation.
// When the tool implements tools.StreamingTool, intermediate output is
// piped through as ToolDelta events so the TUI can render reasoner
// chain-of-thought live instead of staring at a spinner for 30+ seconds.
func (a *Agent) dispatchTool(ctx context.Context, tc deepseek.ToolCall, out chan<- Event) (string, error) {
	// The tool-call id rides the ctx so a tool that ties side state to the
	// call (bash's ACP terminal runner, c_jvz5cu) can key on it without a
	// Sink/interface change.
	ctx = tools.WithCallID(ctx, tc.ID)
	out <- ToolExecStart{
		CallID: tc.ID,
		Name:   tc.Function.Name,
		Args:   tc.Function.Arguments,
	}

	var args json.RawMessage
	if tc.Function.Arguments != "" {
		args = json.RawMessage(tc.Function.Arguments)
	} else {
		args = json.RawMessage("{}")
	}

	if a.cfg.Tools == nil {
		err := fmt.Errorf("agent: no tools registered; LLM requested %q", tc.Function.Name)
		out <- ToolExecEnd{CallID: tc.ID, Name: tc.Function.Name, Err: err, Args: tc.Function.Arguments}
		return "", err
	}

	tool := a.cfg.Tools.Lookup(tc.Function.Name)
	if tool == nil {
		err := fmt.Errorf("%w: %s (known: %v)", tools.ErrUnknownTool, tc.Function.Name, a.cfg.Tools.Names())
		out <- ToolExecEnd{CallID: tc.ID, Name: tc.Function.Name, Err: err, Args: tc.Function.Arguments}
		return "", err
	}

	// PreToolUseHook: permission gates, audit, secret redaction. Deny
	// short-circuits — the deny text becomes the tool result (mirrors
	// permission.ErrDenied flow). Args rewrite is reserved for narrow
	// uses like redacting secrets out of bash commands.
	preTool, hookErr := a.hooks().ApplyPreToolUse(ctx, agenthook.PreToolUseIn{
		CallID: tc.ID,
		Name:   tc.Function.Name,
		Args:   args,
	})
	if hookErr != nil {
		out <- ToolExecEnd{CallID: tc.ID, Name: tc.Function.Name, Err: hookErr, Args: tc.Function.Arguments}
		return "", hookErr
	}
	if preTool.Deny != "" {
		a.hooks().NotifyPostToolUse(ctx, agenthook.PostToolUseEvent{
			CallID: tc.ID, Name: tc.Function.Name, Args: args, Result: preTool.Deny,
		})
		out <- ToolExecEnd{CallID: tc.ID, Name: tc.Function.Name, Result: preTool.Deny, Args: tc.Function.Arguments}
		return preTool.Deny, nil
	}
	if preTool.Args != nil {
		args = preTool.Args
	}

	var (
		result string
		err    error
	)
	// Panic containment for the tool body (c_vfgeam): tools run on
	// dispatch goroutines of their own (partitioned dispatch), so the
	// main loop's recover never sees a tool panic — without this one a
	// panicking tool kills the whole process. Contained here it degrades
	// to a failed tool call: the model sees the error, retries or
	// works around it, and the turn still terminates observably.
	func() {
		defer func() {
			if r := recover(); r != nil {
				result, err = "", fmt.Errorf("agent: tool %s panicked: %v\n%s",
					tc.Function.Name, r, debug.Stack())
			}
		}()
		if st, ok := tool.(tools.StreamingTool); ok {
			// push is the tool's only way to surface intermediate output.
			// The select makes the call ctx-aware: if the agent's event
			// channel is full AND ctx gets cancelled (Esc), push returns
			// the cancel error so the tool can bail. No pump goroutine
			// needed — the callback IS the pump.
			push := func(d tools.StreamDelta) error {
				select {
				case out <- ToolDelta{
					CallID:    tc.ID,
					Name:      tc.Function.Name,
					Delta:     d.Delta,
					Reasoning: d.Reasoning,
				}:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			result, err = st.ExecuteStream(ctx, args, push)
		} else {
			result, err = tool.Execute(ctx, args)
		}
	}()

	a.hooks().NotifyPostToolUse(ctx, agenthook.PostToolUseEvent{
		CallID: tc.ID,
		Name:   tc.Function.Name,
		Args:   args,
		Result: result,
		Err:    err,
	})
	out <- ToolExecEnd{
		CallID: tc.ID,
		Name:   tc.Function.Name,
		Result: result,
		Err:    err,
		Args:   tc.Function.Arguments,
	}
	return result, err
}

// emptyToolContentPlaceholder is the substitute for tool results that
// resolve to "". DeepSeek strictly requires the `content` field on
// tool-role messages, but `deepseek.Message.Content` is tagged
// `omitempty` — an empty string disappears from the wire body and the
// next API call fails with `messages[N]: missing field 'content'`.
// memory_observe is the canonical offender (returns "" by design as a
// "succeeds silently" signal); any future tool that does the same gets
// the same treatment for free. A short, neutral string keeps the
// LLM's history readable without faking a meaningful return value.
const emptyToolContentPlaceholder = "(no output)"

// ToolErrorPrefix is the wire-format prefix buildToolResultMsg stamps
// on every failed tool result. It is a contract, not prose:
// internal/friction scores a tool message as an Error by scanning for
// this prefix verbatim, so the wording is frozen — additions to the
// error text go after it, never by rewording it (the [plan: approved]
// marker precedent for parsed tool-result strings).
const ToolErrorPrefix = "tool error: "

// buildToolResultMsg constructs the deepseek.Message for a tool result.
// Centralised so the two dispatch paths (concurrent read-only batch +
// sequential mixed batch) can't drift, and so the empty-content guard
// has exactly one home. Errors always win: a non-nil terr formats into
// the message regardless of what result the tool partially produced.
//
// It is ALSO the single output-side credential seam (card c_ple2ns): a
// tool's stdout is chosen by the model or by third-party code, so
// `npm test` printing a token or a compiler error quoting a key is
// invisible to childenv's name-based scrub (which only guards the input
// side) and would otherwise be persisted verbatim in the session JSONL
// forever. Redaction runs last, after the error/placeholder shaping, so
// ToolErrorPrefix stays the first bytes of an error result (internal/
// friction parses it) while the values inside are masked. r may be nil —
// a no-op for tests and for sessions started with no credential in the
// environment.
func buildToolResultMsg(callID, result string, terr error, r *redact.Redactor) deepseek.Message {
	msg := deepseek.Message{
		Role:       deepseek.RoleTool,
		ToolCallID: callID,
		Content:    result,
	}
	if terr != nil {
		msg.Content = ToolErrorPrefix + fmt.Sprint(terr)
	}
	if msg.Content == "" {
		msg.Content = emptyToolContentPlaceholder
	}
	msg.Content = r.String(msg.Content)
	return msg
}

// readOnlyCall reports whether tc is backed by a tools.ReadOnlyTool —
// eligible for concurrent dispatch in a partitioned batch. Calls that
// don't resolve (nil registry, unknown name) are NOT read-only: they
// take the sequential stream, where dispatchTool surfaces the error.
func readOnlyCall(tc deepseek.ToolCall, reg *tools.Registry) bool {
	if reg == nil {
		return false
	}
	_, ok := reg.Lookup(tc.Function.Name).(tools.ReadOnlyTool)
	return ok
}

func sumUsage(a, b deepseek.Usage) deepseek.Usage {
	return deepseek.Usage{
		PromptTokens:          a.PromptTokens + b.PromptTokens,
		CompletionTokens:      a.CompletionTokens + b.CompletionTokens,
		TotalTokens:           a.TotalTokens + b.TotalTokens,
		PromptCacheHitTokens:  a.PromptCacheHitTokens + b.PromptCacheHitTokens,
		PromptCacheMissTokens: a.PromptCacheMissTokens + b.PromptCacheMissTokens,
	}
}

// roundStopReason reports the round-level bound a Prompt round has
// reached, or "" when the loop may continue. Checked at turn boundaries
// only: a bound stops the NEXT model call, it never interrupts a turn's
// settled accounting.
func (a *Agent) roundStopReason(total deepseek.Usage, wallClockHit bool) string {
	if a.cfg.MaxTotalTokens > 0 && usageTokens(total) >= a.cfg.MaxTotalTokens {
		return FinishTokenBudget
	}
	if wallClockHit {
		return FinishWallClock
	}
	return ""
}

// usageTokens is the token count Config.MaxTotalTokens is compared
// against. TotalTokens is the wire's own sum; a lane that reports the
// two halves but leaves TotalTokens zero still counts, so the budget
// can never be silently bypassed by a partial usage struct.
func usageTokens(u deepseek.Usage) int {
	if n := u.PromptTokens + u.CompletionTokens; n > u.TotalTokens {
		return n
	}
	return u.TotalTokens
}
