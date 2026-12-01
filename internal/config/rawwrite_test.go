package config

// The raw write face (card c_rek5gq): UpdateRaw is what keeps
// `settings/set` from eating config.json keys this version has no
// struct field for. These tests pin the file-level half of that
// invariant — the RPC half (whitelist + validation) lives in
// internal/servecli/settings_write_test.go.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// writeFile writes body at ~/.seek/config.json under the test's
// SEEK_HOME (withSeekHome) and returns the path.
func writeFile(t *testing.T, body string) string {
	t.Helper()
	path, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readRaw(t *testing.T, path string) map[string]json.RawMessage {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(b, &obj); err != nil {
		t.Fatalf("result is not a JSON object: %v\n%s", err, b)
	}
	return obj
}

func TestUpdateRaw_PreservesUnknownKeys(t *testing.T) {
	withSeekHome(t)
	// A file written by a LATER version (and hand-edited knobs):
	// unknown top-level keys, unknown sub-keys inside serve, and a
	// nested object Config has no field for at all.
	path := writeFile(t, `{
  "default_provider": "deepseek",
  "providers": {"deepseek": {"api_key": "sk-from-file"}},
  "future_knob": {"mode": "aggressive"},
  "handwritten": [1, 2, 3],
  "serve": {
    "max_concurrency": 2,
    "project_roots": ["/srv/projects"],
    "unknown_serve_key": true
  }
}`)

	err := UpdateRaw(func(obj map[string]json.RawMessage) error {
		obj["model"] = json.RawMessage(`"new-model"`)
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateRaw: %v", err)
	}

	got := readRaw(t, path)
	for _, k := range []string{"future_knob", "handwritten", "serve", "providers", "default_provider"} {
		if _, ok := got[k]; !ok {
			t.Errorf("UpdateRaw dropped %q — that key must survive a write this version knows nothing about", k)
		}
	}
	var serve map[string]json.RawMessage
	if err := json.Unmarshal(got["serve"], &serve); err != nil {
		t.Fatal(err)
	}
	if _, ok := serve["project_roots"]; !ok {
		t.Error("UpdateRaw dropped serve.project_roots")
	}
	if _, ok := serve["unknown_serve_key"]; !ok {
		t.Error("UpdateRaw dropped serve.unknown_serve_key")
	}
	var model string
	if err := json.Unmarshal(got["model"], &model); err != nil {
		t.Fatalf("model not written: %v", err)
	}
	if model != "new-model" {
		t.Errorf("model = %q, want new-model", model)
	}
	// The Load→Save path would have dropped these; prove the raw path
	// is genuinely different by checking Config has no field for them
	// (if it ever gains one, this test's premise changed).
	var cfg Config
	if err := json.Unmarshal([]byte(`{"future_knob":{},"handwritten":[]}`), &cfg); err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(cfg, Config{}) != true {
		t.Fatalf("premise broken: an unknown key now maps onto a Config field (%+v)", cfg)
	}
}

// A callback error aborts the write: the file must be byte-for-byte
// what it was. This is what makes "validation happens before any
// write" true at the file level too.
func TestUpdateRaw_ErrorLeavesFileUntouched(t *testing.T) {
	withSeekHome(t)
	const body = `{
  "serve": {"max_concurrency": 4},
  "keep_me": "please"
}`
	path := writeFile(t, body)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	wantErr := os.ErrInvalid
	err = UpdateRaw(func(obj map[string]json.RawMessage) error {
		obj["model"] = json.RawMessage(`"x"`)
		return wantErr
	})
	if err == nil {
		t.Fatal("UpdateRaw swallowed the callback error")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Errorf("file changed despite the aborted write:\nbefore: %s\nafter:  %s", before, after)
	}
}

func TestUpdateRaw_CreatesFile0600(t *testing.T) {
	if isWindows() {
		t.Skip("0600 semantics don't apply on Windows")
	}
	withSeekHome(t)
	if err := UpdateRaw(func(obj map[string]json.RawMessage) error {
		obj["model"] = json.RawMessage(`"m"`)
		return nil
	}); err != nil {
		t.Fatalf("UpdateRaw on a fresh home: %v", err)
	}
	path, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("fresh file not created: %v", err)
	}
	if mode := st.Mode().Perm(); mode != 0o600 {
		t.Errorf("perm = %o, want 0600", mode)
	}
}

// Concurrent raw writes must serialise: every cycle re-reads the file
// under the package mutex, so no writer can rename away another's key.
func TestUpdateRaw_ConcurrentNoLostUpdate(t *testing.T) {
	withSeekHome(t)
	path := writeFile(t, `{}`)

	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- UpdateRaw(func(obj map[string]json.RawMessage) error {
				key := "k" + string(rune('0'+i))
				obj[key] = json.RawMessage(`"v"`)
				return nil
			})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent UpdateRaw: %v", err)
		}
	}
	got := readRaw(t, path)
	for i := 0; i < n; i++ {
		key := "k" + string(rune('0'+i))
		if _, ok := got[key]; !ok {
			t.Errorf("lost write: %q missing from the result", key)
		}
	}
}

// A corrupted file is the user's to investigate, never something we
// silently overwrite — same posture Load has.
func TestUpdateRaw_RejectsNonObjectFile(t *testing.T) {
	withSeekHome(t)
	path := writeFile(t, `[1, 2, 3]`)
	if err := UpdateRaw(func(obj map[string]json.RawMessage) error {
		obj["model"] = json.RawMessage(`"m"`)
		return nil
	}); err == nil {
		t.Fatal("UpdateRaw accepted a JSON array file")
	} else if !strings.Contains(err.Error(), "parse") {
		t.Errorf("error should name the parse failure, got %v", err)
	}
	// Untouched.
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `[1, 2, 3]` {
		t.Errorf("file was rewritten: %s", b)
	}
}

// An EMPTY (or whitespace-only) file is the fresh-install state, not a
// parse error — Save's own posture.
func TestUpdateRaw_EmptyFileIsFreshInstall(t *testing.T) {
	withSeekHome(t)
	path := writeFile(t, "")
	if err := UpdateRaw(func(obj map[string]json.RawMessage) error {
		obj["model"] = json.RawMessage(`"m"`)
		return nil
	}); err != nil {
		t.Fatalf("UpdateRaw on an empty file: %v", err)
	}
	got := readRaw(t, path)
	if _, ok := got["model"]; !ok {
		t.Error("model not written into the fresh file")
	}
}

// Save and UpdateRaw share ONE atomic-write body. The proof that
// matters: Save's own contract still holds after the refactor.
func TestSaveStillWrites(t *testing.T) {
	withSeekHome(t)
	if err := Save(Config{Model: "m", Temperature: func() *float64 { v := 0.5; return &v }()}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Model != "m" || cfg.Temperature == nil || *cfg.Temperature != 0.5 {
		t.Errorf("round-trip lost fields: %+v", cfg)
	}
}
