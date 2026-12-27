package suggester

import (
	"fmt"
	"strings"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

// calibrationTemplate is wire-format text kept stable and literal so the model
// recognises the pattern across turns.
const calibrationTemplate = "[calibration] Prior turn predicted the user would say: %q. They actually said: %q. Update your model of the user's intent for this turn."

const actualPrefixLen = 60

// InjectCalibration inspects msgs for a mispredict signal and, if present,
// returns a copy with a synthetic system message inserted right before the
// LAST user message. If the signal is absent (prediction matched, no
// prediction, or no user message at the end), returns msgs unchanged.
//
// The injected system note is NOT persisted — sessions store only
// `predicted_next` on the assistant message, and the calibration is
// reconstructed from there + the user message every time we rebuild the
// ChatRequest.
func InjectCalibration(msgs []deepseek.Message) []deepseek.Message {
	predicted, actual, ok := findMispredict(msgs)
	if !ok {
		return msgs
	}
	note := deepseek.Message{
		Role:    deepseek.RoleSystem,
		Content: fmt.Sprintf(calibrationTemplate, predicted, truncateRunes(actual, actualPrefixLen)),
	}
	// Insert the note immediately before the last user message — that
	// is, at index len(msgs)-1 (which is the user's position). Builds
	// a new slice so msgs's underlying array isn't mutated.
	out := make([]deepseek.Message, 0, len(msgs)+1)
	out = append(out, msgs[:len(msgs)-1]...)
	out = append(out, note)
	out = append(out, msgs[len(msgs)-1])
	return out
}

// "Most recent non-tool assistant" handles the tool-call interleave pattern: a
// turn may end with assistant→tool→tool→user (rare but possible in this
// codebase).
func findMispredict(msgs []deepseek.Message) (predicted, actual string, ok bool) {
	if len(msgs) < 2 {
		return "", "", false
	}
	last := msgs[len(msgs)-1]
	if last.Role != deepseek.RoleUser {
		return "", "", false
	}
	// Skip tool messages (tool results) and skip assistant messages whose
	// content was just a tool call dispatch (tool-call-only assistants don't
	// end the turn).
	for i := len(msgs) - 2; i >= 0; i-- {
		m := msgs[i]
		if m.Role == deepseek.RoleTool {
			continue
		}
		if m.Role != deepseek.RoleAssistant {
			// Hit a user / system message before finding an assistant
			// — no prediction to compare against (prior turn was the
			// session start or something equally cold).
			return "", "", false
		}
		// First assistant we hit. If it has a prediction AND it
		// didn't match the user's actual message, that's our signal.
		if m.PredictedNext == "" {
			return "", "", false
		}
		if normalizedMatch(last.Content, m.PredictedNext) {
			return "", "", false
		}
		return m.PredictedNext, last.Content, true
	}
	return "", "", false
}

// truncateRunes returns s truncated to at most n runes. Rune-aware
// so a CJK truncation lands on a character boundary, not in the
// middle of a UTF-8 sequence. Adds "…" suffix when truncated.
func truncateRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return strings.TrimSpace(string(runes[:n])) + "…"
}
