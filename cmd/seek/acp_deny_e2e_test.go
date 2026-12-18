package main

// Declarative [deny] (c_ueixka) end to end through the REAL binary:
// `seek acp` on the yolo lane (no permission frame in the way) against
// the fake OpenAI-compatible backend, with a project hooks.toml that
// carries a [deny] section.
//
// The unit and Registry tests in internal/hooks mirror main.go's
// registration by hand; this file proves the wiring itself — a
// forgotten Register would leave every one of them green and the
// feature dead in production.
//
// The scripted upstream emits three bash calls, then ends the turn:
//
//	1. `… && cat ~/.ssh/id_rsa`  → refused by [deny].paths
//	2. `… && git clean -fdx`     → refused by [deny].commands
//	3. `echo … > sentinel-3`     → runs
//
// Each command first writes a sentinel file, so "refused" is observable
// as "nothing ran": sentinel 1 and 2 must not exist, sentinel 3 must.
// The backend keeps every request body, so the assertions read exactly
// what the model was told.
//
// Sandbox-only: httptest backend + temp SEEK_HOME/HOME, no keys, no
// network.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/whyiyhw/seek/internal/hooksconfig"
)

const denyE2EHooksTOML = `[deny]
paths    = ["~/.ssh/id_rsa"]
commands = ["git clean -fdx"]
`

// writeDenyE2EProject installs the project hooks.toml and, when trusted
// is true, pre-seeds the trust store exactly as an approved prompt
// would have (key = absolute project path, value = sha256 of the file).
//
// workDir MUST be the physical spelling (multiDir, i.e. EvalSymlinks):
// the child keys the store on os.Getwd(), which returns the physical
// path — on macOS /var/folders/… surfaces as /private/var/folders/…,
// so a logical-path key silently misses and the file stays untrusted.
func writeDenyE2EProject(t *testing.T, workDir string, trusted bool) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(workDir, ".seek"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, ".seek", "hooks.toml"), []byte(denyE2EHooksTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	if !trusted {
		return
	}
	key, _ := json.Marshal(workDir)
	entry := fmt.Sprintf(`{"entries":[{"project_path":%s,"sha256":%q,"approved_at":"2026-12-18T00:00:00Z"}]}`,
		key, hooksconfig.Sha256Hex([]byte(denyE2EHooksTOML)))
	if err := os.WriteFile(filepath.Join(workDir, "trusted-projects.json"), []byte(entry), 0o644); err != nil {
		t.Fatal(err)
	}
}

type denyBackend struct {
	srv    *httptest.Server
	mu     sync.Mutex
	n      int
	bodies []string // request bodies in arrival order
}

func newDenyBackend(t *testing.T, workDir string) *denyBackend {
	t.Helper()
	// Shell-quoted absolute path: the same text works in sh and cmd.exe.
	sentinel := func(i int) string {
		return `"` + filepath.Join(workDir, fmt.Sprintf("deny-e2e-ran-%d", i)) + `"`
	}
	b := &denyBackend{}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		b.mu.Lock()
		b.n++
		k := b.n
		b.bodies = append(b.bodies, string(body))
		b.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		var command string
		switch k {
		case 1:
			command = "echo ran > " + sentinel(1) + " && cat ~/.ssh/id_rsa"
		case 2:
			command = "echo ran > " + sentinel(2) + " && git clean -fdx"
		case 3:
			command = "echo deny-e2e-ran-3 > " + sentinel(3)
		default: // 4: end the turn
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"done."},"finish_reason":null}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":30,"completion_tokens":3}}`+"\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		args, _ := json.Marshal(map[string]string{"command": command})
		chunk, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
			"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": fmt.Sprintf("c%d", k), "type": "function",
				"function": map[string]any{"name": "bash", "arguments": string(args)},
			}}},
			"finish_reason": nil,
		}}})
		_, _ = io.WriteString(w, "data: "+string(chunk)+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(b.srv.Close)
	return b
}

// toolResults concatenates every tool-result content the model was
// shown, across all requests.
func (b *denyBackend) toolResults(t *testing.T) string {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, body := range b.bodies {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Fatalf("request body is not the expected shape: %v", err)
		}
		for _, m := range req.Messages {
			if m.Role == "tool" {
				out = append(out, m.Content)
			}
		}
	}
	return strings.Join(out, "\n---\n")
}

// A trusted project file refuses the two card-named commands, tells
// the model which rule did it, and lets everything else through.
func TestACPDenyE2E_TrustedProjectRulesRefuse(t *testing.T) {
	workDir := multiDir(t)
	writeDenyE2EProject(t, workDir, true)
	b := newDenyBackend(t, workDir)
	c := startACPChild(t, b.srv.URL, workDir, "SEEK_ACP_YOLO=1")
	sid := c.handshake(t, workDir)

	c.runOneTurn(t, sid, nil) // yolo: no permission frame is expected
	c.awaitToolOutcome(t, "denied by hooks.toml [deny] paths")
	c.awaitToolOutcome(t, "denied by hooks.toml [deny] commands")
	if reason := c.awaitTurnEnd(t); reason != "end_turn" {
		t.Fatalf("stopReason = %q, want end_turn (a refusal must not kill the turn)", reason)
	}

	// The model was told the rule, by name.
	results := b.toolResults(t)
	for _, want := range []string{`[deny] paths "~/.ssh/id_rsa"`, `[deny] commands "git clean -fdx"`} {
		if !strings.Contains(results, want) {
			t.Errorf("tool results shown to the model lack %q:\n%s", want, results)
		}
	}
	// Refused calls never ran (no sentinel); the allowed one did.
	for i := 1; i <= 2; i++ {
		if path := filepath.Join(workDir, fmt.Sprintf("deny-e2e-ran-%d", i)); fileExists(path) {
			t.Errorf("refused call %d executed (sentinel %s exists)", i, path)
		}
	}
	if body, err := os.ReadFile(filepath.Join(workDir, "deny-e2e-ran-3")); err != nil || !strings.Contains(string(body), "deny-e2e-ran-3") {
		t.Errorf("allowed call did not run: %q, %v", body, err)
	}
	if strings.Contains(c.stderrText(), "untrusted") {
		t.Errorf("project file should have been trusted:\n%s", c.stderrText())
	}
	// And the refusals are on the audit trail, under the same label.
	entries, err := hooksconfig.ReadAuditLog(filepath.Join(workDir, "hooks-audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var denied []string
	for _, e := range entries {
		if e.Denied {
			denied = append(denied, e.Hook)
		}
	}
	if len(denied) != 2 || denied[0] != `[deny] paths "~/.ssh/id_rsa"` || denied[1] != `[deny] commands "git clean -fdx"` {
		t.Errorf("audit trail = %v, want the two refusals by rule label", denied)
	}
}

// The trust gate is the whole authority: with nobody to ask (ACP has no
// TTY) an unapproved project file contributes nothing, and the same
// commands run.
func TestACPDenyE2E_UntrustedProjectRulesStayDormant(t *testing.T) {
	workDir := multiDir(t)
	writeDenyE2EProject(t, workDir, false)
	b := newDenyBackend(t, workDir)
	c := startACPChild(t, b.srv.URL, workDir, "SEEK_ACP_YOLO=1")
	sid := c.handshake(t, workDir)

	c.runOneTurn(t, sid, nil)
	if reason := c.awaitTurnEnd(t); reason != "end_turn" {
		t.Fatalf("stopReason = %q, want end_turn", reason)
	}
	if results := b.toolResults(t); strings.Contains(results, "denied by hooks.toml") {
		t.Errorf("untrusted project rules fired:\n%s", results)
	}
	for i := 1; i <= 3; i++ {
		if path := filepath.Join(workDir, fmt.Sprintf("deny-e2e-ran-%d", i)); !fileExists(path) {
			t.Errorf("call %d did not run (sentinel %s missing) — an untrusted file must not refuse anything", i, path)
		}
	}
	if !strings.Contains(c.stderrText(), "untrusted") {
		t.Errorf("expected the untrusted-project warning on stderr:\n%s", c.stderrText())
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
