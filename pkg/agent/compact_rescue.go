package agent

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/whyiyhw/seek/internal/budget"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// If the history overflows the context window, the /compact request itself is
// rejected; the rescue caps oversized bodies, then drops the oldest messages.
// A request that fits stays byte-identical (prefix cache).

const (
	// rescueBodyCap is the per-message content cap stage 1 applies. 8 KiB
	// holds a full capped grep/read output with room for the truncation
	// notice, and keeps a couple hundred messages inside a 128K window.
	rescueBodyCap = 8 << 10

	// Reserved from the window for the summary; rescueBudget never reserves
	// less than max_tokens, since some APIs validate input + max_tokens ≤
	// window.
	rescueOutputReserve = 4096
)

// rescueNote is appended to the summariser prompt only when trimming
// fired, so the model states what era its briefing covers instead of
// hallucinating continuity over the elided messages.
const rescueNote = "\n\n[Context rescue: the conversation above is INCOMPLETE — the oldest messages were dropped and oversized bodies truncated to fit the context window. Start the briefing with one line stating how far back it reaches.]"

// rescueBudget returns the input-token budget for a summariser request: the
// model's window minus a reserve for the output (budget.Default for unknown
// models).
func rescueBudget(model string, maxTokens int) int {
	reserve := rescueOutputReserve
	if maxTokens > reserve {
		reserve = maxTokens
	}
	b := budget.Limit(model) - reserve
	if b < 1024 {
		b = 1024 // pathological floor: still leaves a workable head+prompt
	}
	return b
}

// ASCII ≈ 4 bytes/token, non-ASCII ≈ 1 token per rune, deliberately high so
// the rescue fires early rather than never; the 8 is per-message overhead.
func msgTokens(m deepseek.Message) int {
	n := 8
	for _, tc := range m.ToolCalls {
		n += len(tc.ID) + len(tc.Function.Name) + len(tc.Function.Arguments)/4
	}
	if m.Content == "" {
		return n
	}
	wide := 0
	for _, r := range m.Content {
		if r >= 0x80 {
			wide++
		}
	}
	runes := utf8.RuneCountInString(m.Content)
	return n + (runes-wide)/4 + wide
}

// estimateTokens approximates the input-token count of a message slice.
// Deterministic and allocation-free — the same estimate drives the
// pre-flight check and the trim loop's cut selection.
func estimateTokens(msgs []deepseek.Message) int {
	total := 0
	for _, m := range msgs {
		total += msgTokens(m)
	}
	return total
}

// rescueStats reports what a trim did, for the caller's logging/tests.
type rescueStats struct {
	active    bool // any trimming happened
	dropped   int  // oldest messages dropped (stage 2)
	truncated int  // oversized bodies capped (stage 1)
}

// No byte count in the marker, so a HasSuffix check lets a second trim pass
// skip already-capped bodies.
const rescueTruncMarker = "\n…[compact rescue: truncated]"

// trimForRescue returns msgs untouched when estimateTokens already fits
// budgetTokens (the normal path — callers rely on this for byte stability).
// The input slice is never mutated.
func trimForRescue(msgs []deepseek.Message, budgetTokens int) ([]deepseek.Message, rescueStats) {
	var stats rescueStats
	if estimateTokens(msgs) <= budgetTokens {
		return msgs, stats
	}
	stats.active = true
	out := slices.Clone(msgs)

	// Stage 1 — cap giant bodies in place.
	for i := range out {
		m := &out[i]
		if m.Role == deepseek.RoleSystem || len(m.Content) <= rescueBodyCap ||
			strings.HasSuffix(m.Content, rescueTruncMarker) {
			continue
		}
		cut := rescueBodyCap
		for cut > 0 && !utf8.RuneStart(m.Content[cut]) { // don't split a rune
			cut--
		}
		m.Content = string(m.Content[:cut]) + rescueTruncMarker
		stats.truncated++
	}
	if estimateTokens(out) <= budgetTokens {
		return out, stats
	}

	// head is the undroppable system prefix; the cut is never at len(out)-1,
	// so the summariser turn survives.
	head := 0
	for head < len(out) && out[head].Role == deepseek.RoleSystem {
		head++
	}
	suffixCosts := make([]int, len(out)+1)
	for i := len(out) - 1; i >= 0; i-- {
		suffixCosts[i] = suffixCosts[i+1] + msgTokens(out[i])
	}
	cut := len(out) - 1 // worst case: everything droppable goes
	for i := head; i < len(out)-1; i++ {
		// A cut AT a tool result would strand it without its parent
		// assistant message (dropped side) — an orphan the API rejects.
		if out[i].Role == deepseek.RoleTool {
			continue
		}
		if suffixCosts[i] <= budgetTokens {
			cut = i
			break
		}
	}
	if cut <= head {
		return out, stats // nothing droppable helped; send the stage-1 result
	}
	stats.dropped = cut - head
	kept := make([]deepseek.Message, 0, head+len(out)-cut)
	kept = append(kept, out[:head]...)
	kept = append(kept, out[cut:]...)
	return kept, stats
}

func prepareSummariseMessages(msgs []deepseek.Message, budgetTokens int) []deepseek.Message {
	trimmed, stats := trimForRescue(msgs, budgetTokens)
	if !stats.active {
		return trimmed
	}
	// The last message is the summariser prompt; tell the model what it
	// is NOT seeing so the briefing stays honest about its coverage.
	out := slices.Clone(trimmed)
	out[len(out)-1].Content += rescueNote
	return out
}

// Matching is loose on purpose: it only gates one trimmed retry, and providers
// word the error differently. 5xx are excluded.
func isContextOverflowError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *deepseek.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode >= 500 {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "maximum context") ||
		strings.Contains(s, "context length") ||
		strings.Contains(s, "context window") ||
		strings.Contains(s, "too long") ||
		strings.Contains(s, "input length")
}
