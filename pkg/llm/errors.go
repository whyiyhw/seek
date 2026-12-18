package llm

import (
	"errors"
	"fmt"
)

// ModelDeprecatedError is a gateway's "this model id no longer exists"
// answer. The OpenCode Go and OpenDesign gateways both speak it: HTTP
// 410 with a machine-readable body naming the id and — usually — the id
// that replaced it:
//
//	{"type":"error",
//	 "error":{"type":"ModelDeprecated",
//	          "message":"Model longcat-2.5-free has been deprecated. Use longcat-2.5 instead."},
//	 "metadata":{"model":"longcat-2.5-free","replacement":"longcat-2.5"}}
//
// It is typed rather than a bare "status 410: <body>" string for two
// reasons. First, the raw JSON is unreadable at the one place a user
// meets it (the TUI's error line, ACP's stop detail), so Error() renders
// one actionable sentence. Second, the replacement is the VENDOR's own
// migration instruction — pkg/agent re-issues the turn on it instead of
// killing a session whose model merely got renamed (the pool churns on a
// days-long cadence, and a saved session can pin an id for weeks).
//
// 410 is deliberately still non-retryable as an HTTP status (a retry of
// the same id is guaranteed to fail); the migration is a different
// request, not a retry.
type ModelDeprecatedError struct {
	// Model is the id the request asked for — the gateway's metadata
	// when it names one, else the id the client sent.
	Model string
	// Replacement is the id the gateway says to use instead; "" when it
	// did not name one.
	Replacement string
	// Detail is the gateway's own message, verbatim. Display only.
	Detail string
}

// Error renders one line a user can act on. The wire JSON never appears:
// it is what made the original failure unreadable (a 410 body rendered
// verbatim in a chat pane is three lines of machine JSON with the useful
// sentence buried in the middle). Detail stays on the struct for callers
// that want the vendor's exact wording.
func (e *ModelDeprecatedError) Error() string {
	if e.Replacement != "" {
		return fmt.Sprintf("model %q has been retired by the provider — use %q instead", e.Model, e.Replacement)
	}
	return fmt.Sprintf("model %q has been retired by the provider and no replacement was named", e.Model)
}

// HTTPStatusError is a second-tier provider's non-2xx answer, typed so a
// caller can read the status without parsing a message string. pkg/agent's
// mid-turn compaction needs exactly that: a context-overflow 400/413 is
// worth one compact-and-retry, while the same words inside a 200 stream
// error or a 5xx are not (docs/design/midturn-compact.md §3.7).
//
// Error() keeps the "<provider>: status <code>: <body>" line every provider
// printed before this type existed, so error displays and tests that match
// on it are unchanged.
type HTTPStatusError struct {
	Provider string
	Status   int
	Body     string
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("%s: status %d: %s", e.Provider, e.Status, e.Body)
}

// HTTPStatusOf returns the HTTP status a provider typed into err (through
// any wrapping), or 0 when none did.
func HTTPStatusOf(err error) int {
	var se *HTTPStatusError
	if errors.As(err, &se) {
		return se.Status
	}
	return 0
}
