package main

// c_to53xf end-to-end acceptance, through the REAL binary.
//
// What this pins (the card's (a)-(f)):
//
//	(a) an over-threshold run: agent_end.session_id names the NEW child, and a
//	    `compact` line rides the stream;
//	(a′) the HUMAN print lane (`-p` without --json) compacts too — the same
//	    fork happens, announced on stderr instead of as a JSONL line;
//	(b) on disk: the child session holds exactly the 2-message bootstrap pair,
//	    the snapshot holds the full history, child.parent_id → snapshot;
//	(c) an under-threshold run: session_id is the run's own (unchanged) id —
//	    the ONLY transcript on disk, and it is the one agent_end named — and
//	    the stub saw exactly ONE request (no extra summariser call);
//	(d) --no-save: no compaction and no session at all;
//	(e) summariser 400: session unchanged, exit code 0, one stderr warning;
//	(f) resuming a compacted child (2 messages) and running one more turn does
//	    NOT compact again.
//
// The backend is one httptest server serving the OpenAI-compatible SSE
// endpoint. It recognises the summariser request by its prompt text (the
// agent's own `summariserPrompt` is appended as the last user turn), which is
// also how it can script a summariser-only 400.
//
// Honest note on (f): a real provider reports a SMALL prompt for a 2-message
// child, so the trigger's token gate is what stops the re-compaction. The stub
// scripts that same small usage (60 tokens) rather than pretending the context
// is huge — anything else would test a state that cannot occur.
//
// Timeout is covered at the seam instead (compact_lane_test.go): driving a
// real binary through a 60s summariser ceiling would make this suite pay a
// minute for a property the unit test already asserts in 300ms.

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

	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// compactE2EBackend is the stub provider: agent turns stream, the summariser
// call either answers "SUMMARY" or fails with status 400.
type compactE2EBackend struct {
	srv         *httptest.Server
	mu          sync.Mutex
	agentTurns  int
	compactReqs int
	// usagePerTurn is the prompt_tokens the stub reports for an AGENT turn —
	// the number the auto-compact gate reads (tracker.Last()).
	usagePerTurn int
	failCompact  bool
}

func newCompactE2EBackend(t *testing.T, usagePerTurn int) *compactE2EBackend {
	t.Helper()
	b := &compactE2EBackend{usagePerTurn: usagePerTurn}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		isSummariser := strings.Contains(string(body), "Summarise the conversation so far")

		b.mu.Lock()
		if isSummariser {
			b.compactReqs++
		} else {
			b.agentTurns++
		}
		fail := b.failCompact
		usage := b.usagePerTurn
		b.mu.Unlock()

		if isSummariser && fail {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"stub refuses to summarise"}}`)
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		text := "ok."
		if isSummariser {
			text = "SUMMARY"
		}
		fmt.Fprintf(w, "data: %s\n\n", `{"choices":[{"delta":{"content":"`+text+`"},"finish_reason":null}]}`)
		fmt.Fprintf(w, "data: %s\n\n", `{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":`+
			fmt.Sprint(usage)+`,"completion_tokens":3}}`)
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *compactE2EBackend) counters() (turns, compacts int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.agentTurns, b.compactReqs
}

// runCompactE2E runs the compiled binary in --json mode against the stub.
// config.json (auto_compact.at_tokens) is written into the hermetic home
// before the run; extra args ride after the fixed ones.
func runCompactE2E(t *testing.T, backendURL, workDir string, atTokens int, extra ...string) (stdout, stderr string, code int) {
	t.Helper()
	if atTokens > 0 {
		cfg := fmt.Sprintf(`{"auto_compact":{"at_tokens":%d}}`, atTokens)
		if err := os.WriteFile(filepath.Join(workDir, "config.json"), []byte(cfg), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
	}
	return runSeekBinArgs(t, buildSeekBin(t), workDir, append([]string{
		"-p", "hi",
		"--json",
		"--provider", "compatible",
		"--base-url", backendURL + "/v1/chat/completions",
		"--provider-name", "E2E",
		"--model", "e2e-model",
		"--no-cron-tick",
		"--no-project-md",
	}, extra...))
}

// jsonLinesOf decodes the child's stdout into jsonLine values.
func jsonLinesOf(t *testing.T, stdout string) []jsonLine {
	t.Helper()
	var out []jsonLine
	for _, ln := range strings.Split(strings.TrimRight(stdout, "\n"), "\n") {
		if ln == "" {
			continue
		}
		var l jsonLine
		if err := json.Unmarshal([]byte(ln), &l); err != nil {
			t.Fatalf("stdout line is not JSON (%v): %q", err, ln)
		}
		out = append(out, l)
	}
	return out
}

// sessionsDir is the child's session store under the hermetic home.
func sessionsDir(workDir string) string { return filepath.Join(workDir, "sessions") }

// loadSession decodes <id>.jsonl from the CHILD run's session store (under
// workDir/sessions — the hermetic SEEK_HOME the child ran with).
func loadSession(t *testing.T, workDir, id string) *session.Session {
	t.Helper()
	path := filepath.Join(sessionsDir(workDir), id+".jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) == 0 {
		t.Fatalf("%s is empty", path)
	}
	var s session.Session
	if err := json.Unmarshal([]byte(lines[0]), &s); err != nil {
		t.Fatalf("decode header: %v", err)
	}
	for _, ln := range lines[1:] {
		var m deepseek.Message
		if err := json.Unmarshal([]byte(ln), &m); err != nil {
			t.Fatalf("decode message: %v", err)
		}
		s.Messages = append(s.Messages, m)
	}
	return &s
}

// (a)+(b): over the trigger, the run continues on a forked child, the stream
// carries the compact line, and the two transcripts have the right shapes.
func TestPrintCompactE2E_OverThresholdForksAndAdvertises(t *testing.T) {
	workDir := t.TempDir()
	b := newCompactE2EBackend(t, 1600)
	stdout, stderr, code := runCompactE2E(t, b.srv.URL, workDir, 1500)
	if code != 0 {
		t.Fatalf("exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}

	lines := jsonLinesOf(t, stdout)
	var end, compact *jsonLine
	for i := range lines {
		switch lines[i].Type {
		case "agent_end":
			end = &lines[i]
		case "compact":
			compact = &lines[i]
		case "error":
			t.Fatalf("unexpected error line: %q", lines[i].Error)
		}
	}
	if end == nil {
		t.Fatal("no agent_end")
	}
	if compact == nil {
		t.Fatal("no compact line — the over-threshold run did not advertise its compaction")
	}
	if compact.Trigger != "auto" {
		t.Errorf("compact.trigger = %q, want auto", compact.Trigger)
	}
	if compact.SnapshotID == "" || compact.SessionID == "" {
		t.Fatalf("compact line missing ids: %+v", compact)
	}
	if compact.SnapshotID == compact.SessionID {
		t.Error("compact line names the same session twice")
	}
	if end.SessionID != compact.SessionID {
		t.Errorf("agent_end.session_id = %q, want the child %q — the plane re-binds by this id",
			end.SessionID, compact.SessionID)
	}
	if turns, compacts := b.counters(); turns != 1 || compacts != 1 {
		t.Errorf("backend: agent turns=%d summariser=%d, want 1 / 1", turns, compacts)
	}

	// (b) disk shapes.
	snap := loadSession(t, workDir, compact.SnapshotID)
	if len(snap.Messages) != 3 { // system + user + assistant
		t.Errorf("snapshot messages = %d, want the full 3", len(snap.Messages))
	}
	child := loadSession(t, workDir, compact.SessionID)
	if len(child.Messages) != 2 {
		t.Fatalf("child messages = %d, want the 2-message bootstrap pair", len(child.Messages))
	}
	if !strings.HasPrefix(child.Messages[0].Content, "Here is a summary of our earlier conversation") {
		t.Errorf("child head = %q, want the bootstrap prefix", child.Messages[0].Content[:40])
	}
	if child.ParentID != snap.ID {
		t.Errorf("child.parent_id = %q, want %q", child.ParentID, snap.ID)
	}
}

// (c): under the trigger nothing fires — the session id is the run's own, and
// the stub saw exactly ONE request (no summariser at all).
func TestPrintCompactE2E_UnderThresholdStaysPut(t *testing.T) {
	workDir := t.TempDir()
	b := newCompactE2EBackend(t, 1000) // under a 1500 trigger
	stdout, stderr, code := runCompactE2E(t, b.srv.URL, workDir, 1500)
	if code != 0 {
		t.Fatalf("exit = %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	lines := jsonLinesOf(t, stdout)
	var end *jsonLine
	for i := range lines {
		if lines[i].Type == "agent_end" {
			end = &lines[i]
		}
		if lines[i].Type == "compact" {
			t.Fatalf("compacted below the trigger: %+v", lines[i])
		}
	}
	if end == nil || end.SessionID == "" {
		t.Fatalf("agent_end missing a session id (no-save off): %+v", end)
	}
	// The id is the run's OWN session: exactly one transcript on disk, and
	// it is the one agent_end named (no fork happened, so a resumed
	// conversation keeps binding to the same session id).
	entries, err := os.ReadDir(sessionsDir(workDir))
	if err != nil {
		t.Fatalf("read sessions dir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("%d session files below the trigger, want exactly 1", len(entries))
	}
	if name := entries[0].Name(); name != end.SessionID+".jsonl" {
		t.Errorf("only session on disk = %q, agent_end named %q", name, end.SessionID)
	}
	turns, compacts := b.counters()
	if turns != 1 || compacts != 0 {
		t.Fatalf("backend: turns=%d compacts=%d, want 1 / 0 — an extra request means the summariser ran", turns, compacts)
	}
	if strings.Contains(stderr, "compacted:") {
		t.Errorf("stderr announced a compaction that did not happen:\n%s", stderr)
	}
}

// runCompactE2EPrint is runCompactE2E without --json: the human print lane.
// Same stub backend; the only observable is stderr's `compacted:` notice plus
// the transcripts on disk.
func runCompactE2EPrint(t *testing.T, backendURL, workDir string, atTokens int, extra ...string) (stdout, stderr string, code int) {
	t.Helper()
	if atTokens > 0 {
		cfg := fmt.Sprintf(`{"auto_compact":{"at_tokens":%d}}`, atTokens)
		if err := os.WriteFile(filepath.Join(workDir, "config.json"), []byte(cfg), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
	}
	return runSeekBinArgs(t, buildSeekBin(t), workDir, append([]string{
		"-p", "hi",
		"--provider", "compatible",
		"--base-url", backendURL + "/v1/chat/completions",
		"--provider-name", "E2E",
		"--model", "e2e-model",
		"--no-cron-tick",
		"--no-project-md",
	}, extra...))
}

// (a′): the HUMAN print lane (no --json) compacts too — the card made runPrint
// in scope deliberately, because a piped `seek -p` run and a `seek -p --json`
// run must not diverge in this behaviour. There is no JSONL to advertise it on,
// so the evidence is the TUI's own `compacted:` wording on stderr plus the two
// transcripts (snapshot full / child pair) on disk.
func TestPrintCompactE2E_PlainPrintLaneCompactsToo(t *testing.T) {
	workDir := t.TempDir()
	b := newCompactE2EBackend(t, 1600)
	stdout, stderr, code := runCompactE2EPrint(t, b.srv.URL, workDir, 1500)
	if code != 0 {
		t.Fatalf("exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "compacted: snapshot ") {
		t.Fatalf("print lane did not announce its compaction on stderr:\n%s", stderr)
	}
	if turns, compacts := b.counters(); turns != 1 || compacts != 1 {
		t.Errorf("backend: agent turns=%d summariser=%d, want 1 / 1", turns, compacts)
	}
	entries, err := os.ReadDir(sessionsDir(workDir))
	if err != nil {
		t.Fatalf("read sessions dir: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("%d session files after a print-lane compaction, want 2 (snapshot + child)", len(entries))
	}
	// The stderr `session:` line names the one the run CONTINUES on; the child
	// is the shorter transcript, the snapshot keeps every message.
	var snapID, childID string
	for _, e := range entries {
		s := loadSession(t, workDir, strings.TrimSuffix(e.Name(), ".jsonl"))
		switch len(s.Messages) {
		case 2:
			childID = s.ID
		case 3:
			snapID = s.ID
		}
	}
	if childID == "" || snapID == "" {
		t.Fatalf("transcript shapes wrong: child=%q snapshot=%q", childID, snapID)
	}
	if !strings.Contains(stderr, "session:      "+childID) {
		t.Errorf("stderr's session line does not name the child %q — a human piping print mode would resume the snapshot:\n%s",
			childID, stderr)
	}
	child := loadSession(t, workDir, childID)
	if child.ParentID != snapID {
		t.Errorf("child.parent_id = %q, want the snapshot %q", child.ParentID, snapID)
	}
}

// (d): --no-save writes nothing and compacts nothing.
func TestPrintCompactE2E_NoSaveNeverCompacts(t *testing.T) {
	workDir := t.TempDir()
	b := newCompactE2EBackend(t, 1600)
	stdout, stderr, code := runCompactE2E(t, b.srv.URL, workDir, 1500, "--no-save")
	if code != 0 {
		t.Fatalf("exit = %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	for _, l := range jsonLinesOf(t, stdout) {
		if l.Type == "compact" {
			t.Fatalf("compacted under --no-save: %+v", l)
		}
	}
	turns, compacts := b.counters()
	if turns != 1 || compacts != 0 {
		t.Errorf("backend: turns=%d compacts=%d, want 1 / 0", turns, compacts)
	}
	if entries, err := os.ReadDir(sessionsDir(workDir)); err == nil && len(entries) > 0 {
		t.Errorf("--no-save left %d session file(s) on disk", len(entries))
	}
}

// (e): a summariser 400 leaves the session untouched, keeps exit 0, and says
// one line on stderr.
func TestPrintCompactE2E_Summariser400WarnsAndKeepsGoing(t *testing.T) {
	workDir := t.TempDir()
	b := newCompactE2EBackend(t, 1600)
	b.failCompact = true
	stdout, stderr, code := runCompactE2E(t, b.srv.URL, workDir, 1500)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 — the answer already printed; compaction is a value-add\nstderr:\n%s", code, stderr)
	}
	lines := jsonLinesOf(t, stdout)
	var end *jsonLine
	for i := range lines {
		if lines[i].Type == "agent_end" {
			end = &lines[i]
		}
		if lines[i].Type == "compact" {
			t.Fatalf("a failed summariser still advertised a compaction: %+v", lines[i])
		}
	}
	if end == nil || end.SessionID == "" {
		t.Fatal("no agent_end / session id")
	}
	if n := strings.Count(stderr, "warning: auto-compact after this run failed"); n != 1 {
		t.Errorf("stderr carries %d failure warning(s), want exactly 1:\n%s", n, stderr)
	}
	// The only session on disk is the run's own, unchanged at 3 messages.
	if entries, _ := os.ReadDir(sessionsDir(workDir)); len(entries) != 1 {
		t.Errorf("%d session file(s) after a failed compaction, want 1 (no child)", len(entries))
	}
	own := loadSession(t, workDir, end.SessionID)
	if len(own.Messages) != 3 {
		t.Errorf("session messages = %d after a failed compaction, want the untouched 3", len(own.Messages))
	}
}

// (f): resuming a compacted child (2 messages) and running one more turn does
// not compact again — the token gate reads the small resumed context.
func TestPrintCompactE2E_ResumedChildDoesNotRecompact(t *testing.T) {
	workDir := t.TempDir()

	// Turn 1: over the trigger → child created.
	b1 := newCompactE2EBackend(t, 1600)
	stdout, stderr, code := runCompactE2E(t, b1.srv.URL, workDir, 1500)
	if code != 0 {
		t.Fatalf("first run exit = %d\nstderr:\n%s", code, stderr)
	}
	var childID string
	for _, l := range jsonLinesOf(t, stdout) {
		if l.Type == "compact" {
			childID = l.SessionID
		}
	}
	if childID == "" {
		t.Fatal("first run produced no child session")
	}

	// Turn 2: resume the child. A real provider reports a tiny prompt for a
	// 2-message context, so the stub does too.
	b2 := newCompactE2EBackend(t, 60)
	stdout2, stderr2, code2 := runCompactE2E(t, b2.srv.URL, workDir, -1, "-resume", childID)
	if code2 != 0 {
		t.Fatalf("resume run exit = %d\nstderr:\n%s", code2, stderr2)
	}
	for _, l := range jsonLinesOf(t, stdout2) {
		if l.Type == "compact" {
			t.Fatalf("a resumed compacted child compacted again: %+v", l)
		}
	}
	if turns, compacts := b2.counters(); turns != 1 || compacts != 0 {
		t.Errorf("resume backend: turns=%d compacts=%d, want 1 / 0", turns, compacts)
	}
}
