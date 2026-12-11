package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/whyiyhw/seek/internal/budget"
	"github.com/whyiyhw/seek/internal/pricing"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// StatusSnapshot is the pure-data view of everything the status bar
// renders. Extracted into a struct so the formatter is testable without
// a live bubbletea program.
type StatusSnapshot struct {
	Model string
	// Effort mirrors the session's /effort selection: "" | "high" |
	// "max". An empty string suppresses the badge so the default
	// (off) is silent — only the explicit escalations show up.
	Effort string
	Yolo   bool
	Plan   bool
	// PlanSubstate is "analyze" / "execute" / "" — only meaningful
	// when Plan=true. Empty substate renders the original "PLAN"
	// badge (back-compat with sessions / callers that pre-date the
	// substate split). See PRD docs/prd/archive/feature-plan-mode.md §2.6.
	PlanSubstate string
	// PlanStepsTotal and PlanStepsDone drive the "N/M" counter on
	// the PLAN:EXEC badge. Zero values suppress the counter — the
	// badge falls back to the bare label until the `plan` tool has
	// produced any state. PlanStepsDone counts both completed and
	// skipped steps (both flavours of "no more work here").
	PlanStepsTotal int
	PlanStepsDone  int
	Tier           pricing.Tier
	NextTier       pricing.Tier
	NextAt         time.Time
	Usage          deepseek.Usage // cumulative
	Streaming      bool           // "thinking" indicator state
	Now            time.Time      // for "until next tier" countdown
	Width          int            // for right-padding

	// StreamElapsed and StreamDeltaBytes drive the live "Ns · ↓~Xtok"
	// counter. Both are zero when Streaming is false or the stream just
	// started (< 1 s elapsed).
	StreamElapsed    time.Duration
	StreamDeltaBytes int

	// LastUsage is the most recent completed turn's usage. Used by
	// formatBudget so the context-window indicator shows the size of the
	// CURRENT context (last turn's prompt tokens), not the cumulative sum
	// of all turns' prompt tokens which grows quadratically and is
	// meaningless as a context-limit signal.
	LastUsage deepseek.Usage

	// AutoCompactAt is the configured auto-compact trigger in tokens for
	// the live model (0 = off). When non-zero it REPLACES the compiled
	// warn/critical fractions as the escalation point: the bar should go
	// red where compaction actually happens, not at a fixed 75% that may
	// sit far above (or below) the user's own trigger.
	AutoCompactAt int

	// CumulativeCost is the session's total dollar cost, with each
	// turn priced at the (model, tier) that were active when it ran.
	// The status bar reads this directly rather than recomputing via
	// pricing.Cost(s.Model, s.Tier, s.Usage) — that derivation broke
	// when the user switched models mid-session because the cumulative
	// usage would silently re-price at the new model's rate. See
	// internal/cache.Tracker.CumulativeCost.
	CumulativeCost float64

	// UpgradeAvailable is the tag of a newer release (e.g. "v0.2.0") found
	// by the startup probe. Empty when up-to-date or the probe was
	// skipped — in which case no segment is rendered.
	UpgradeAvailable string

	// SubagentsActive is the count of in-flight subagents at render
	// time (v5 柱 G; PRD docs/prd/archive/feature-subagent.md §4.3).
	// Zero suppresses the badge so idle sessions show nothing —
	// the indicator's job is to remind the user "something is
	// happening in the background", and zero count means nothing
	// is happening.
	SubagentsActive int

	// SubagentsDone is the count of background subagents that
	// reached a terminal state whose completion notice is still
	// waiting in the Manager's inbox (feature-orchestration PRD
	// §4.1 D2 / M-O1.2 TUI half). This is the badge's visible
	// state migration: "agents N" (在跑) → "bg done M" (已完成,
	// awaiting ingest) → nothing once the Notifier drains the
	// inbox at the next Prompt. Zero suppresses the badge — same
	// absence-communicates rule as SubagentsActive.
	SubagentsDone int

	// CronsRegistered is the count of registered cron jobs at
	// render time (v5 柱 H; PRD docs/prd/archive/feature-routines.md
	// §4.3). Zero suppresses the badge — registering a job is
	// a one-time action; the indicator's job is to remind the
	// user "I have N background routines configured" when the
	// list is non-trivial. Mirrors the SubagentsActive pattern
	// but counts REGISTERED (durable state) rather than ACTIVE
	// (transient state) — cron jobs aren't "running right now"
	// from the TUI's vantage point; they fire async via tick.
	CronsRegistered int

	// GoalActive + GoalTurns/GoalMaxTurns drive the "goal N/M" badge while a
	// /goal loop is running (M-goal.2). Suppressed when no goal is active.
	GoalActive   bool
	GoalTurns    int
	GoalMaxTurns int
}

// statusSegment is one rendered status-bar chunk plus its drop priority.
// Lower prio = more important; prioPin (0) is never dropped. Under width
// pressure RenderStatusBar sheds the highest-prio (least important)
// segments first, so the bar stays single-line in a narrow pane (tmux
// split, side-by-side editor terminal) instead of wrapping or clipping
// mid-badge.
type statusSegment struct {
	text string
	prio int
}

const (
	prioPin  = 0 // model identity, mode/safety badge, active stream, critical ctx
	prioHigh = 1 // active goal, ctx warning
	prioMed  = 2 // cost, cache, active subagents
	prioLow  = 3 // wordmark, tier, effort, upgrade, crons, normal ctx
)

// cacheOkRatio is the hit-ratio floor for the cache segment's green
// tint. Green means "the prefix cache is healthy"; below the floor the
// number stays uncoloured rather than alarming — early-session ratios
// are legitimately low (a fresh session's first turn is ~0% and climbs
// as the prefix warms), so a warning tint would fire on every start.
const cacheOkRatio = 0.80

// cacheTinted decides the cache segment's colour: green only at or
// above the health floor. HitRatio is a 0..1 fraction and 0 when no
// cache-accounted tokens exist, so a fresh session stays uncoloured.
func cacheTinted(u deepseek.Usage) bool { return u.HitRatio() >= cacheOkRatio }

// RenderStatusBar produces a single line styled with lipgloss. Width=0
// returns the raw text with every segment (useful for tests).
func RenderStatusBar(s StatusSnapshot) string {
	left := leftSegments(s)
	right := rightSegments(s)

	if s.Width <= 0 {
		return joinSegments(left) + "  •  " + joinSegments(right)
	}

	left, right = foldStatusBar(left, right, s.Width)

	// The bar renders to width-widthSafety, not width: lipgloss and the
	// terminal disagree by up to ~2 cols on ambiguous-width glyphs the
	// bar contains (○, ●, · — see foldStatusBar's note), and a bar whose
	// TERMINAL-measured width exceeds the frame width soft-wraps,
	// desyncing bubbletea's line accounting and ghost-duplicating the
	// frame top. A 2-col unpainted sliver at the right edge is the
	// price of never wrapping; MaxWidth is the truncation backstop for
	// the pinned-only pathological case.
	const widthSafety = 2
	budget := max(s.Width-widthSafety, 1)
	leftText := joinSegments(left)
	rightText := joinSegments(right)
	gap := budget - lipgloss.Width(leftText) - lipgloss.Width(rightText)
	gap = max(gap, 1)
	full := leftText + strings.Repeat(" ", gap) + rightText
	return styleStatusBar.MaxWidth(budget).Render(full)
}

// joinSegments renders segments into the "  "-separated text the bar
// lays out at one end.
func joinSegments(segs []statusSegment) string {
	parts := make([]string, len(segs))
	for i, seg := range segs {
		parts[i] = seg.text
	}
	return strings.Join(parts, "  ")
}

// foldStatusBar drops least-important segments until both sides plus a
// minimum gap fit within width. prioPin segments are never dropped, so a
// pathologically narrow pane still shows identity + mode + stream state
// (overflowing if it must) rather than silently hiding a YOLO/PLAN
// badge. Ties drop the right side (metrics) before the left, and later
// segments before earlier ones, keeping the most important context
// anchored at each end.
//
// The fits() check reserves a 2-col SAFETY MARGIN on top of minGap:
// lipgloss and the terminal can disagree by 1–2 cols on ambiguous-width
// glyphs. The worst offenders (☀️ U+2600+VS16, ⤴ U+2934, ⏰/🎯/🌙) have
// been removed from the bar entirely — segments are ASCII-labelled now —
// but ○ U+25CB / ● U+25CF / · U+00B7 remain (spinner, separators) and
// are ambiguous-width on CJK-locale terminals, so the margin stays as
// defense in depth for those and for any glyph a future segment adds. A bar
// that "just fits" by lipgloss's count soft-wraps on the real terminal,
// desyncing bubbletea's frame line-count: the next repaint's cursor-up
// comes up short and the previous frame's top block ghosts into
// scrollback (observed as the welcome banner duplicating after a /model
// switch — the longer vision-exp model id pushed the bar into exactly
// this boundary band). Dropping one more low-prio segment near the
// boundary is invisible; wrapping the bar is not.
func foldStatusBar(left, right []statusSegment, width int) ([]statusSegment, []statusSegment) {
	const minGap = 2
	const widthSafety = 2
	fits := func() bool {
		return lipgloss.Width(joinSegments(left))+minGap+lipgloss.Width(joinSegments(right)) <= width-widthSafety
	}
	for !fits() {
		side, idx, prio := -1, -1, prioPin
		for i, r := range slices.Backward(right) {
			if r.prio > prio {
				side, idx, prio = 1, i, r.prio
			}
		}
		for i, l := range slices.Backward(left) {
			if l.prio > prio {
				side, idx, prio = 0, i, l.prio
			}
		}
		if idx < 0 {
			break // only pinned segments remain — nothing left to shed
		}
		if side == 1 {
			right = append(right[:idx], right[idx+1:]...)
		} else {
			left = append(left[:idx], left[idx+1:]...)
		}
	}
	return left, right
}

func leftSegments(s StatusSnapshot) []statusSegment {
	out := []statusSegment{
		// Wordmark: a quiet identity anchor — decorative, so it folds
		// first. The model id below is the identity that matters (it
		// decides cost and capability) and is pinned.
		{styleMuted.Render("seek"), prioLow},
		{s.Model, prioPin},
	}
	if s.Yolo {
		out = append(out, statusSegment{lipgloss.NewStyle().Foreground(colourBannerFg).Background(colourToolErr).Bold(true).Padding(0, 1).Render("YOLO"), prioPin})
	} else if s.Plan {
		// Substate decides the badge text + background:
		//   ""        → "PLAN" (legacy / no-substate callers)
		//   "analyze" → "PLAN:ANALYZE" green — read-only exploration
		//   "execute" → "PLAN:EXEC"    orange — writes unlocked; user
		//                                       should be visually
		//                                       warned the permission
		//                                       gate is now Ask not Plan
		label := "PLAN"
		bg := colourOk
		switch s.PlanSubstate {
		case "analyze":
			label = "PLAN:ANALYZE"
		case "execute":
			label = "PLAN:EXEC"
			bg = colourTool
		}
		if s.PlanStepsTotal > 0 {
			label = fmt.Sprintf("%s %d/%d", label, s.PlanStepsDone, s.PlanStepsTotal)
		}
		out = append(out, statusSegment{lipgloss.NewStyle().Foreground(colourBannerFg).Background(bg).Bold(true).Padding(0, 1).Render(label), prioPin})
	}
	// /goal badge: "goal N/M" while a goal loop is running (M-goal.2).
	// Text-only (no 🎯): the badge's tinted background already carries
	// the signal, and emoji in the bar are width-oracle hazards (see
	// foldStatusBar's note) — the bar must contain only glyphs lipgloss
	// and the terminal measure identically.
	if s.GoalActive {
		label := "goal"
		if s.GoalMaxTurns > 0 {
			label = fmt.Sprintf("goal %d/%d", s.GoalTurns, s.GoalMaxTurns)
		}
		out = append(out, statusSegment{lipgloss.NewStyle().Foreground(colourBannerFg).Background(colourTool).Bold(true).Padding(0, 1).Render(label), prioHigh})
	}
	// Effort badge: "high" is muted (the user opted in but it's the
	// cheaper of the two escalations); "max" is tinted to make the
	// cost premium visible at a glance, mirroring how a /compact
	// warning escalates on the right side.
	switch s.Effort {
	case "low":
		// Reachable only via `seek --effort low` (the TUI picker stays
		// off|high|max): the cheapest reasoning rung, which batch callers
		// pin. Muted like "high" — it is the CHEAP end, so it must not
		// read as a cost warning.
		out = append(out, statusSegment{styleMuted.Render("effort:low"), prioLow})
	case "high":
		out = append(out, statusSegment{styleMuted.Render("effort:high"), prioLow})
	case "max":
		out = append(out, statusSegment{lipgloss.NewStyle().Foreground(colourTool).Bold(true).Render("effort:max"), prioLow})
	}
	// Activity: rendered only while it is true. Idle is the resting
	// state — "nothing is happening" is communicated by the segment's
	// absence; the ● appearing IS the signal. (The always-on "○ idle"
	// spent 8 columns restating the default.)
	if s.Streaming {
		out = append(out, statusSegment{styleMuted.Render(streamingStatusLabel(s)), prioPin})
	}
	if s.UpgradeAvailable != "" {
		// "new", not "↑": U+2191 is East-Asian-ambiguous — the same
		// width-oracle class as the ⤴ this bar already retired.
		out = append(out, statusSegment{lipgloss.NewStyle().Foreground(colourOk).Render("new " + s.UpgradeAvailable), prioLow})
	}
	return out
}

// streamingStatusLabel builds the "● Ns · ↓~Xtok" live indicator.
// Falls back to "● streaming" in the first second or before any
// completion bytes have arrived (e.g. waiting for first content token).
func streamingStatusLabel(s StatusSnapshot) string {
	if s.StreamElapsed < time.Second {
		return "● streaming"
	}
	el := formatStreamElapsed(s.StreamElapsed)
	if s.StreamDeltaBytes == 0 {
		return "● " + el
	}
	return fmt.Sprintf("● %s · ↓~%s", el, formatTokenEst(s.StreamDeltaBytes))
}

func formatStreamElapsed(d time.Duration) string {
	s := int(d.Seconds())
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	return fmt.Sprintf("%dm%ds", s/60, s%60)
}

// formatTokenEst converts a byte count to a readable token estimate.
// Approximation: 1 token ≈ 4 UTF-8 bytes for typical code/prose.
func formatTokenEst(bytes int) string {
	tok := bytes / 4
	if tok < 1000 {
		return fmt.Sprintf("%dtok", tok)
	}
	return fmt.Sprintf("%.1fktok", float64(tok)/1000)
}

func rightSegments(s StatusSnapshot) []statusSegment {
	// No turn/tool counters here: they are retrospective session stats,
	// not instrumentation ("what do I do about it now?"). They live in
	// /diagnose and the exit summary; the bar keeps only metrics the
	// user acts on.
	var out []statusSegment

	cache := fmt.Sprintf("cache %s", deepseek.FormatHitRatio(s.Usage))
	if cacheTinted(s.Usage) {
		cache = lipgloss.NewStyle().Foreground(colourOk).Render(cache)
	}
	out = append(out, statusSegment{cache, prioMed})

	out = append(out, statusSegment{"cost " + pricing.FormatCost(s.CumulativeCost), prioMed})

	out = append(out, statusSegment{formatBudget(s), ctxPrio(s)})
	out = append(out, statusSegment{formatTier(s), prioLow})

	// Subagent badge: only shown while at least one subagent is
	// active. Tinted ok-colour to signal "background work is
	// progressing" rather than alarm — the badge is informational,
	// not a warning. Label-first "agents N" (no ⤴ glyph): U+2934 is
	// East-Asian-ambiguous and gets emoji presentation in many fonts,
	// so lipgloss and the terminal disagree on its width — exactly the
	// soft-wrap class foldStatusBar's safety margin exists to absorb.
	// Plain ASCII removes the hazard instead of budgeting for it.
	if s.SubagentsActive > 0 {
		badge := fmt.Sprintf("agents %d", s.SubagentsActive)
		out = append(out, statusSegment{lipgloss.NewStyle().Foreground(colourOk).Render(badge), prioMed})
	}
	// Background-done badge: a background subagent finished but its
	// notice hasn't been ingested yet — "bg done M" appears the
	// moment the wake fires and disappears at the next Prompt (the
	// Notifier drains the inbox). Amber rather than the agents
	// badge's ok-green: this state asks for an action ("send any
	// message to ingest"), which is informational-attention, not
	// background-work-progressing. Label-first ASCII, same width-
	// oracle rule as the agents badge.
	if s.SubagentsDone > 0 {
		badge := fmt.Sprintf("bg done %d", s.SubagentsDone)
		out = append(out, statusSegment{lipgloss.NewStyle().Foreground(colourTool).Render(badge), prioMed})
	}
	// Cron badge: shown while at least one cron job is
	// registered. Counts REGISTERED jobs not active runs — the
	// signal is "I have N routines configured" so the user
	// remembers what's running unattended. Label-first "cron N",
	// same ASCII-only rule as the agent badge. Same muted
	// ok-colour as the agent badge.
	if s.CronsRegistered > 0 {
		badge := fmt.Sprintf("cron %d", s.CronsRegistered)
		out = append(out, statusSegment{lipgloss.NewStyle().Foreground(colourOk).Render(badge), prioLow})
	}
	return out
}

// ctxPrio escalates the context-window segment's keep-priority with
// severity: a critical "/compact soon" warning is pinned (never folded
// away), a warn-level nudge stays high, and steady-state ctx% is low —
// the first metric to go when space is tight, since the colour tint
// already carries any urgency.
func ctxPrio(s StatusSnapshot) int {
	used := s.LastUsage.PromptTokens + s.LastUsage.CompletionTokens
	switch budget.ClassifyAt(s.Model, used, s.AutoCompactAt) {
	case budget.SeverityCritical:
		return prioPin
	case budget.SeverityWarn:
		return prioHigh
	default:
		return prioLow
	}
}

// formatBudget renders the context-window utilisation. Stays muted in
// the safe zone; tints amber above the warn point; tints red above the
// critical point with a `/compact` nudge.
//
// The critical point is the configured auto-compact trigger when one is
// set (s.AutoCompactAt), otherwise budget.CriticalFraction (75%). In
// the auto-compact case the nudge is redundant — the turn-end will
// compact by itself — so the label says "auto-compact" instead of
// telling the user to type a command that is already queued.
func formatBudget(s StatusSnapshot) string {
	// Use the last turn's prompt tokens, not the cumulative sum.
	// Cumulative grows quadratically (each turn re-sends the full history)
	// and hits 1M+ in ~55 turns even when the actual context is only 20k.
	used := s.LastUsage.PromptTokens + s.LastUsage.CompletionTokens
	frac := budget.Fraction(s.Model, used)
	pct := int(frac * 100)
	// Pure-percent label: the percentage is the only actionable signal
	// (colour tints + the /compact nudge cover urgency), and the
	// model's context limit is a static value that doesn't change
	// turn-to-turn. The raw token counts were noise in the steady
	// state.
	label := fmt.Sprintf("ctx %d%%", pct)

	switch budget.ClassifyAt(s.Model, used, s.AutoCompactAt) {
	// "!" not "⚠": U+26A0 is East-Asian-ambiguous and often gets emoji
	// presentation — a width-oracle hazard in the bar (foldStatusBar's
	// note). The colour tint + bold carry the urgency; the glyph only
	// needs to mark "attention", which ASCII does at a deterministic
	// one cell.
	case budget.SeverityCritical:
		nudge := " — /compact soon"
		if s.AutoCompactAt > 0 {
			nudge = " — auto-compact"
		}
		return lipgloss.NewStyle().Foreground(colourToolErr).Bold(true).Render("! " + label + nudge)
	case budget.SeverityWarn:
		return lipgloss.NewStyle().Foreground(colourTool).Render("! " + label)
	default:
		return styleMuted.Render(label)
	}
}

// formatTier renders the pricing-tier segment. Text-only: the old
// ☀️/🌙 glyphs were the bar's worst width-oracle offenders (☀️ =
// U+2600+VS16 measures 1, renders 2 on most terminals — the direct
// cause of the soft-wrap/banner-ghost pitfall). The off-peak badge's
// tinted background and the plain countdown text carry the same
// information at a deterministic width.
func formatTier(s StatusSnapshot) string {
	label := pricing.TierLabel(s.Tier)
	if s.Tier == pricing.TierOffPeak {
		return styleStatusOffPeak.Render(label)
	}
	// Standard tier: show countdown to off-peak. Parentheses, not a
	// "·"-chain or "→" — the arrow is U+2192, East-Asian-ambiguous,
	// and "peak (off-peak in 35m)" reads as one fact (when it flips)
	// rather than two stapled together.
	dur := untilTransition(s.NextAt, s.Now)
	if dur <= 0 {
		return label
	}
	return fmt.Sprintf("%s (off-peak in %s)", label, formatDuration(dur))
}

func untilTransition(when, now time.Time) time.Duration {
	if when.IsZero() || now.IsZero() {
		return 0
	}
	return when.Sub(now)
}

// formatDuration renders a Duration like "2h17m". Resolution is minutes
// — the off-peak boundary is minute-granular and second-level updates
// just churn the status bar.
func formatDuration(d time.Duration) string {
	if d <= 0 {
		return "now"
	}
	if d < time.Minute {
		return "<1m"
	}
	mins := int(d.Minutes())
	h := mins / 60
	m := mins % 60
	if h == 0 {
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%dh%dm", h, m)
}
