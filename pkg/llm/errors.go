package llm

import (
	"errors"
	"fmt"
)

// ModelDeprecatedError is a gateway's HTTP 410 "this model id no longer
// exists", usually naming a replacement that pkg/agent re-issues the turn on.
// Never retried on the same id.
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

// Error renders one actionable line without the wire JSON.
func (e *ModelDeprecatedError) Error() string {
	if e.Replacement != "" {
		return fmt.Sprintf("model %q has been retired by the provider — use %q instead", e.Model, e.Replacement)
	}
	return fmt.Sprintf("model %q has been retired by the provider and no replacement was named", e.Model)
}

// HTTPStatusError is a second-tier provider's non-2xx answer, typed so callers
// can read the status. Error() keeps the "<provider>: status <code>: <body>"
// form that tests match on.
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
