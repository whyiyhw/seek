package tui

import (
	"time"

	"github.com/whyiyhw/seek/internal/pricing"
)

// Kept short: placeholders truncate at narrow terminal widths.
var rotatingTips = []string{
	"💡 type @ to reference a file",
	"💡 type / for slash commands",
	"💡 Esc interrupts a runaway response without losing history",
	"💡 ↑ recalls your previous prompt when the input is empty",
	"💡 Ctrl+R toggles reasoning visibility on assistant messages",
	"💡 Shift+Tab cycles mode: ask → plan → yolo",
}

func (m *Model) refreshPlaceholder() {
	m.input.Placeholder = computePlaceholder(m)
}

// Priority is strict — the first matching condition wins.
func computePlaceholder(m *Model) string {
	if m.opts.Yolo {
		return "⚠ YOLO active — bash and out-of-CWD writes auto-approved"
	}

	now := m.now
	if now.IsZero() {
		now = time.Now()
	}

	if pricing.CurrentTier(now) == pricing.TierOffPeak {
		return "🌙 off-peak — half price · type your prompt or / for commands"
	}

	if m.turns == 0 {
		return "Ask seek anything — Enter sends · / commands · @ files · Ctrl+C quits"
	}

	// Cache extremes after enough turns to be a real signal.
	if m.turns >= 3 {
		u := m.opts.Tracker.Cumulative()
		ratio := u.HitRatio()
		switch {
		case ratio >= 0.80 && u.PromptCacheHitTokens > 0:
			return "🎯 cache hot — runs are cheap · type your prompt"
		case ratio < 0.30 && u.PromptTokens > 1000:
			// Only complain about low hit rate once the prompt is
			// big enough that the cache COULD have helped — short
			// prompts naturally miss (see pitfalls #cache-best-effort).
			return "💡 cache hit ratio is low — see PRD §4.8.1 for prompt-stability tips"
		}
	}

	return rotatingTips[(m.turns-1)%len(rotatingTips)]
}
