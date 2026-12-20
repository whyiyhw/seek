package subagent

import (
	"errors"
	"strings"

	"github.com/whyiyhw/seek/pkg/deepseek"
	"github.com/whyiyhw/seek/pkg/llm"
)

// Failure causes — a FINER, additive tag recorded on `failed` events next
// to the wire-format `reason` enum (internal/subagent/wireformat.go).
//
// Why this exists: `reason` is a CLOSED wire-format enum the model reads
// (`[agent: failed reason=spawn_error]`), and before this file every
// Runner error — a 429 quota wall, an empty upstream completion, a
// transport EOF — folded into `spawn_error`. The hint (carrying the real
// text) only ever lived in the PARENT's tool result; subagents.jsonl, the
// index `/agents` and transcript-stats fold, kept just "spawn_error". So
// the operator could not answer "how many subagents died to the provider
// quota?" from the index — measured 2026-12-19 on this machine: 147 of
// 152 failures were spawn_error; the wire text split into 112 rate_limit
// / 13 balance / 8 empty_response / 2 transport.
//
// The wire `reason=` string is UNCHANGED (closed enum discipline). `cause`
// is index-only (Event.Cause / Subagent.Cause), omitted when empty, so
// older indexes fold byte-identically and older readers ignore the key.
//
// `cause` is an OPEN set for readers: unknown values fold as-is; this
// list is what classifyFailureCause emits today.
const (
	// CauseRateLimit — HTTP 429 (quota or per-window rate limit).
	CauseRateLimit = "rate_limit"
	// CauseAuth — HTTP 401/403 (bad/missing credential).
	CauseAuth = "auth"
	// CauseBalance — HTTP 402 or a DeepSeek "insufficient_balance" body.
	CauseBalance = "balance"
	// CauseUpstream — HTTP 5xx from the provider.
	CauseUpstream = "upstream"
	// CauseTransport — connection-level failure (EOF, reset, timeout).
	CauseTransport = "transport"
	// CauseRoute — provider/model lane mismatch or a lane with no key.
	CauseRoute = "route"
	// CauseEmptyResponse — the child produced no terminal assistant text
	// (nil error with empty summary; upstream empty-completion give-up).
	CauseEmptyResponse = "empty_response"
	// CauseOther — anything the classifier does not recognize.
	CauseOther = "other"
)

// classifyFailureCause maps a Runner error onto the cause tag.
//
// Typed errors first (llm.HTTPStatusError from the second-tier lanes,
// deepseek.APIError from the first-class client), then message text for
// the shapes that never carry a status (route validation, the Runner's
// own empty-summary error, transport errors wrapped as "http: …").
func classifyFailureCause(err error) string {
	if err == nil {
		// Runner returned nil error AND empty summary — contract violation,
		// an empty-response verdict in substance.
		return CauseEmptyResponse
	}
	status := 0
	var llmErr *llm.HTTPStatusError
	if errors.As(err, &llmErr) {
		status = llmErr.Status
	}
	if status == 0 {
		var apiErr *deepseek.APIError
		if errors.As(err, &apiErr) {
			status = apiErr.StatusCode
		}
	}
	switch {
	case status == 429:
		return CauseRateLimit
	case status == 402:
		return CauseBalance
	case status == 401 || status == 403:
		return CauseAuth
	case status >= 500:
		return CauseUpstream
	}

	msg := err.Error()
	low := strings.ToLower(msg)
	// Text fallback for errors that lost their type (re-wrapped through
	// fmt.Errorf("%s") somewhere): the provider clients' own wording
	// "<provider>: status <code>: <body>".
	switch {
	case strings.Contains(msg, "status 429"):
		return CauseRateLimit
	case strings.Contains(msg, "status 402"):
		return CauseBalance
	case strings.Contains(msg, "status 401") || strings.Contains(msg, "status 403"):
		return CauseAuth
	case strings.Contains(msg, "status 502") || strings.Contains(msg, "status 503") ||
		strings.Contains(msg, "status 504") || strings.Contains(msg, "status 500"):
		return CauseUpstream
	}
	switch {
	case strings.Contains(msg, "does not belong to provider") ||
		strings.Contains(msg, "unknown model") ||
		strings.Contains(msg, "unknown provider") ||
		strings.Contains(msg, "has no configured API key"):
		return CauseRoute
	case strings.Contains(low, "insufficient_balance") ||
		strings.Contains(low, "insufficient balance"):
		return CauseBalance
	case strings.Contains(msg, "no terminal assistant message") ||
		strings.Contains(msg, "连续空补全占位") ||
		strings.Contains(low, "empty response"):
		return CauseEmptyResponse
	case strings.Contains(low, "http:") ||
		strings.Contains(low, "eof") ||
		strings.Contains(low, "connection reset") ||
		strings.Contains(low, "i/o timeout"):
		return CauseTransport
	}
	return CauseOther
}
