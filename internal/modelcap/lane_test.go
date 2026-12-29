package modelcap

import (
	"testing"

	"github.com/whyiyhw/seek/internal/pricing"
)

func TestLaneOf(t *testing.T) {
	cases := []struct {
		model    string
		wantLane string
		wantLbl  string
	}{
		// The two-lane sample pair (acceptance ③): same family, two ids.
		{"deepseek-flash", "deepseek", "DeepSeek 直连"},
		{"deepseek-v4.1-flash", "opencode", "OpenCode 网关"},
		// Go pool membership, not prefix, decides the pool rows: kimi/longcat
		// have no vendor prefix of their own yet are Go-gateway ids.
		{"kimi-k3", "opencode", "OpenCode 网关"},
		{"beam-contributor", "opencode", "OpenCode 网关"},
		{"kimi-k3.2-flash", "opencode", "OpenCode 网关"},         // shared by Go + OpenDesign → older claim
		{"kimi-k3.2-flash-eco", "opendesign", "OpenDesign 网关"}, // OpenDesign-only row
		// Shared first-tier ids win over pool membership (the pricing
		// tie-break, directLaneIDs).
		{"glm-5.3", "glm", "GLM"},
		{"deepseek-v4-pro", "deepseek", "DeepSeek 直连"},
		// Curated second-tier defaults by prefix.
		{"claude-sonnet-4-20250514", "anthropic", "Anthropic"},
		{"gpt-4o", "openai", "OpenAI"},
		{"gemini-2.0-flash", "gemini", "Gemini"},
		{"glm-5.3-flash", "opencode", "OpenCode 网关"}, // pool row, not the shared id
		// Unknowns and degenerate input: no lane, no label — the caller hides.
		{"", "", ""},
		{"mystery-model", "", ""},
		{"deepseek-", "", ""}, // prefix alone (no tail) must not match
	}
	for _, c := range cases {
		lane, label := LaneOf(c.model)
		if lane != c.wantLane || label != c.wantLbl {
			t.Errorf("LaneOf(%q) = %q, %q; want %q, %q", c.model, lane, label, c.wantLane, c.wantLbl)
		}
	}
}

func TestLaneOf_PoolCoversMenu(t *testing.T) {
	for _, row := range pricing.OpenCodeGoModels {
		lane, label := LaneOf(row.ID)
		if sharedFirstTier[row.ID] != "" {
			continue // shared ids resolve to their first-tier lane
		}
		if lane != "opencode" || label != "OpenCode 网关" {
			t.Errorf("pool row %q resolves to %q/%q, want opencode — the menu and LaneOf drifted", row.ID, lane, label)
		}
	}
}

func TestLaneOf_OpenDesignCoversMenu(t *testing.T) {
	goRows := make(map[string]bool, len(pricing.OpenCodeGoModels))
	for _, row := range pricing.OpenCodeGoModels {
		goRows[row.ID] = true
	}
	exclusive := 0
	for _, row := range pricing.OpenDesignModels {
		lane, label := LaneOf(row.ID)
		switch {
		case sharedFirstTier[row.ID] != "":
			continue // first-tier lane wins over both pools
		case goRows[row.ID]:
			if lane != "opencode" {
				t.Errorf("%s: shared with the Go lane, resolves to %q; the documented tie-break says opencode", row.ID, lane)
			}
		default:
			exclusive++
			if lane != "opendesign" || label != "OpenDesign 网关" {
				t.Errorf("opendesign-only row %q resolves to %q/%q, want opendesign — the menu and LaneOf drifted", row.ID, lane, label)
			}
		}
	}
	if exclusive == 0 {
		t.Error("no OpenDesign-exclusive ids — openDesignIDs is doing nothing; re-check the menus")
	}
}

func TestServes(t *testing.T) {
	cases := []struct {
		lane, model string
		want        bool
	}{
		{LaneOpenDesign, "deepseek-v4.1-flash-eco", true}, // OpenDesign-exclusive
		{LaneOpenCode, "deepseek-v4.1-flash-eco", false},
		{LaneOpenDesign, pricing.ModelOpenDesignV41Flash, true}, // shared default
		{LaneOpenCode, pricing.ModelOpenDesignV41Flash, true},   // …served by the Go lane too
		{LaneOpenDesign, "kimi-k3", true},                       // shared since 2026-12-28
		{LaneOpenCode, "kimi-k3", true},
		{LaneOpenDesign, "longcat-2.5", false}, // Go-only id
		{LaneOpenCode, "longcat-2.5", true},
		{LaneOpenDesign, "deepseek-flash", false}, // first-tier id
		{LaneOpenCode, "deepseek-flash", false},
		{"deepseek", "deepseek-v4.1-flash-eco", false}, // no gateway menu
		{"", "deepseek-v4.1-flash-eco", false},
		{LaneOpenDesign, "", false},
	}
	for _, c := range cases {
		if got := Serves(c.lane, c.model); got != c.want {
			t.Errorf("Serves(%q, %q) = %v, want %v", c.lane, c.model, got, c.want)
		}
	}
}

// TestServes_MenuCompleteness is the "no second table" guard from the
// routing side: every row either menu carries must be served by its own
// lane, and every exclusive row of one menu must be refused by the other.
func TestServes_MenuCompleteness(t *testing.T) {
	for _, row := range pricing.OpenDesignModels {
		if !Serves(LaneOpenDesign, row.ID) {
			t.Errorf("OpenDesign menu row %q is not served by its own lane", row.ID)
		}
	}
	for _, row := range pricing.OpenCodeGoModels {
		if !Serves(LaneOpenCode, row.ID) {
			t.Errorf("Go menu row %q is not served by its own lane", row.ID)
		}
	}
}
