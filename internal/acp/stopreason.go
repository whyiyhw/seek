// Turn termination vocabulary: the response stopReason (ACP's enum) and the
// _seek_turn_stop frame, emitted exactly once before the response or error on
// every exit path, so having neither means the process died.
package acp

import (
	"context"
	"errors"
	"net"
)

// Response stopReason values (ACP spec enum); internal errors use the JSON-RPC
// error channel instead.
const (
	StopEndTurn         = "end_turn"          // model finished responding
	StopMaxTokens       = "max_tokens"        // token limit cut the response (finish_reason=length family)
	StopMaxTurnRequests = "max_turn_requests" // the agent's own turn bound cut the round (seek MaxTurns)
	StopRefusal         = "refusal"           // model declined (safety filter)
	StopCancelled       = "cancelled"         // client cancelled the turn
)

// Frame stopReason values carried on _seek_turn_stop, a superset of the
// response enum.
const (
	FrameStopEndTurn       = "end_turn"
	FrameStopMaxTokens     = "max_tokens"
	FrameStopRefusal       = "refusal"
	FrameStopSilentTimeout = "silent_timeout"
	FrameStopCancelled     = "cancelled"
	FrameStopInternalError = "internal_error"
	FrameStopInjected      = "injected"
	// FrameStopTokenBudget: stopped by the agent's token budget; the response
	// answers max_tokens.
	FrameStopTokenBudget = "token_budget"
	// FrameStopWallClock: stopped by the wall-clock bound; the response
	// answers cancelled.
	FrameStopWallClock = "wall_clock"
	// FrameStopMaxTurns: stopped by MaxTurns; the response answers
	// max_turn_requests.
	FrameStopMaxTurns = "max_turns"
)

// TurnStopSessionUpdate is the sessionUpdate tag of the termination
// frame. Underscore-prefixed per the v2 schema's reserved namespace for
// implementation-specific updates.
const TurnStopSessionUpdate = "_seek_turn_stop"

// TurnStopUpdate is the termination frame payload; fleet tooling matches on
// the raw upstream FinishReason.
type TurnStopUpdate struct {
	SessionUpdate string `json:"sessionUpdate"`
	StopReason    string `json:"stopReason"`
	Detail        string `json:"detail,omitempty"`
	FinishReason  string `json:"finishReason,omitempty"`
}

// NewTurnStop is the only sanctioned constructor: an update missing
// "sessionUpdate" is dropped by every client.
func NewTurnStop(reason, detail, finish string) TurnStopUpdate {
	return TurnStopUpdate{
		SessionUpdate: TurnStopSessionUpdate,
		StopReason:    reason,
		Detail:        detail,
		FinishReason:  finish,
	}
}

// IsLengthFinish reports whether a finish reason is in the token-limit family:
// "length" or "max_tokens".
func IsLengthFinish(finish string) bool {
	return finish == "length" || finish == "max_tokens"
}

// isRefusalFinish reports whether a finish reason means the model
// declined (DeepSeek "refusal", OpenAI-compatible "content_filter",
// Anthropic "refusal").
func isRefusalFinish(finish string) bool {
	return finish == "refusal" || finish == "content_filter"
}

// ResponseStopReason maps the upstream finish reason to the spec's stopReason;
// anything but truncation, refusal or a round-level bound is end_turn.
func ResponseStopReason(finish string) string {
	switch {
	case IsLengthFinish(finish), finish == FrameStopTokenBudget:
		return StopMaxTokens
	case isRefusalFinish(finish):
		return StopRefusal
	case finish == FrameStopWallClock:
		return StopCancelled
	case finish == FrameStopMaxTurns:
		return StopMaxTurnRequests
	default:
		return StopEndTurn
	}
}

// FrameStopFromFinish maps the final turn's finish reason to the
// termination frame's stopReason for turn exits that were neither an
// error nor a cancel.
func FrameStopFromFinish(finish string) string {
	switch {
	case IsLengthFinish(finish):
		return FrameStopMaxTokens
	case isRefusalFinish(finish):
		return FrameStopRefusal
	case finish == FrameStopTokenBudget:
		return FrameStopTokenBudget
	case finish == FrameStopWallClock:
		return FrameStopWallClock
	case finish == FrameStopMaxTurns:
		return FrameStopMaxTurns
	default:
		return FrameStopEndTurn
	}
}

// FrameStopFromError classifies a turn-killing error: context.Canceled is
// cancelled, deadlines and net timeouts are silent_timeout, the rest
// internal_error.
func FrameStopFromError(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return FrameStopCancelled
	case errors.Is(err, context.DeadlineExceeded):
		return FrameStopSilentTimeout
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return FrameStopSilentTimeout
	}
	return FrameStopInternalError
}
