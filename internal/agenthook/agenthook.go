// Package agenthook is the narrow hook contract pkg/agent fires through, so
// the kernel never imports internal/hooks. Stdlib and pkg/deepseek only.
package agenthook

import (
	"context"
	"encoding/json"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

// Hooks is the dispatch surface pkg/agent calls. nil means no hooks; a non-nil
// interface holding a nil pointer is called as-is, so implementations must be
// nil-receiver safe.
type Hooks interface {
	ApplyPrePrompt(ctx context.Context, in PrePromptIn) (PrePromptOut, error)
	ApplyPreToolUse(ctx context.Context, in PreToolUseIn) (PreToolUseOut, error)
	NotifyPreTurn(ctx context.Context, ev PreTurnEvent)
	NotifyPostTurn(ctx context.Context, ev PostTurnEvent)
	NotifyPostToolUse(ctx context.Context, ev PostToolUseEvent)
	NotifyStop(ctx context.Context, ev StopEvent)
}

// PrePromptIn carries the original user text and a read-only snapshot of
// history. Mutating History is undefined behaviour — Registry passes a
// defensive copy but hooks should not rely on that.
type PrePromptIn struct {
	UserText string
	History  []deepseek.Message
}

// PrePromptOut holds a hook's optional changes: UserText "" means unchanged (a
// single space clears); Prepend messages go before the user turn as user-role,
// keeping injected bytes out of the cached system prompt.
type PrePromptOut struct {
	UserText string
	Prepend  []deepseek.Message
}

type PreToolUseIn struct {
	CallID string
	Name   string
	Args   json.RawMessage
}

// PreToolUseOut sets at most one of Deny (vetoes; the text becomes the tool
// result) or Args (only for redacting secrets).
type PreToolUseOut struct {
	Deny string
	Args json.RawMessage
}

type PreTurnEvent struct {
	Index   int
	History []deepseek.Message
}

type PostTurnEvent struct {
	Index     int
	Usage     deepseek.Usage
	ToolCalls int
	Finish    string
}

type PostToolUseEvent struct {
	CallID string
	Name   string
	Args   json.RawMessage
	Result string
	Err    error
}

// StopEvent fires once per Prompt() call however it ends, unlike PostTurn
// which fires per model turn.
type StopEvent struct {
	Turns  int    // total model turns in this Prompt() call
	Finish string // Prompt-level outcome (wiring chooses vocabulary)
}
