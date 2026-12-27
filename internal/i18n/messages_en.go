package i18n

// Keys are namespaced "<surface>.<element>".
var messagesEn = map[string]string{
	// view.go — pre-sizing hint, provider banner, streaming label,
	// queue hint.
	"view.starting":        "starting…",
	"view.provider_banner": "⚠ Provider: %s — cache stats disabled",
	"view.thinking":        "thinking…",
	"view.thinking_s":      "thinking… %ds",
	"view.thinking_ms":     "thinking… %dm%ds",
	"view.queue.steering":  "↪ steering: ",
	"view.queue.queued":    "↰ queued: ",
	// Mid-turn injection (pkg/agent.QueueUserMessage): the text is
	// already in the agent's boundary queue, not waiting for the round
	// to end. Distinct word so the user can tell the two apart.
	"view.queue.injected": "⤵ inserted at next boundary: ",

	// update_agent.go — planned stop notices after the turn footer.
	"view.budget.token":     "  ■ token budget reached — session paused (raise --max-total-tokens to continue)",
	"view.budget.wallclock": "  ■ wall-clock limit reached — session paused (raise --max-wall-clock to continue)",
	"view.budget.maxturns":  "  ■ turn limit reached — session paused (raise --max-turns to continue)",

	// view.go — popup menu footer hints.
	"menu.hint.simple": "  ↑/↓ navigate · Enter accept · Esc cancel",
	"menu.hint.toggle": "  ↑/↓ navigate · Space toggle · Enter confirm · Esc cancel",

	// commands.go — dispatch fallback for an unmatched /command.
	"cmd.unknown": "unknown command %s — try /help",

	// /lang feedback.
	"lang.status":         "Language: %s (view text). Switch with /lang <en|zh>; SEEK_LANG overrides per-launch.",
	"lang.switched":       "Language switched to %s. Already-rendered lines keep their original language.",
	"lang.unsupported":    "Unsupported language %q — supported: en, zh.",
	"lang.persist_failed": "warning: could not persist language to ~/.seek/config.json: %v",
}
