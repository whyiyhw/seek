package main

// config_model_temperature_test.go covers card c_c2hckz: the top-level
// config `model` / `temperature` keys and their precedence against the
// flags and a resumed session's saved model.
//
// Precedence, pinned here as the card's one-line contract:
//
//	explicit --model / --temperature (binding level, the TUI chip)
//	  > config `model` / `temperature`
//	  > the lane default
//
// and a resumed session's saved model sits between the flag and the
// config (the historical sticky-session rule; only the flag beats it).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/config"
)

// writeConfig drops a config.json into the hermetic SEEK_HOME the E2E
// runners use, so config.Load in the child picks it up.
func writeConfig(t *testing.T, home, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// modelOf reads the request body's top-level `model`.
func modelOf(t *testing.T, body []byte) string {
	t.Helper()
	var req struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("decode request body: %v\n%s", err, body)
	}
	return req.Model
}

// temperatureOf reads the raw presence + value of the body's
// `temperature` key (raw presence is the prefix-cache contract).
func temperatureOf(t *testing.T, body []byte) (bool, float64) {
	t.Helper()
	present, raw := bodyKey(t, body, "temperature")
	if !present {
		return false, 0
	}
	var v float64
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("temperature: %v\n%s", err, body)
	}
	return true, v
}

// TestConfigModelE2E_LiveWriteLandsNextRun is the c_rek5gq rework's
// acceptance (c): the settings panel's `live` claim for `model` is real.
// The serve-side write (config.UpdateRaw, exactly what settings/set runs)
// changes the file between two child spawns; the SECOND child — same
// plane, no restart, no --model on its argv — must run on the new id.
// Before the rework the executor replayed the serve startup snapshot as
// `--model` and the second child would still have asked for the old id.
func TestConfigModelE2E_LiveWriteLandsNextRun(t *testing.T) {
	workDir := t.TempDir()

	// SEEK_HOME isolates the write face to this temp dir (the same env
	// ladder the plane's settings/set resolves through).
	t.Setenv("SEEK_HOME", workDir)
	if err := config.UpdateRaw(func(obj map[string]json.RawMessage) error {
		obj["model"] = json.RawMessage(`"old-model"`)
		return nil
	}); err != nil {
		t.Fatalf("seed config: %v", err)
	}

	b := newE2EBackend(t)
	stdout, stderr, code := runSeekModelE2E(t, b.srv.URL, workDir, false)
	if code != 0 {
		t.Fatalf("first run exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if got := modelOf(t, b.firstBody(t)); got != "old-model" {
		t.Fatalf("first run body model = %q, want old-model", got)
	}

	// The write — the exact call settings/set performs.
	if err := config.UpdateRaw(func(obj map[string]json.RawMessage) error {
		obj["model"] = json.RawMessage(`"new-model"`)
		return nil
	}); err != nil {
		t.Fatalf("write config: %v", err)
	}

	// The NEXT message, same plane: a fresh child, no --model flag.
	b2 := newE2EBackend(t)
	stdout, stderr, code = runSeekModelE2E(t, b2.srv.URL, workDir, false)
	if code != 0 {
		t.Fatalf("second run exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if got := modelOf(t, b2.firstBody(t)); got != "new-model" {
		t.Errorf("after the write the next child ran model %q, want new-model — the panel's live claim must be real", got)
	}
}

// TestConfigTemperatureE2E_DefaultsAndFlagOverride is acceptance (a)+(b):
// with no flag and no config the body carries NO temperature key (the
// pre-knob bytes the prefix cache depends on); a config value puts the
// key on the wire; an explicit --temperature still wins.
func TestConfigTemperatureE2E_DefaultsAndFlagOverride(t *testing.T) {
	workDir := t.TempDir()

	// (a) all three absent → no key at all.
	b := newE2EBackend(t)
	stdout, stderr, code := runSeekE2E(t, b.srv.URL, workDir)
	if code != 0 {
		t.Fatalf("exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	body := b.firstBody(t)
	if strings.Contains(string(body), `"temperature"`) {
		t.Errorf("no flag + no config must not carry a temperature key:\n%s", body)
	}

	// (b) config temperature 0.7 → key with 0.7.
	writeConfig(t, workDir, `{"temperature": 0.7}`)
	b2 := newE2EBackend(t)
	stdout, stderr, code = runSeekE2E(t, b2.srv.URL, workDir)
	if code != 0 {
		t.Fatalf("config run exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	present, val := temperatureOf(t, b2.firstBody(t))
	if !present || val != 0.7 {
		t.Errorf("config temperature 0.7 → present=%v val=%v, want present 0.7", present, val)
	}

	// (b cont.) explicit --temperature 0.9 beats the config.
	b3 := newE2EBackend(t)
	stdout, stderr, code = runSeekE2E(t, b3.srv.URL, workDir, "--temperature", "0.9")
	if code != 0 {
		t.Fatalf("flag override exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	present, val = temperatureOf(t, b3.firstBody(t))
	if !present || val != 0.9 {
		t.Errorf("--temperature 0.9 over config 0.7 → present=%v val=%v, want 0.9", present, val)
	}

	// config temperature 0 is a REAL request, not "unset": the key must
	// still be on the wire (the pointer contract).
	writeConfig(t, workDir, `{"temperature": 0}`)
	b4 := newE2EBackend(t)
	stdout, stderr, code = runSeekE2E(t, b4.srv.URL, workDir)
	if code != 0 {
		t.Fatalf("config 0 run exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	present, val = temperatureOf(t, b4.firstBody(t))
	if !present || val != 0 {
		t.Errorf("config temperature 0 → present=%v val=%v, want present 0", present, val)
	}
}

// TestConfigModelE2E_Precedence is acceptance (c): config `model`
// becomes the session model when no --model is passed; an explicit
// --model is not overridden; a resumed session's saved model beats the
// config (the flag still beats everything).
func TestConfigModelE2E_Precedence(t *testing.T) {
	workDir := t.TempDir()

	// No --model, config model → the session model.
	writeConfig(t, workDir, `{"model": "cfg-model"}`)
	b := newE2EBackend(t)
	stdout, stderr, code := runSeekModelE2E(t, b.srv.URL, workDir, false)
	if code != 0 {
		t.Fatalf("config-model run exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if got := modelOf(t, b.firstBody(t)); got != "cfg-model" {
		t.Errorf("no flag + config model → body model %q, want cfg-model", got)
	}

	// Explicit --model wins over the config.
	b2 := newE2EBackend(t)
	stdout, stderr, code = runSeekModelE2E(t, b2.srv.URL, workDir, false, "--model", "flag-model")
	if code != 0 {
		t.Fatalf("flag-model run exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if got := modelOf(t, b2.firstBody(t)); got != "flag-model" {
		t.Errorf("--model flag must beat config model, body model %q", got)
	}

	// Seed a saved session pinned to seed-model (no --model, config
	// absent so the flag's model is what the session records).
	if err := os.Remove(filepath.Join(workDir, "config.json")); err != nil {
		t.Fatal(err)
	}
	b3 := newE2EBackend(t)
	stdout, stderr, code = runSeekModelE2E(t, b3.srv.URL, workDir, true, "--model", "seed-model")
	if code != 0 {
		t.Fatalf("seed run exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}

	// Resume with a config model but no flag: the SAVED model wins.
	writeConfig(t, workDir, `{"model": "cfg-model"}`)
	b4 := newE2EBackend(t)
	stdout, stderr, code = runSeekModelE2E(t, b4.srv.URL, workDir, true, "--continue")
	if code != 0 {
		t.Fatalf("resume run exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if got := modelOf(t, b4.firstBody(t)); got != "seed-model" {
		t.Errorf("-resume saved model must beat config model, body model %q, want seed-model", got)
	}

	// Resume WITH an explicit --model: the flag wins.
	b5 := newE2EBackend(t)
	stdout, stderr, code = runSeekModelE2E(t, b5.srv.URL, workDir, true, "--continue", "--model", "flag-model")
	if code != 0 {
		t.Fatalf("resume+flag exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if got := modelOf(t, b5.firstBody(t)); got != "flag-model" {
		t.Errorf("--model must beat a resumed session's model, body model %q", got)
	}
}

// runSeekBinArgs runs the compiled seek with the given args under the
// same hermetic env runSeekE2E uses (SEEK_HOME + HOME + cwd all in
// workDir → no MCP config, no skills, no project-md, no git).
func runSeekBinArgs(t *testing.T, bin, workDir string, args []string) (stdout, stderr string, exitCode int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(),
		"SEEK_HOME="+workDir,
		"HOME="+workDir,
		"OPENAI_API_KEY=e2e-key",
		// Same seam as startACPChild: the startup catalogue gate keys off
		// the OpenCode CREDENTIAL (c_nfeloo), so an ambient
		// OPENCODE_API_KEY in the developer's shell must not make these
		// children fetch the catalogue from opencode.ai.
		"OPENCODE_API_KEY=",
		"SEEK_NO_WEBFETCH=1",
		"SEEK_NO_WEBSEARCH=1",
		"SEEK_AUTO_DISTILL=0",
	)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run seek: %v\nstderr:\n%s", err, errBuf.String())
	}
	return outBuf.String(), errBuf.String(), code
}

// runSeekModelE2E is runSeekE2E's sibling WITHOUT a --model flag (the
// config-model lane needs the flag's absence), with save toggled by the
// caller so a resume can follow. Same hermetic env.
func runSeekModelE2E(t *testing.T, backendURL, workDir string, save bool, extra ...string) (stdout, stderr string, exitCode int) {
	t.Helper()
	bin := buildSeekBin(t)
	args := []string{
		"-p", "hi",
		"--provider", "compatible",
		"--base-url", backendURL + "/v1/chat/completions",
		"--provider-name", "E2E",
		"--no-cron-tick",
		"--no-project-md",
	}
	if !save {
		args = append(args, "--no-save")
	}
	args = append(args, extra...)
	return runSeekBinArgs(t, bin, workDir, args)
}
