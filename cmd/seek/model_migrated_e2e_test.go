package main

// Card: a retired OpenCode Go model id (HTTP 410 ModelDeprecated) used to
// kill the whole turn — the user's chat pane showed three lines of raw
// gateway JSON and the saved session kept pinning the dead id forever.
//
// This is the end-to-end pin, through the REAL binary on the opencode
// lane: a local OpenAI-compatible fake answers 410 for the retired id and
// streams normally for the replacement. The round must survive, the
// `model_migrated` line must name both ids, the session header must be
// written with the NEW id, and stderr must never carry the raw envelope.
//
// Sandbox-only: httptest backend, temp SEEK_HOME/HOME, loopback base-url.

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// migrateBackend answers 410 (with a named replacement) for the retired
// id and a normal one-token stream for anything else.
type migrateBackend struct {
	srv     *httptest.Server
	mu      sync.Mutex
	models  []string
	retired string
	repl    string
}

func newMigrateBackend(t *testing.T, retired, replacement string) *migrateBackend {
	t.Helper()
	b := &migrateBackend{retired: retired, repl: replacement}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		b.mu.Lock()
		b.models = append(b.models, body.Model)
		b.mu.Unlock()

		if body.Model == retired {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusGone)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"ModelDeprecated",`+
				`"message":"Model `+retired+` has been deprecated. Use `+replacement+` instead."},`+
				`"metadata":{"model":"`+retired+`","replacement":"`+replacement+`"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"migrated ok"},"finish_reason":null}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *migrateBackend) seen() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.models...)
}

// TestModelRetiredMigratesE2E: one round on a retired id must complete on
// the provider's replacement, with the swap visible on both the JSONL and
// the human lanes, and the saved session header rewritten.
func TestModelRetiredMigratesE2E(t *testing.T) {
	workDir := t.TempDir()
	b := newMigrateBackend(t, "longcat-2.5-free", "longcat-2.5")

	bin := buildSeekBin(t)
	cmd := exec.Command(bin,
		"-p", "hi",
		"--json",
		"--provider", "opencode",
		"--base-url", b.srv.URL+"/v1/chat/completions",
		"--model", "longcat-2.5-free",
		"--no-cron-tick",
		"--no-project-md",
	)
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(),
		"SEEK_HOME="+workDir,
		"HOME="+workDir,
		"OPENCODE_API_KEY=e2e-key",
		"SEEK_NO_WEBFETCH=1",
		"SEEK_NO_WEBSEARCH=1",
		"SEEK_AUTO_DISTILL=0",
	)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}

	var (
		lines      []jsonLine
		sawText    bool
		sawMigrate *jsonLine
		sawError   bool
		sawEnd     bool
	)
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		var l jsonLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatalf("non-JSON stdout line %q: %v", sc.Text(), err)
		}
		lines = append(lines, l)
		switch l.Type {
		case "text_delta":
			if l.Delta == "migrated ok" {
				sawText = true
			}
		case "model_migrated":
			got := l
			sawMigrate = &got
		case "error":
			sawError = true
		case "agent_end":
			sawEnd = true
		}
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("child exit: %v (a retired model must be migrated, not fatal)\nstderr:\n%s", err, stderr.String())
		}
	case <-time.After(120 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("child did not exit within 120s\nstderr:\n%s", stderr.String())
	}

	if sawError {
		t.Errorf("the migrated round surfaced an `error` line: %+v", lines)
	}
	if !sawText {
		t.Errorf("the replacement model's text never reached the stream: %+v", lines)
	}
	if !sawEnd {
		t.Errorf("no agent_end line — the round did not settle: %+v", lines)
	}
	if sawMigrate == nil {
		t.Fatalf("no model_migrated line: %+v", lines)
	}
	if sawMigrate.FromModel != "longcat-2.5-free" || sawMigrate.Model != "longcat-2.5" {
		t.Errorf("model_migrated = %+v, want longcat-2.5-free → longcat-2.5", *sawMigrate)
	}
	if !strings.Contains(sawMigrate.Reason, "deprecated") {
		t.Errorf("model_migrated reason = %q, want the provider's own wording", sawMigrate.Reason)
	}
	if seen := b.seen(); len(seen) != 2 || seen[0] != "longcat-2.5-free" || seen[1] != "longcat-2.5" {
		t.Errorf("requests = %v, want the retired id then its replacement", seen)
	}
	// The raw gateway envelope must never reach the human surfaces — the
	// whole point of typing the error.
	if strings.Contains(stderr.String(), "ModelDeprecated") || strings.Contains(stderr.String(), `"metadata"`) {
		t.Errorf("raw 410 envelope leaked to stderr:\n%s", stderr.String())
	}

	// The saved session must carry the NEW id: a resume on the dead id
	// would hit the same 410 on its first turn.
	sessions, err := filepath.Glob(filepath.Join(workDir, "sessions", "*.jsonl"))
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions = %v (%v), want exactly one", sessions, err)
	}
	f, err := os.Open(sessions[0])
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	first := bufio.NewScanner(f)
	if !first.Scan() {
		t.Fatal("empty session file")
	}
	var hdr struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(first.Bytes(), &hdr); err != nil {
		t.Fatalf("header: %v", err)
	}
	if hdr.Model != "longcat-2.5" {
		t.Errorf("session header model = %q, want the migrated id longcat-2.5", hdr.Model)
	}
}
