// acp_usage.go — the ACP lane's context-window frames (card c_uzlczr, P0-4).
package main

import (
	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/budget"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// Two frames are possible, and the split is deliberate:
//
//   - the PLAIN usage_update — every completed turn. used/size at the top
//     level per the ACP RFD (clients derive remaining + percentage), with
//     seek's own percent/severity under _meta.seek.ctx.
//   - the ALERT usage_update — an extra frame, only on the turn where
//     severity first reaches warn/critical.
//
// last is the level-trigger memory for that crossing; it lives for the life of
// the process (one seek process = one ACP session) and is reset when a
// different conversation is loaded into it.
type acpCtxMeter struct {
	alerts bool   // SEEK_ACP_CTX_ALERT resolved once at lane start
	last   string // severity of the previous turn ("" before the first)
}

// A zero window is the only silent case (the ACP RFD defines no null size, and
// says an agent that cannot give a meaningful window should simply not send
// the update); an unknown model is NOT silent — budget.Limit falls back to
// budget.Default, so a client still gets a usable meter.
func (m *acpCtxMeter) update(sessionID, model string, u deepseek.Usage) []acp.SessionUpdate {
	return m.updateWindow(sessionID, budget.Limit(model), u)
}

// updateWindow is update against an explicit window size (the session's
// effective context budget, acpEffectiveWindow — the model's limit capped by
// the context-length select).
func (m *acpCtxMeter) updateWindow(sessionID string, size int, u deepseek.Usage) []acp.SessionUpdate {
	if size <= 0 {
		return nil
	}
	used := u.PromptTokens + u.CompletionTokens
	percent := int(float64(used) / float64(size) * 100)
	sev := acp.CtxSeverityOK
	frac := float64(used) / float64(size)
	switch {
	case frac >= budget.CriticalFraction:
		sev = acp.CtxSeverityCritical
	case frac >= budget.WarnFraction:
		sev = acp.CtxSeverityWarn
	}
	out := []acp.SessionUpdate{acp.UsageUpdate(sessionID, used, size, percent, sev, false)}
	if m.alerts && sev != acp.CtxSeverityOK && sev != m.last {
		out = append(out, acp.UsageUpdate(sessionID, used, size, percent, sev, true))
	}
	m.last = sev
	return out
}

// reset forgets the crossing memory — called when session/load swaps a
// different conversation into the process (and after an auto-compact
// replaces the history, acp_compact.go), so the resumed session's first
// over-threshold turn fires its own alert instead of being compared
// against a stranger's severity.
func (m *acpCtxMeter) reset() { m.last = "" }
