package servecli

// settings/models + the settings/get projector (card c_o4v4h7) — the
// panel-UI card's server-side acceptance.
//
// (1) the catalog expands modelcap's curated menus, credential-filtered,
//
//	in dropdown order — the page carries no model table of its own;
//
// (2) the projector re-reads config.json, so a settings/set is visible on
//	the very next settings/get (the page's "write then read back" check);
//
// (3) both are wired into the production registry by buildFrontends/Run's
//	pre-Run setters, and a bare frontend still says "unavailable".

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/controlplane"
	"github.com/whyiyhw/seek/internal/modelcap"
	"github.com/whyiyhw/seek/internal/opencodeauth"
)

// clearProviderEnv neutralises every lane's key var so a developer shell
// cannot widen the catalog nondeterministically (same discipline as
// cmd/seek's ACP menu tests).
func clearProviderEnv(t *testing.T) {
	t.Helper()
	for _, env := range []string{
		"DEEPSEEK_API_KEY", "ANTHROPIC_API_KEY", "OPENAI_API_KEY",
		"GEMINI_API_KEY", "GLM_API_KEY", "OPENCODE_API_KEY", "OPENDESIGN_API_KEY",
	} {
		t.Setenv(env, "")
	}
}

// TestSettingsCatalog_CredentialFilteredAndOrdered pins (1): only lanes
// with a credential appear, in modelcap's dropdown order, with rows
// taken from the same curation table (pricing's catalogue for the
// gateway lanes — no second model list anywhere).
func TestSettingsCatalog_CredentialFilteredAndOrdered(t *testing.T) {
	withHome(t)
	clearProviderEnv(t)
	// Two first-tier keys + the second subscription lane: deepseek, glm
	// and opendesign must appear; anthropic/openai/gemini/opencode must not.
	t.Setenv("DEEPSEEK_API_KEY", "k")
	t.Setenv("GLM_API_KEY", "k")
	t.Setenv("OPENDESIGN_API_KEY", "sk-amr-k")

	lanes := newSettingsCatalog().LaneCatalog()
	if len(lanes) != 3 {
		t.Fatalf("lanes = %+v, want exactly deepseek / glm / opendesign", lanes)
	}
	if lanes[0].Lane != "deepseek" || lanes[1].Lane != "glm" || lanes[2].Lane != modelcap.LaneOpenDesign {
		t.Errorf("lane order = %v, want modelcap's dropdown order", []string{lanes[0].Lane, lanes[1].Lane, lanes[2].Lane})
	}
	for _, lane := range lanes {
		m, ok := modelcap.MenuOf(lane.Lane)
		if !ok {
			t.Fatalf("%q has no modelcap menu", lane.Lane)
		}
		if len(lane.Models) != len(m.Rows) {
			t.Errorf("%s rows = %d, modelcap rows = %d", lane.Lane, len(lane.Models), len(m.Rows))
		}
		if lane.Label != m.Label {
			t.Errorf("%s label = %q, want modelcap's %q", lane.Lane, lane.Label, m.Label)
		}
		for j, row := range m.Rows {
			if lane.Models[j].ID != row.ID {
				t.Errorf("%s row %d = %q, want %q", lane.Lane, j, lane.Models[j].ID, row.ID)
			}
		}
	}

	// The config file's own keys count too (not just env vars).
	var cfg config.Config
	config.SetKey(&cfg, "openai", "k")
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	lanes = newSettingsCatalog().LaneCatalog()
	var sawOpenAI bool
	for _, l := range lanes {
		if l.Lane == "openai" {
			sawOpenAI = true
		}
	}
	if !sawOpenAI {
		t.Error("a key written to config.json must put the lane in the catalog")
	}
}

// TestSettingsCatalog_OpenCodeBrowserLogin: the opencode lane's menu
// shows up from a stored browser login even with no static key — the
// same presence gate the ACP dropdown and the subagent routes use.
func TestSettingsCatalog_OpenCodeBrowserLogin(t *testing.T) {
	withHome(t)
	clearProviderEnv(t)
	if err := opencodeauth.Save(opencodeauth.Credentials{
		ClientID: "oac_test", AccessToken: "st_test",
	}); err != nil {
		t.Fatal(err)
	}

	lanes := newSettingsCatalog().LaneCatalog()
	if len(lanes) != 1 || lanes[0].Lane != modelcap.LaneOpenCode {
		t.Fatalf("lanes = %+v, want just the opencode lane from the stored login", lanes)
	}
}

// TestProjectSettings_ReadsCurrentFile is (2), acceptance e's server
// half: write through the production writer, then project — the value
// the panel would render must be the NEW one, not the startup snapshot.
func TestProjectSettings_ReadsCurrentFile(t *testing.T) {
	withHome(t)
	if err := config.Save(config.Config{}); err != nil { // empty but valid file
		t.Fatal(err)
	}

	if _, err := (settingsWriter{}).WriteSettings(json.RawMessage(
		`{"model":"live-model","temperature":0.4,"serve.max_concurrency":7}`)); err != nil {
		t.Fatalf("write: %v", err)
	}
	ss, err := projectSettings()
	if err != nil {
		t.Fatalf("project: %v", err)
	}
	if ss.Model != "live-model" || ss.Temperature == nil || *ss.Temperature != 0.4 || ss.MaxConcurrency != 7 {
		t.Errorf("projected %+v, want the just-written model / temperature / concurrency", ss)
	}

	// Clearing temperature removes the key: projection must answer nil,
	// never 0 (the prefix-cache contract).
	if _, err := (settingsWriter{}).WriteSettings(json.RawMessage(`{"temperature":null}`)); err != nil {
		t.Fatalf("clear temperature: %v", err)
	}
	ss, err = projectSettings()
	if err != nil {
		t.Fatal(err)
	}
	if ss.Temperature != nil {
		t.Errorf("temperature = %v after clearing, want nil (no key on the wire)", *ss.Temperature)
	}

	// The serve section's own values are what the panel edits, so they
	// come from the file too (a --listen fold must not shadow them).
	projects, _ := json.Marshal([]string{t.TempDir()}) // encoded: a Windows path's backslashes are JSON escapes
	if _, err := (settingsWriter{}).WriteSettings(json.RawMessage(
		`{"serve.web_addr":"127.0.0.1:19999","serve.projects":` + string(projects) + `}`)); err != nil {
		t.Fatalf("write serve section: %v", err)
	}
	ss, err = projectSettings()
	if err != nil {
		t.Fatal(err)
	}
	if ss.WebAddr != "127.0.0.1:19999" || len(ss.Projects) != 1 {
		t.Errorf("serve half = %q / %v, want the just-written address + project", ss.WebAddr, ss.Projects)
	}

	// Unreadable config → an error (the method answers -32603), never a
	// silently-empty card.
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := projectSettings(); err == nil {
		t.Error("a corrupt config must surface an error, not project zeros")
	}
}

// TestSettingsMethods_WiredIntoProductionRegistry is (3): the setters
// servecli's Run path calls produce a frontend whose registry answers
// all three settings methods — the panel's whole surface.
func TestSettingsMethods_WiredIntoProductionRegistry(t *testing.T) {
	withHome(t)
	clearProviderEnv(t)
	t.Setenv("DEEPSEEK_API_KEY", "k")
	seedConfig(t, `{"serve":{"web_addr":"127.0.0.1:18801"}}`)

	fes, err := buildFrontends([]string{"web"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	fe, ok := fes[0].(*controlplane.WebFrontend)
	if !ok {
		t.Fatalf("web frontend = %T", fes[0])
	}
	// Mirror Run's pre-Run wiring.
	fe.SetSettings(webSettings(config.Config{}))
	fe.SetSettingsCatalog(newSettingsCatalog())
	fe.SetSettingsProjector(projectSettings)
	fe.SetSettingsWriter(newSettingsWriter())

	// settings/models: the deepseek lane from the env key.
	res, err := fe.RPCRegistry().Dispatch(context.Background(), "settings/models", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("settings/models through the production wiring: %v", err)
	}
	raw, _ := json.Marshal(res)
	var wire struct {
		Lanes []controlplane.LaneCatalog `json:"lanes"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.Lanes) == 0 || wire.Lanes[0].Lane != "deepseek" {
		t.Errorf("catalog = %s, want the deepseek lane (env key) first", raw)
	}

	// settings/get re-projects from the file: the written model comes back.
	if _, err := fe.RPCRegistry().Dispatch(context.Background(), "settings/set",
		json.RawMessage(`{"model":"panel-model"}`)); err != nil {
		t.Fatalf("settings/set through the production wiring: %v", err)
	}
	res, err = fe.RPCRegistry().Dispatch(context.Background(), "settings/get", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("settings/get through the production wiring: %v", err)
	}
	raw, _ = json.Marshal(res)
	var snap struct {
		Model   string `json:"model"`
		WebAddr string `json:"web_addr"`
	}
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Model != "panel-model" {
		t.Errorf("settings/get model = %q, want panel-model (read-back after write)", snap.Model)
	}
	if snap.WebAddr != "127.0.0.1:18801" {
		t.Errorf("web_addr = %q, want the config file's value", snap.WebAddr)
	}

	// A bare frontend (no catalog) says so instead of an empty dropdown.
	bare := controlplane.NewWeb(controlplane.WebConfig{Addr: "127.0.0.1:18801"})
	bare.RegisterSettingsMethods(bare.RPCRegistry())
	if !strings.Contains(errStringOf(t, bare), "catalog unavailable") {
		t.Error("bare frontend must name the missing catalog")
	}
}

// errStringOf dispatches settings/models on a bare frontend and returns
// the error text (the assertion lives in the caller's t.Errorf).
func errStringOf(t *testing.T, fe *controlplane.WebFrontend) string {
	t.Helper()
	_, err := fe.RPCRegistry().Dispatch(context.Background(), "settings/models", json.RawMessage(`{}`))
	if err == nil {
		t.Fatal("bare frontend answered settings/models; want -32603")
	}
	return err.Error()
}
