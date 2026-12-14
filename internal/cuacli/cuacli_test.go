package cuacli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/mcpconfig"
)

func readyProbe() probeResult {
	locked := false
	caps := &Capabilities{Platform: "macos"}
	caps.Permissions.Accessibility = true
	caps.Permissions.ScreenRecording = true
	caps.SessionLocked = &locked
	return probeResult{
		Tools: []string{"cua_get_api_reference", "cua_reset", "cua_run_code"},
		Caps:  caps,
	}
}

func fakeEnv(probe func(context.Context, string) (probeResult, error)) env {
	return env{
		lookPath: func(name string) (string, error) {
			if name == "dsh" {
				return "/fake/bin/dsh", nil
			}
			return "", errors.New("not found")
		},
		version: func(context.Context, string) (string, error) { return "0.3.0-rc.2", nil },
		probe: func(ctx context.Context, dsh string) (probeResult, error) {
			if probe != nil {
				return probe(ctx, dsh)
			}
			return readyProbe(), nil
		},
	}
}

func runCLI(t *testing.T, e env, args ...string) (string, string, error) {
	t.Helper()
	var out, errW bytes.Buffer
	err := run(args, &out, &errW, e)
	return out.String(), errW.String(), err
}

func decodeReport(t *testing.T, out string) report {
	t.Helper()
	var r report
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("decode status JSON: %v\n%s", err, out)
	}
	return r
}

func TestHelpListsVerbs(t *testing.T) {
	out, _, err := runCLI(t, fakeEnv(nil), "help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"seek cua status", "seek cua setup", "seek cua remove", "npm install -g @deepseek-ai/dsh"} {
		if !strings.Contains(out, want) {
			t.Errorf("help missing %q:\n%s", want, out)
		}
	}
}

// absPath is what setup writes for a dsh path: filepath.Abs of the
// lookup result, so the expectation must be platform-shaped too
// (Windows: /fake/bin/dsh → D:\fake\bin\dsh).
func absPath(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func TestSetupWritesStandardEntryThenStatusReady(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SEEK_HOME", home)
	e := fakeEnv(nil)

	out, _, err := runCLI(t, e, "setup")
	if err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	if !strings.Contains(out, "added mcpServers.dsh_cua") || !strings.Contains(out, "ready:     YES") {
		t.Fatalf("setup output:\n%s", out)
	}
	path := filepath.Join(home, "mcp.json")
	cfg, err := mcpconfig.LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := cfg.MCPServers["dsh_cua"]
	if !ok {
		t.Fatal("dsh_cua entry missing")
	}
	if want := absPath(t, "/fake/bin/dsh"); entry.Command != want || len(entry.Args) != 2 || entry.Args[0] != "--profile" || entry.Args[1] != "cua-mcp" ||
		entry.Env["DSH_CUA_CONSENT"] != "allow" || !entry.Guard || entry.Hint == "" {
		t.Fatalf("entry = %+v", entry)
	}

	// Idempotent: second setup reports unchanged and leaves bytes alone.
	before, _ := os.ReadFile(path)
	out, _, err = runCLI(t, e, "setup")
	if err != nil || !strings.Contains(out, "unchanged mcpServers.dsh_cua") {
		t.Fatalf("second setup: %v\n%s", err, out)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("unchanged setup rewrote mcp.json")
	}

	// status --json reflects readiness and the probe details.
	out, _, err = runCLI(t, e, "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	r := decodeReport(t, out)
	if !r.Ready || r.ConfigState != "configured" || !r.Guard || r.Consent != "allow" ||
		r.DshVersion != "0.3.0-rc.2" || r.Platform != "macos" || len(r.Tools) != 3 || len(r.Issues) != 0 {
		t.Fatalf("report = %+v", r)
	}
	if r.DesktopLocked == nil || *r.DesktopLocked {
		t.Errorf("desktop locked = %v", r.DesktopLocked)
	}
}

func TestSetupPreservesExistingConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SEEK_HOME", home)
	path := filepath.Join(home, "mcp.json")
	existing := `{
  "mcpServers": {"butler": {"command": "butler", "args": ["mcp-stdio"]}},
  "mcp_prompt": false,
  "custom_top": {"keep": true}
}`
	if err := os.WriteFile(path, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, fakeEnv(nil), "setup"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["mcp_prompt"] != false {
		t.Errorf("mcp_prompt lost: %v", doc["mcp_prompt"])
	}
	ct, _ := doc["custom_top"].(map[string]any)
	if ct == nil || ct["keep"] != true {
		t.Errorf("custom_top lost: %v", doc["custom_top"])
	}
	servers, _ := doc["mcpServers"].(map[string]any)
	butler, _ := servers["butler"].(map[string]any)
	if butler == nil || butler["command"] != "butler" {
		t.Errorf("butler entry lost: %v", servers["butler"])
	}
	if _, ok := servers["dsh_cua"]; !ok {
		t.Error("dsh_cua not added")
	}
}

func TestSetupRefusesDifferentEntryUnlessForce(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SEEK_HOME", home)
	path := filepath.Join(home, "mcp.json")
	old := `{"mcpServers":{"dsh_cua":{"command":"/old/dsh","args":["--profile","cua-mcp"],"guard":false}}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	e := fakeEnv(nil)
	if _, _, err := runCLI(t, e, "setup"); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("setup without --force err = %v", err)
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != old {
		t.Fatal("refused setup modified mcp.json")
	}
	if _, _, err := runCLI(t, e, "setup", "--force"); err != nil {
		t.Fatalf("setup --force: %v", err)
	}
	cfg, err := mcpconfig.LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.MCPServers["dsh_cua"]; got.Command != absPath(t, "/fake/bin/dsh") || !got.Guard {
		t.Fatalf("entry after --force = %+v", got)
	}
}

func TestStatusReportsPermissionsAndLock(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SEEK_HOME", home)
	locked := true
	bad := func(context.Context, string) (probeResult, error) {
		caps := &Capabilities{Platform: "macos"}
		caps.SessionLocked = &locked
		return probeResult{Tools: []string{"cua_run_code"}, Caps: caps}, nil
	}
	e := fakeEnv(bad)
	out, _, err := runCLI(t, e, "setup")
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	if !strings.Contains(out, "ready:     NO") {
		t.Errorf("setup should report NOT ready:\n%s", out)
	}
	out, _, err = runCLI(t, e, "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	r := decodeReport(t, out)
	if r.Ready {
		t.Fatal("report says ready with missing permissions + locked desktop")
	}
	joined := strings.Join(r.Issues, "\n")
	for _, want := range []string{"Accessibility", "Screen Recording", "locked"} {
		if !strings.Contains(joined, want) {
			t.Errorf("issues missing %q:\n%s", want, joined)
		}
	}
	next := strings.Join(r.NextSteps, "\n")
	for _, want := range []string{"dsh web", "Unlock"} {
		if !strings.Contains(next, want) {
			t.Errorf("next steps missing %q:\n%s", want, next)
		}
	}
	if r.Accessibility == nil || *r.Accessibility || r.ScreenRecording == nil || *r.ScreenRecording {
		t.Errorf("permission pointers = %v / %v", r.Accessibility, r.ScreenRecording)
	}
}

func TestStatusNotConfiguredAndMissingDsh(t *testing.T) {
	t.Setenv("SEEK_HOME", t.TempDir())
	e := fakeEnv(nil)
	e.lookPath = func(string) (string, error) { return "", errors.New("not found") }
	e.version = func(context.Context, string) (string, error) {
		t.Fatal("version must not be called when dsh is missing")
		return "", nil
	}
	e.probe = func(context.Context, string) (probeResult, error) {
		t.Fatal("probe must not be called when dsh is missing")
		return probeResult{}, nil
	}
	out, _, err := runCLI(t, e, "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	r := decodeReport(t, out)
	if r.Ready || r.ConfigState != "missing" || !strings.Contains(r.DshError, "not in PATH") {
		t.Fatalf("report = %+v", r)
	}
	if !strings.Contains(strings.Join(r.Issues, "\n"), "not configured") {
		t.Errorf("issues = %v", r.Issues)
	}
	if !strings.Contains(strings.Join(r.NextSteps, "\n"), "npm install -g @deepseek-ai/dsh") {
		t.Errorf("next = %v", r.NextSteps)
	}
}

func TestStatusWarnsGuardOffAndWrongConsent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SEEK_HOME", home)
	path := filepath.Join(home, "mcp.json")
	bad := `{"mcpServers":{"dsh_cua":{"command":"/fake/bin/dsh","args":["--profile","cua-mcp"],"guard":false}}}`
	if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _, err := runCLI(t, fakeEnv(nil), "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	r := decodeReport(t, out)
	if r.Ready {
		t.Fatal("report says ready with guard off and consent unset")
	}
	joined := strings.Join(r.Issues, "\n")
	if !strings.Contains(joined, `"guard" off`) || !strings.Contains(joined, "DSH_CUA_CONSENT") {
		t.Errorf("issues = %v", r.Issues)
	}
	if !strings.Contains(strings.Join(r.NextSteps, "\n"), "--force") {
		t.Errorf("next = %v", r.NextSteps)
	}
}

func TestStatusProbeErrorAndInvalidJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SEEK_HOME", home)
	path := filepath.Join(home, "mcp.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _, err := runCLI(t, fakeEnv(nil), "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	r := decodeReport(t, out)
	if r.Ready || r.ConfigState != "invalid" || !strings.Contains(strings.Join(r.Issues, "\n"), "mcp.json could not be read") {
		t.Fatalf("invalid-json report = %+v", r)
	}
	if _, _, err := runCLI(t, fakeEnv(nil), "setup"); err == nil {
		t.Fatal("setup must fail on invalid JSON instead of overwriting")
	}

	// Probe failure: config is fine, the live server is not.
	if err := os.WriteFile(path, []byte(`{"mcpServers":{"dsh_cua":{"command":"/fake/bin/dsh","args":["--profile","cua-mcp"],"env":{"DSH_CUA_CONSENT":"allow"},"guard":true}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	e := fakeEnv(func(context.Context, string) (probeResult, error) {
		return probeResult{}, errors.New("Computer Use is not available on this Host")
	})
	out, _, err = runCLI(t, e, "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	r = decodeReport(t, out)
	if r.Ready || !strings.Contains(r.ProbeError, "not available") {
		t.Fatalf("probe-error report = %+v", r)
	}
}

func TestRemove(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SEEK_HOME", home)
	path := filepath.Join(home, "mcp.json")
	if err := os.WriteFile(path, []byte(`{"mcpServers":{"butler":{"command":"butler"},"dsh_cua":{"command":"/fake/bin/dsh"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _, err := runCLI(t, fakeEnv(nil), "remove")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "removed mcpServers.dsh_cua") {
		t.Errorf("remove output: %q", out)
	}
	cfg, err := mcpconfig.LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.MCPServers["dsh_cua"]; ok {
		t.Error("dsh_cua still present")
	}
	if _, ok := cfg.MCPServers["butler"]; !ok {
		t.Error("remove dropped butler")
	}
	out, _, err = runCLI(t, fakeEnv(nil), "remove")
	if err != nil || !strings.Contains(out, "nothing to remove") {
		t.Errorf("second remove: %v %q", err, out)
	}
	// Missing mcp.json is also a no-op.
	t.Setenv("SEEK_HOME", t.TempDir())
	out, _, err = runCLI(t, fakeEnv(nil), "remove")
	if err != nil || !strings.Contains(out, "does not exist") {
		t.Errorf("missing-file remove: %v %q", err, out)
	}
}

func TestParseCapabilities(t *testing.T) {
	caps, err := parseCapabilities("noise line\n{\"platform\":\"macos\",\"permissions\":{\"accessibility\":true,\"screenRecording\":false},\"systemInput\":false,\"sessionLocked\":true}\ntrailing")
	if err != nil {
		t.Fatal(err)
	}
	if caps.Platform != "macos" || !caps.Permissions.Accessibility || caps.Permissions.ScreenRecording ||
		caps.SessionLocked == nil || !*caps.SessionLocked {
		t.Fatalf("caps = %+v", caps)
	}
	for _, bad := range []string{"", "no json here", `{"permissions":{}}`, `{not json}`} {
		if _, err := parseCapabilities(bad); err == nil {
			t.Errorf("parseCapabilities(%q) should fail", bad)
		}
	}
}
