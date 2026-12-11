// Package agenthook is the kernel-side hook contract: the narrow
// interface pkg/agent fires lifecycle hooks through, plus the value
// types crossing it (v8 U3 — the pkg/agent -> internal/hooks direction
// edge inverted, docs/prd/v8.md §9.9).
//
// It exists so the agent loop never imports internal/hooks, which drags
// internal/hooksconfig and BurntSushi/toml into the kernel. The
// dependency now points periphery -> kernel: internal/hooks aliases
// these types (hooks.PrePromptIn = agenthook.PrePromptIn, …) and
// *hooks.Registry satisfies Hooks. Types live here rather than in
// pkg/agent so internal/hooks' importers (memory, subagent,
// skilldistill) do not start pulling the whole agent package.
//
// Stdlib + pkg/deepseek only — this package is in
// scripts/kernel-packages.txt and must stay a leaf of the kernel.
// Semantics of every field (decorator vs observer, the commit-once
// Prepend seam) are documented on the hooks package, which owns them.
package agenthook

import (
	"context"
	"encoding/json"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

// Hooks is the dispatch surface pkg/agent calls. Method names and
// signatures mirror *hooks.Registry so it satisfies this directly.
//
// Nil contract: a nil Hooks interface means "no hooks" (pkg/agent
// substitutes a no-op). A non-nil interface holding a nil pointer is
// called as-is, so implementations must be nil-receiver safe — as
// *hooks.Registry is.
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

// PrePromptOut returns the modifications the hook wants applied. Both
// fields are optional.
//
// UserText: empty string means "no change" — the working text from the
// previous hook in the chain (or the original) is preserved. Hooks that
// genuinely want to clear the user text should set a single space; the
// "" convention is what makes the common no-op case ergonomic.
//
// Prepend: user-role messages inserted BEFORE the user turn. By
// convention wrap injected content in <context>...</context> tags so the
// model can tell context from instructions. Prepend stays user-role on
// purpose — keeping injected bytes in the cache-volatile (this-turn) region
// avoids rewriting the system prompt, which is the most cache-sensitive
// part of the history.
type PrePromptOut struct {
	UserText string
	Prepend  []deepseek.Message
}

type PreToolUseIn struct {
	CallID string
	Name   string
	Args   json.RawMessage
}

// PreToolUseOut: at most one of Deny / Args should be set.
//
// Deny, non-empty, vetoes the call. The text becomes the tool result fed
// back to the LLM (mirrors permission.ErrDenied — the model sees the
// refusal and can ask the user, retry differently, or move on).
//
// Args, non-nil, replaces the args passed to the tool. This field exists
// for one purpose only: redacting secrets out of args before execution
// (e.g., scrubbing tokens from bash commands). General-purpose args
// rewriting is intentionally not supported — that's middleware territory
// and we don't want it; tools should validate their own args.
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

// StopEvent fires once per Prompt() call after the whole reply settles
// — final answer, max turns, ctx cancel, or fatal error, whichever
// ended it. Distinct granularity from PostTurn: PostTurn fires per
// model turn (a Prompt may contain several), Stop fires once per
// round.
type StopEvent struct {
	Turns  int    // total model turns in this Prompt() call
	Finish string // Prompt-level outcome (wiring chooses vocabulary)
}
