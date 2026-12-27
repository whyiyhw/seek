package subagent

import (
	"fmt"
	"strings"
)

// MaxSummaryBytes caps the byte length of the subagent's final summary body in
// the parent tool result.
//
// Truncation appends "\n…(truncated)".
const MaxSummaryBytes = 4096

// truncationSuffix is appended when summary exceeds MaxSummaryBytes.
// Lives as a const so tests can assert on it without copy-pasting
// the literal.
const truncationSuffix = "\n…(truncated)"

func shortSid(subSid string) string {
	if i := strings.LastIndex(subSid, "-"); i >= 0 && i < len(subSid)-1 {
		return subSid[i+1:]
	}
	return subSid
}

// Returns "" if the summary has no usable first line — the caller still emits
// the prefix without a headline so the wire format stays parseable.
func headline(summary string) string {
	for line := range strings.SplitSeq(summary, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if len(trimmed) > 120 {
			return trimmed[:120]
		}
		return trimmed
	}
	return ""
}

// truncateSummary enforces MaxSummaryBytes, stepping back to a rune boundary
// so no codepoint is split.
func truncateSummary(summary string) string {
	if len(summary) <= MaxSummaryBytes {
		return summary
	}
	limit := MaxSummaryBytes
	// Step back to the previous UTF-8 codepoint boundary so we
	// never emit a half-encoded rune. RFC 3629: continuation bytes
	// have the high bits 10xxxxxx.
	for limit > 0 && (summary[limit]&0xC0) == 0x80 {
		limit--
	}
	return summary[:limit] + truncationSuffix
}

// FormatCompleted builds the parent tool result for a successful run; the
// "[agent: completed]" prefix is a wire-format contract that parsers match,
// the rest is display.
func FormatCompleted(subSid string, summary string, turns int, tokens Tokens) string {
	var sb strings.Builder
	sb.WriteString("[agent: completed] ")
	sb.WriteString(headline(summary))
	sb.WriteString("\n\n")
	sb.WriteString(truncateSummary(summary))
	sb.WriteString("\n\n— sub-sid: ")
	sb.WriteString(shortSid(subSid))
	fmt.Fprintf(&sb, " · turns: %d · tokens: %d", turns, tokens.Prompt+tokens.Completion)
	return sb.String()
}

// FormatContinued keeps FormatCompleted's prefix (parsers match on it) and
// appends resumed-from to the footer; additions go after closed tokens, never
// inside them.
func FormatContinued(subSid, fromSid, summary string, turns int, tokens Tokens) string {
	var sb strings.Builder
	sb.WriteString("[agent: completed] ")
	sb.WriteString(headline(summary))
	sb.WriteString("\n\n")
	sb.WriteString(truncateSummary(summary))
	sb.WriteString("\n\n— sub-sid: ")
	sb.WriteString(shortSid(subSid))
	sb.WriteString(" · resumed-from: ")
	sb.WriteString(shortSid(fromSid))
	fmt.Fprintf(&sb, " · turns: %d · tokens: %d", turns, tokens.Prompt+tokens.Completion)
	return sb.String()
}

// The reason stays inside the prefix bracket so parsers see `[agent: failed
// reason=<X>]` as one matchable token.
func FormatFailed(subSid string, reason string, hint string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "[agent: failed reason=%s]", reason)
	if hint != "" {
		sb.WriteByte(' ')
		sb.WriteString(hint)
	}
	sb.WriteString("\n\n— sub-sid: ")
	sb.WriteString(shortSid(subSid))
	return sb.String()
}

// Prefix contract for run_in_background spawns: the immediate tool result is
// `[agent: background started sub-sid=<full>]` and the terminal notice
// (delivered as a <context> Prepend on a later turn) is `[agent: background
// done sub-sid=<full>]` or `[agent: background failed reason=<X>]`. Background
// failure reuses the `reason=` closed enum of the sync path (canceled /
// timeout / spawn_error / killed). Additions go AFTER the closing bracket —
// never inside it (wire-format discipline, same as `[plan: approved]`).

func FormatBackgroundStarted(subSid string, description string) string {
	var sb strings.Builder
	sb.WriteString("[agent: background started sub-sid=")
	sb.WriteString(subSid)
	sb.WriteString("] ")
	sb.WriteString(description)
	sb.WriteString("\n\n— runner active; final summary will arrive as a <context> note on a later turn (or on resume). Track via /agents.")
	return sb.String()
}

// FormatBackgroundDone uses its own prefix so transcript-side parsers can tell
// a background notice from a blocking tool result.
func FormatBackgroundDone(subSid string, summary string, turns int, tokens Tokens) string {
	var sb strings.Builder
	sb.WriteString("[agent: background done sub-sid=")
	sb.WriteString(subSid)
	sb.WriteString("] ")
	sb.WriteString(headline(summary))
	sb.WriteString("\n\n")
	sb.WriteString(truncateSummary(summary))
	sb.WriteString("\n\n— sub-sid: ")
	sb.WriteString(shortSid(subSid))
	fmt.Fprintf(&sb, " · turns: %d · tokens: %d", turns, tokens.Prompt+tokens.Completion)
	return sb.String()
}

// The "[agent: background done sub-sid=<full>]" prefix is IDENTICAL to a fresh
// background run's so prefix parsers can't tell (and don't need to tell) a
// continuation from a spawn.
func FormatBackgroundContinued(subSid, fromSid, summary string, turns int, tokens Tokens) string {
	var sb strings.Builder
	sb.WriteString("[agent: background done sub-sid=")
	sb.WriteString(subSid)
	sb.WriteString("] ")
	sb.WriteString(headline(summary))
	sb.WriteString("\n\n")
	sb.WriteString(truncateSummary(summary))
	sb.WriteString("\n\n— sub-sid: ")
	sb.WriteString(shortSid(subSid))
	sb.WriteString(" · resumed-from: ")
	sb.WriteString(shortSid(fromSid))
	fmt.Fprintf(&sb, " · turns: %d · tokens: %d", turns, tokens.Prompt+tokens.Completion)
	return sb.String()
}

func FormatBackgroundFailed(subSid string, reason string, hint string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "[agent: background failed reason=%s]", reason)
	if hint != "" {
		sb.WriteByte(' ')
		sb.WriteString(hint)
	}
	sb.WriteString("\n\n— sub-sid: ")
	sb.WriteString(shortSid(subSid))
	return sb.String()
}

// Resume-backfill notices: recoverable summaries reuse the live "background
// done" prefix; runs with no trusted summary get a one-line `lost` status,
// keeping the failed reason enum closed.

func FormatBackgroundResumed(subSid, fromSid, summary string, tokens Tokens) string {
	var sb strings.Builder
	sb.WriteString("[agent: background done sub-sid=")
	sb.WriteString(subSid)
	sb.WriteString("] ")
	sb.WriteString(headline(summary))
	sb.WriteString("\n\n")
	sb.WriteString(truncateSummary(summary))
	sb.WriteString("\n\n— sub-sid: ")
	sb.WriteString(shortSid(subSid))
	if fromSid != "" {
		sb.WriteString(" · resumed-from: ")
		sb.WriteString(shortSid(fromSid))
	}
	fmt.Fprintf(&sb, " · tokens: %d — delivered on session resume", tokens.Prompt+tokens.Completion)
	return sb.String()
}

// PRD D3: these get a status annotation, never a fabricated summary.
func FormatBackgroundLost(subSid string, status Status, description string) string {
	var sb strings.Builder
	sb.WriteString("[agent: background lost sub-sid=")
	sb.WriteString(subSid)
	sb.WriteString("] status=")
	sb.WriteString(string(status))
	if description != "" {
		sb.WriteString(" — ")
		sb.WriteString(description)
	}
	sb.WriteString("\n\n— no summary available (")
	switch status {
	case StatusOrphaned:
		sb.WriteString("owning process died before this run finished")
	default:
		sb.WriteString("transcript missing")
	}
	sb.WriteString("); check /agents or re-spawn the task if still needed.")
	return sb.String()
}
