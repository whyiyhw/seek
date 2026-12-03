package modelcap

// Lane menus: the curated "which model ids does this lane offer" table,
// the inverse of LaneOf. It used to live inline in cmd/seek as
// acpLaneModels (the ACP session/new dropdown's table); c_o4v4h7 needs
// the SAME curation for the web settings panel's model dropdown, and a
// second copy would drift the first time a lane gains a model — so the
// table moved here, where the lane↔model mapping already lives, and
// cmd/seek reads it back.
//
// The two subscription gateways' rows are NOT re-declared: they expand
// pricing.OpenCodeGoModels / pricing.OpenDesignModels, the one menu
// slice the ACP dropdown, the TUI picker and (now) the web panel all
// render. A row this table cannot see does not exist for any surface.
//
// Ordering is deliberate and stable: it is the dropdown order — the
// first-tier lanes in their historical order, then the subscription
// gateways. cmd/seek's ACP dropdown has always appended rows in exactly
// this order, and the web settings panel's model select relies on it.
//
// Credential presence rides along (HasCredential): the same gate the ACP
// dropdown uses to decide which lanes it may offer. It was
// cmd/seek's laneHasCredential; it lives here because "is this lane
// usable at all" is the question every menu consumer asks before
// rendering, and a second copy is what let the two surfaces disagree.

import (
	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/opencodeauth"
	"github.com/whyiyhw/seek/internal/pricing"
)

// MenuRow is one dropdown row: the wire model id plus its short human
// label ("<id> (<lane>)"-shaped for the gateway lanes, a vendor note
// otherwise).
type MenuRow struct{ ID, Label string }

// Menu is one lane's curated dropdown: the lane id (the config provider
// name / --provider value), its display label, and its rows.
type Menu struct {
	Lane  string
	Label string
	Rows  []MenuRow
}

// Menus is every lane with a curated menu, in dropdown order. Treat as
// read-only (package state, not a per-call copy).
func Menus() []Menu { return laneMenus }

// MenuOf resolves one lane's menu (ok=false for a lane with none, e.g.
// the freeform `compatible` adapter).
func MenuOf(lane string) (Menu, bool) {
	for _, m := range laneMenus {
		if m.Lane == lane {
			return m, true
		}
	}
	return Menu{}, false
}

// MenuRows expands a pricing catalogue into dropdown rows with the
// "<id> (<suffix>)" label shape. Exported because a caller holding a
// LIVE (refreshed) OpenCode catalogue needs rows built from it, not from
// the compiled baseline this table carries.
func MenuRows(rows []pricing.LaneModel, suffix string) []MenuRow {
	out := make([]MenuRow, 0, len(rows))
	for _, m := range rows {
		out = append(out, MenuRow{m.ID, m.ID + " (" + suffix + ")"})
	}
	return out
}

// HasCredential reports whether a curated lane has anything to
// authenticate with: a static key for any lane, or — for opencode — a
// stored browser login. Same presence gate as cmd/seek's buildProvider,
// so a lane never appears in a dropdown and then fails on the first
// prompt.
func HasCredential(cfg config.Config, lane string) bool {
	if config.KeyFor(cfg, lane) != "" {
		return true
	}
	if lane == LaneOpenCode {
		if cred, ok := opencodeauth.Load(); ok && cred.Valid() {
			return true
		}
	}
	return false
}

// laneMenus is the table. Keep model ids in lockstep with the TUI
// picker's list (internal/tui commands.go knownModelsForProvider) and
// pricing's constants when either changes — a menu must never offer an
// id the lane cannot serve.
var laneMenus = []Menu{
	{"deepseek", LaneLabel("deepseek"), []MenuRow{
		{"deepseek-flash", "deepseek-flash (V4.1-Flash)"},
	}},
	{"anthropic", LaneLabel("anthropic"), []MenuRow{
		{"claude-sonnet-4-20250514", "claude-sonnet-4 (Anthropic)"},
		{"claude-3-5-sonnet-20241022", "claude-3.5-sonnet (Anthropic)"},
	}},
	{"openai", LaneLabel("openai"), []MenuRow{
		{"gpt-4o", "gpt-4o (OpenAI)"},
		{"gpt-4o-mini", "gpt-4o-mini (OpenAI)"},
	}},
	{"gemini", LaneLabel("gemini"), []MenuRow{
		{"gemini-2.0-flash", "gemini-2.0-flash (Gemini)"},
		{"gemini-1.5-pro", "gemini-1.5-pro (Gemini)"},
	}},
	{"glm", LaneLabel("glm"), []MenuRow{
		{pricing.ModelGLM53, "glm-5.3 (GLM)"},
	}},
	{LaneOpenCode, LaneLabel(LaneOpenCode),
		MenuRows(pricing.OpenCodeGoModels, "OpenCode Go")},
	{LaneOpenDesign, LaneLabel(LaneOpenDesign),
		MenuRows(pricing.OpenDesignModels, "OpenDesign")},
}
