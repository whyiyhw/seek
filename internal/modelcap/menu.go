package modelcap

// Order is the dropdown order, which surfaces rely on. Credential presence is
// not here: modelcap is kernel, so consumers ask
// opencodeauth.LaneHasCredential.

import "github.com/whyiyhw/seek/internal/pricing"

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

// Exported for callers building rows from a live (refreshed) catalogue instead
// of the compiled baseline.
func MenuRows(rows []pricing.LaneModel, suffix string) []MenuRow {
	out := make([]MenuRow, 0, len(rows))
	for _, m := range rows {
		out = append(out, MenuRow{m.ID, m.ID + " (" + suffix + ")"})
	}
	return out
}

// Keep ids in lockstep with the TUI's knownModelsForProvider and pricing: a
// menu must never offer an id the lane cannot serve.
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
