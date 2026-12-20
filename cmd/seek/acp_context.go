package main

// acp_context.go — the context-length select on the ACP lane.
//
// DeepSeek V4.1 Flash's 1M window is not free: quality and cost are best
// at High effort with the working context capped near 300K (the 1214
// finding). The TUI never had a knob for it; on ACP this file adds one:
// a `configOptions` select (id "context", category "context") that caps
// THIS session's effective context window. Paseo's plugin ACP adapter
// serves any non-model / non-thought_level / non-mode select as a
// composer control (settings), so this option shows up next to the
// thinking picker.
//
// What a cap changes:
//   - the auto-compact trigger (turn-end maybeAutoCompact + mid-turn
//     MidTurnCompact) is clamped to the cap: min(configured, cap). A
//     session whose auto-compact is disabled stays uncompacted — the
//     meter still reports against the cap;
//   - the usage_update meter (size / percent / severity) is measured
//     against the effective window = min(budget.Limit(model), cap).
//
// What it never changes: the request itself. DeepSeek's API has no
// context-length parameter, so the cap is a client-side budget — messages,
// system prompt, tool schemas and params stay byte-identical to the
// uncapped session (prefix cache intact).
//
// Values are presets (ACP's select is an enumeration):
//
//	default — the model's own window (budget.Limit)
//	300k    — 300 000 tokens (the High + 300K optimum)
//
// Per session, persisted in the transcript header as context_budget (the
// select id; additive like Effort, schema stays 3). "" on disk is a
// transcript written before the select existed: it loads at the process
// default (SEEK_ACP_CONTEXT, else "default") — the same rule Effort
// follows. "default" is written explicitly so "the user picked the model
// window" survives a process whose env default is 300k.

import (
	"fmt"
	"os"
	"strings"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/budget"
)

// acpContextConfigID is the configId of the context-length select.
const acpContextConfigID = "context"

// acpContextEnvVar sets the ACP lane's starting context budget for every
// session (flags never reach this lane — flag.Parse stops at "acp").
const acpContextEnvVar = "SEEK_ACP_CONTEXT"

// acpContextDefault is the select id for "the model's own window".
const acpContextDefault = "default"

// acpContextChoice is one select row: the wire value, the token cap it
// stands for (0 = uncapped / model window), label and help text.
type acpContextChoice struct {
	value string
	limit int
	name  string
	desc  string
}

var acpContextChoices = []acpContextChoice{
	{acpContextDefault, 0, "Default (model window)", "The model's own context window; auto-compact as configured."},
	{"300k", 300_000, "300K", "Cap the context at 300K tokens: the meter and auto-compact run against 300K."},
}

// acpContextFromValue maps a select id to its token cap (0 = model window).
func acpContextFromValue(v string) (int, bool) {
	for _, c := range acpContextChoices {
		if c.value == v {
			return c.limit, true
		}
	}
	return 0, false
}

// acpContextValueForLimit maps a token cap back to its select id.
func acpContextValueForLimit(limit int) (string, bool) {
	for _, c := range acpContextChoices {
		if c.limit == limit {
			return c.value, true
		}
	}
	return "", false
}

// acpContextFromEnv reads SEEK_ACP_CONTEXT. ok=false when unset/blank; an
// unknown value is reported on stderr and ignored (the lane keeps its
// default) — same posture as acpEffortFromEnv.
func acpContextFromEnv(getenv func(string) string) (string, bool) {
	raw := strings.ToLower(strings.TrimSpace(getenv(acpContextEnvVar)))
	if raw == "" {
		return "", false
	}
	switch raw {
	case "default", "off", "none", "0":
		return acpContextDefault, true
	case "300k", "300000":
		return "300k", true
	}
	fmt.Fprintf(os.Stderr, "acp: ignoring %s=%q — want default|300k\n", acpContextEnvVar, raw)
	return "", false
}

// acpContextDefaultFromEnv is the process starting value for the select:
// SEEK_ACP_CONTEXT when it parses, else "default".
func acpContextDefaultFromEnv(getenv func(string) string) string {
	if v, ok := acpContextFromEnv(getenv); ok {
		return v
	}
	return acpContextDefault
}

// acpSessionContextValue is st's context select value, normalized: an
// empty or unknown value reads as "default" (the model window).
func acpSessionContextValue(st *acpSession) string {
	if st != nil && st.context != "" {
		if _, ok := acpContextFromValue(st.context); ok {
			return st.context
		}
	}
	return acpContextDefault
}

// acpContextOption builds the context-length select for one session's
// current value. ok=false when the value is not one the select lists.
func acpContextOption(value string) (acp.ConfigOption, bool) {
	if _, ok := acpContextFromValue(value); !ok {
		return acp.ConfigOption{}, false
	}
	opts := make([]acp.ConfigSelectOption, len(acpContextChoices))
	for i, c := range acpContextChoices {
		opts[i] = acp.ConfigSelectOption{Value: c.value, Name: c.name, Description: c.desc}
	}
	return acp.ConfigOption{
		ID:           acpContextConfigID,
		Name:         "Context length",
		Category:     "context",
		Description:  "Context budget for this session (meter + auto-compact). The request itself is unchanged.",
		Type:         "select",
		CurrentValue: value,
		Options:      opts,
	}, true
}

// contextOptionFor is the context select for st. Served on every lane —
// the budget is a client-side number, not a wire capability of the model.
func (b *acpBackend) contextOptionFor(st *acpSession) (acp.ConfigOption, bool) {
	return acpContextOption(acpSessionContextValue(st))
}

// contextDefaultValue is the process starting value (always a valid id).
func (b *acpBackend) contextDefaultValue() string {
	if _, ok := acpContextFromValue(b.contextDefault); ok {
		return b.contextDefault
	}
	return acpContextDefault
}

// acpEffectiveWindow is the context window a session is measured against:
// the model's limit, capped by the session's context select when smaller.
func acpEffectiveWindow(st *acpSession, model string) int {
	lim := budget.Limit(model)
	if capLimit, ok := acpContextFromValue(acpSessionContextValue(st)); ok && capLimit > 0 && (lim <= 0 || capLimit < lim) {
		return capLimit
	}
	return lim
}

// acpAutoCompactAtFor is the auto-compact trigger resolver for one
// session: the configured trigger (b.autoCompactAt) clamped to the
// session's context cap and the model's window. nil when compaction is
// not configured at all (test literals).
func (b *acpBackend) acpAutoCompactAtFor(st *acpSession) func(model string) int {
	base := b.autoCompactAt
	if base == nil {
		return nil
	}
	capLimit, _ := acpContextFromValue(acpSessionContextValue(st))
	if capLimit <= 0 {
		return base
	}
	return func(model string) int {
		at := base(model)
		if at <= 0 {
			return 0
		}
		window := capLimit
		if lim := budget.Limit(model); lim > 0 && lim < window {
			window = lim
		}
		if at > window {
			return window
		}
		return at
	}
}

// loadedContextValue normalizes a transcript header's context_budget on
// session/load: a valid select id wins; "" (every transcript written
// before this select existed) or an unknown value loads at the process
// default (SEEK_ACP_CONTEXT else "default") — never as an error and never
// as a silent "default" when the host pinned 300k.
func (b *acpBackend) loadedContextValue(raw string) string {
	if _, ok := acpContextFromValue(raw); ok {
		return raw
	}
	return b.contextDefaultValue()
}

// currentSession is the installed session entry (nil before the first
// session/new in tests / --no-save literals). mu-guarded: the turn
// goroutine reads it while the read loop may insert sessions.
func (b *acpBackend) currentSession() *acpSession {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.installed != nil {
		return b.installed
	}
	if b.sessions != nil {
		return b.sessions[b.sessionID]
	}
	return nil
}

// setContext applies a context-length pick to st (between turns — the
// transport rejects set_config_option while any prompt is in flight). The
// installed session's mid-turn compaction is re-armed with the new cap; a
// backgrounded session's cap is armed by activate at its next turn.
func (b *acpBackend) setContext(st *acpSession, installed bool, value string) (acp.SetConfigOptionResult, error) {
	if _, ok := acpContextFromValue(value); !ok {
		return acp.SetConfigOptionResult{}, fmt.Errorf("unknown context value %q (want default|300k)", value)
	}
	st.context = value
	if st.sess != nil {
		st.sess.ContextBudget = value
	}
	if installed {
		if b.sess != nil {
			b.mu.Lock()
			b.sess.ContextBudget = value
			b.mu.Unlock()
		}
		b.armMidTurnCompact()
	}
	fmt.Fprintf(os.Stderr, "acp: context length set session=%s value=%s\n", st.id, value)
	return acp.SetConfigOptionResult{ConfigOptions: b.menuFor(st)}, nil
}
