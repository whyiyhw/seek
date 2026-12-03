package modelcap

// Menu-table tests (c_o4v4h7): the web settings panel's model dropdown
// and the ACP dropdown both render modelcap.Menus(), so the table has to
// stay in lockstep with the lane→id truth it is derived from. These
// tests are the drift guard that came with the move out of cmd/seek.

import (
	"testing"

	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/pricing"
)

// TestMenus_CoversEveryLaneWithAMenu pins the table's shape: every lane
// that can be named in config.json and has a curated menu appears
// exactly once, gateway rows come from pricing's one slice (not a
// hand-copied list), and the ordering the ACP dropdown relies on holds.
func TestMenus_CoversEveryLaneWithAMenu(t *testing.T) {
	wantOrder := []string{"deepseek", "anthropic", "openai", "gemini", "glm", LaneOpenCode, LaneOpenDesign}
	if len(Menus()) != len(wantOrder) {
		t.Fatalf("menus = %d, want %d (%v)", len(Menus()), len(wantOrder), wantOrder)
	}
	for i, lane := range wantOrder {
		m := Menus()[i]
		if m.Lane != lane {
			t.Errorf("menu %d = %q, want %q (dropdown order is wire format for ACP)", i, m.Lane, lane)
		}
		if m.Label == "" {
			t.Errorf("lane %q has no display label", lane)
		}
		if len(m.Rows) == 0 {
			t.Errorf("lane %q has an empty menu", lane)
		}
		if !config.IsProviderLane(lane) {
			t.Errorf("menu lane %q is not a config provider lane — the dropdown would offer an unsaveable value", lane)
		}
	}
}

// TestMenus_GatewayRowsComeFromPricing is the "no second table" guard:
// the two subscription lanes' rows ARE pricing's catalogue, id for id.
func TestMenus_GatewayRowsComeFromPricing(t *testing.T) {
	for _, c := range []struct {
		lane string
		want []pricing.LaneModel
	}{
		{LaneOpenCode, pricing.OpenCodeGoModels},
		{LaneOpenDesign, pricing.OpenDesignModels},
	} {
		m, ok := MenuOf(c.lane)
		if !ok {
			t.Fatalf("no menu for lane %q", c.lane)
		}
		if len(m.Rows) != len(c.want) {
			t.Errorf("%s rows = %d, pricing rows = %d", c.lane, len(m.Rows), len(c.want))
			continue
		}
		for i, row := range c.want {
			if m.Rows[i].ID != row.ID {
				t.Errorf("%s row %d = %q, want %q (hand-copied table?)", c.lane, i, m.Rows[i].ID, row.ID)
			}
		}
	}
}

// TestMenus_RowsResolveToTheirLane closes the loop with LaneOf: a row the
// table offers for a lane must resolve back to that lane (or, for the
// documented shared-id tie-break, to the older first-tier claim).
func TestMenus_RowsResolveToTheirLane(t *testing.T) {
	for _, m := range Menus() {
		for _, row := range m.Rows {
			lane, _ := LaneOf(row.ID)
			if lane == "" {
				t.Errorf("%s row %q resolves to no lane at all", m.Lane, row.ID)
				continue
			}
			if sharedFirstTier[row.ID] != "" {
				continue // documented tie-break: shared ids keep the older claim
			}
			if m.Lane == LaneOpenDesign && goPoolIDs[row.ID] {
				continue // same shared-id tie-break, one level down
			}
			if lane != m.Lane {
				t.Errorf("%s row %q resolves to lane %q — the menu and LaneOf drifted", m.Lane, row.ID, lane)
			}
		}
	}
}

// TestMenuRows rebuilds rows from a LIVE catalogue: the refreshed
// OpenCode list can carry ids the binary never heard of, and the label
// suffix is what tells the two subscription lanes apart on screen.
func TestMenuRows(t *testing.T) {
	rows := MenuRows([]pricing.LaneModel{{ID: "brand-new", Label: "x"}, {ID: "kimi-k3", Label: "y"}}, "OpenCode Go")
	if len(rows) != 2 || rows[0].ID != "brand-new" ||
		rows[0].Label != "brand-new (OpenCode Go)" || rows[1].ID != "kimi-k3" {
		t.Errorf("MenuRows = %+v", rows)
	}
}

// TestMenuOf confirms the negative case the page relies on (a lane with
// no curated menu, e.g. the freeform compatible adapter).
func TestMenuOf(t *testing.T) {
	if _, ok := MenuOf("compatible"); ok {
		t.Error("compatible must have no curated menu")
	}
	if _, ok := MenuOf(LaneOpenCode); !ok {
		t.Error("opencode must have a curated menu")
	}
}

// TestHasCredential pins the presence gate both surfaces share: a config
// key counts for any lane; only opencode also accepts a stored browser
// login.
func TestHasCredential(t *testing.T) {
	t.Setenv("SEEK_HOME", t.TempDir())
	for _, env := range []string{
		"DEEPSEEK_API_KEY", "ANTHROPIC_API_KEY", "OPENAI_API_KEY",
		"GEMINI_API_KEY", "GLM_API_KEY", "OPENCODE_API_KEY", "OPENDESIGN_API_KEY",
	} {
		t.Setenv(env, "")
	}
	if HasCredential(config.Config{}, "deepseek") {
		t.Error("no key must mean no credential")
	}
	var cfg config.Config
	config.SetKey(&cfg, "glm", "k")
	if !HasCredential(cfg, "glm") {
		t.Error("a config key must satisfy the gate")
	}
	if HasCredential(cfg, "deepseek") {
		t.Error("another lane's key must not leak")
	}
	t.Setenv("OPENDESIGN_API_KEY", "sk-amr-k")
	if !HasCredential(config.Config{}, LaneOpenDesign) {
		t.Error("an env key must satisfy the gate")
	}
}
