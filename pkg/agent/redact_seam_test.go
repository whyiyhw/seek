package agent

// Acceptance ② of card c_ple2ns: the OUTPUT-side credential seam.
//
// The value a tool prints must not survive into the transcript. A tool
// result becomes a deepseek.Message (that is the whole point of the
// redactor) and the session JSONL written from those messages is what
// keeps it forever — so the assertion has to run on the FILE, not just
// on the in-memory message.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/redact"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// No t.Parallel() here on purpose: this test pins a process-wide
// environment variable (the redactor is built from the environment seek
// was started with) and t.Setenv panics inside a parallel test — see
// docs/pitfalls/testing/
// "t-setenv-inside-a-t-parallel-test-panics-—-and-the-panic-surfaces-from-a-helper-not-the-test.md".
func TestToolResult_EnvCredentialNeverReachesTranscript(t *testing.T) {
	const secret = "sk-ple2ns-0123456789abcdef"
	t.Setenv("DEEPSEEK_API_KEY", secret)

	srv, _ := twoTurnBackend(t)
	defer srv.Close()

	// A tool whose output quotes the credential — the `npm test` / compiler
	// error shape: the bytes come from code seek does not control.
	stub := &stubTool{
		name:   "read",
		schema: `{"type":"object"}`,
		reply:  "npm error: registry rejected token " + secret + " (401)",
	}
	ag, err := New(Config{
		Client: deepseek.New(deepseek.WithAPIKey("test"), deepseek.WithBaseURL(srv.URL)),
		Model:  deepseek.ModelV41Flash,
		Tools:  tools.New().Add(stub),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// Wire check first: New must have picked the credential up from the
	// environment. A nil redactor here would mean the seam is not wired,
	// and every assertion below would pass vacuously on unredacted text.
	if ag.redactor == nil {
		t.Fatal("agent.New built no redactor although DEEPSEEK_API_KEY is set — the output-side seam is not wired")
	}

	drainAgent(ag.Prompt(context.Background(), "run the tests"))

	// (1) The message the model and every later request sees.
	var toolMsg *deepseek.Message
	for i, m := range ag.Messages() {
		if m.Role == deepseek.RoleTool {
			toolMsg = &ag.Messages()[i]
			break
		}
	}
	if toolMsg == nil {
		t.Fatal("no tool message in history — the backend script did not dispatch the tool")
	}
	if strings.Contains(toolMsg.Content, secret) {
		t.Errorf("the credential survived into the tool message:\n%s", toolMsg.Content)
	}
	if !strings.Contains(toolMsg.Content, redact.Marker) {
		t.Errorf("no %s marker in the tool message:\n%s", redact.Marker, toolMsg.Content)
	}
	// The rest of the line must be intact: redaction masks a span, it does
	// not rewrite the sentence around it.
	if !strings.Contains(toolMsg.Content, "registry rejected token") || !strings.Contains(toolMsg.Content, "(401)") {
		t.Errorf("redaction ate the surrounding text:\n%s", toolMsg.Content)
	}

	// (2) The transcript on disk — the artifact that outlives the process.
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	sess := session.New(ag.Model(), t.TempDir(), "sys", false, false)
	sess.Messages = ag.Messages()
	if err := session.SaveTo(path, sess); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Errorf("the credential is in the persisted JSONL:\n%s", raw)
	}
	if !strings.Contains(string(raw), redact.Marker) {
		t.Errorf("the persisted JSONL carries no %s marker:\n%s", redact.Marker, raw)
	}
}

// The seam must not touch a session that has no credential in its
// environment: byte-identical output is what keeps ordinary transcripts
// (and their prefix cache) unchanged.
func TestToolResult_NoCredentialLeavesOutputByteIdentical(t *testing.T) {
	srv, _ := twoTurnBackend(t)
	defer srv.Close()

	const payload = "the file says hello — 8 chars? no, longer: sk-nothing-here"
	stub := &stubTool{
		name:   "read",
		schema: `{"type":"object"}`,
		reply:  payload,
	}
	// Build with only benign names in the candidate set: values that are
	// NOT credential-bearing must never be masked even when they look it.
	r := redact.New([]string{"PATH=/usr/bin", "NODE_ENV=production"})
	if r != nil {
		t.Fatal("redact.New built a Redactor from non-credential names")
	}
	ag, err := New(Config{
		Client: deepseek.New(deepseek.WithAPIKey("test"), deepseek.WithBaseURL(srv.URL)),
		Model:  deepseek.ModelV41Flash,
		Tools:  tools.New().Add(stub),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ag.redactor = nil // pin the no-credential session explicitly

	drainAgent(ag.Prompt(context.Background(), "read it"))

	for _, m := range ag.Messages() {
		if m.Role != deepseek.RoleTool {
			continue
		}
		if m.Content != payload {
			t.Errorf("tool output was rewritten with no credential in scope:\n got %q\nwant %q", m.Content, payload)
		}
		return
	}
	t.Fatal("no tool message in history")
}
