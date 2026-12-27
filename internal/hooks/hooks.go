// Package hooks defines lifecycle interception points for the seek agent.
//
// Two kinds of hooks, separated at the type level so prefix-cache safety is a
// compile-time property rather than a convention:
//
//   - Decorators (PrePromptHook, PreToolUseHook) run synchronously in
//     registration order and may mutate the request — but only at the
//     turn frontier: PrePromptOut's two fields (UserText, Prepend) are
//     the entire write surface, history is append-only, and injected
//     bytes commit once and are never rewritten (the three-zone model,
//     feature-hooks-injection §4.1: only write the future, never the
//     past, session constants frozen). Non-deterministic decorator
//     output does NOT break the prefix cache (commit-once guarantees
//     the old bytes are never re-sent differently); its real cost is
//     token budget — every turn's new bytes enter history permanently.
//
//   - Observers (PreTurn, PostTurn, PostToolUse, SessionStart,
//     SessionEnd, plus the P3 points SubagentStart, SubagentStop, Stop,
//     PreCompact, Notification) have no return value. The interface
//     signature itself enforces that they cannot alter the
//     conversation, the request, or control flow.
package hooks

import (
	"context"

	"github.com/whyiyhw/seek/internal/agenthook"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// PrePromptHook fires once per Prompt() call, before the user message is
// appended to history.
type PrePromptHook interface {
	OnPrePrompt(ctx context.Context, in PrePromptIn) (PrePromptOut, error)
}

// PrePromptIn / PrePromptOut are the kernel-side types (see
// internal/agenthook for field semantics) — aliased, not copied, so a
// hook written against this package is directly what pkg/agent fires.
type (
	PrePromptIn  = agenthook.PrePromptIn
	PrePromptOut = agenthook.PrePromptOut
)

// PreToolUseHook fires before each tool invocation. Use it for permission
// gates, audit logging, or redacting secrets out of args. The first hook
// to return a non-empty Deny short-circuits the chain.
type PreToolUseHook interface {
	OnPreToolUse(ctx context.Context, in PreToolUseIn) (PreToolUseOut, error)
}

type (
	PreToolUseIn  = agenthook.PreToolUseIn
	PreToolUseOut = agenthook.PreToolUseOut
)

// The agent-loop observer events are kernel-side types too (aliases).
type (
	PreTurnEvent     = agenthook.PreTurnEvent
	PostTurnEvent    = agenthook.PostTurnEvent
	PostToolUseEvent = agenthook.PostToolUseEvent
)

type SessionStartEvent struct {
	ID      string
	Model   string
	CWD     string
	Resumed bool
}

type SessionEndEvent struct {
	ID        string
	Turns     int
	ToolCalls int
	Usage     deepseek.Usage
}

// Observer-only events: timeout / non-zero exit is log-and-continue; pre_tool
// stays the only deny point.

// SubagentStartEvent fires after the subagent Manager emits its
// `started` event (sync and background spawns alike).
type SubagentStartEvent struct {
	SID  string // sub-sid, unique per run
	Type string // agent type slug ("" = built-in general)
	Desc string // one-line task description from the spawn args
}

// SubagentStopEvent fires when a subagent reaches any terminal state
// (completed / failed / killed / orphaned).
type SubagentStopEvent struct {
	SID    string
	Type   string
	Desc   string
	Status string // completed | failed | killed | orphaned
	Turns  int    // LLM turns the subagent took
	Tokens int64  // prompt+completion total for the run
}

// StopEvent fires once per Prompt() call (kernel-side alias; doc on
// agenthook.StopEvent).
type StopEvent = agenthook.StopEvent

// PreCompactEvent fires before /compact rewrites history (before the
// LLM summarisation call, not after).
type PreCompactEvent struct {
	Trigger string // "manual" today; reserved for future auto triggers
}

// NotificationEvent fires when something surfaces outside the TUI's
// text plane: an OS notification (pillar H Notifier) or an ask_user
// picker popping up.
type NotificationEvent struct {
	Kind  string // e.g. "os" | "ask_user"
	Title string
}

type PreTurnObserver interface {
	OnPreTurn(ctx context.Context, ev PreTurnEvent)
}

type PostTurnObserver interface {
	OnPostTurn(ctx context.Context, ev PostTurnEvent)
}

type PostToolUseObserver interface {
	OnPostToolUse(ctx context.Context, ev PostToolUseEvent)
}

type SessionStartObserver interface {
	OnSessionStart(ctx context.Context, ev SessionStartEvent)
}

type SessionEndObserver interface {
	OnSessionEnd(ctx context.Context, ev SessionEndEvent)
}

type SubagentStartObserver interface {
	OnSubagentStart(ctx context.Context, ev SubagentStartEvent)
}

type SubagentStopObserver interface {
	OnSubagentStop(ctx context.Context, ev SubagentStopEvent)
}

type StopObserver interface {
	OnStop(ctx context.Context, ev StopEvent)
}

type PreCompactObserver interface {
	OnPreCompact(ctx context.Context, ev PreCompactEvent)
}

type NotificationObserver interface {
	OnNotification(ctx context.Context, ev NotificationEvent)
}
