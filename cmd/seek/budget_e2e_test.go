package main

// End-to-end acceptance for the round-level safety bounds
// (--max-total-tokens / --max-wall-clock), driven through the REAL binary
// against an httptest OpenAI-compatible backend:
//
//	1. a tiny --max-total-tokens + a looping tool backend stops at the
//	   turn boundary: agent_end.finish_reason=token_budget, no error line,
//	   exit 0, and the backend saw exactly 3 requests (not the full 6);
//	2. negative flag values die with the usage contract (exit 2);
//	3. a tiny --max-wall-clock against a stalled upstream cuts the
//	   in-flight call: finish_reason=wall_clock, no error line, exit 0;
//	4. the human print lane says why it stopped on stderr ([budget]).
//
// Sandbox-only: httptest backends + a hermetic temp HOME, no keys, no
// network.

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// budgetLoopBackend answers every request with one `read note.txt` tool
// call, reporting usage {prompt:10, completion:2} per turn (12 tokens).
// Six turns max so a runaway without the bound still terminates.
type budgetLoopBackend struct {
	srv  *httptest.Server
	mu   sync.Mutex
	reqs int
}

func newBudgetLoopBackend(t *testing.T) *budgetLoopBackend {
	t.Helper()
	b := &budgetLoopBackend{}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		b.reqs++
		n := b.reqs
		b.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if n > 6 {
			// Unreachable with the bound in place; a sanity stop for the
			// failure path so the test cannot hang.
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"done."},"finish_reason":null}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`+"\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"read","arguments":"{\"path\":\"note.txt\"}"}}]},"finish_reason":null}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *budgetLoopBackend) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.reqs
}

func budgetRun(t *testing.T, backendURL, workDir string, jsonOut bool, extra ...string) (stdout, stderr string, code int) {
	t.Helper()
	args := []string{
		"-p", "hi",
		"--provider", "compatible",
		"--base-url", backendURL + "/v1/chat/completions",
		"--provider-name", "E2E",
		"--model", "e2e-model",
		"--no-save",
		"--no-cron-tick",
		"--no-project-md",
		"--yolo",
	}
	if jsonOut {
		args = append(args, "--json")
	}
	args = append(args, extra...)
	return runSeekBinArgs(t, buildSeekBin(t), workDir, args)
}

func TestBudgetE2E_TokenBudgetStopsAtTurnBoundary(t *testing.T) {
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "note.txt"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := newBudgetLoopBackend(t)
	stdout, stderr, code := budgetRun(t, b.srv.URL, workDir, true, "--max-total-tokens", "30")
	if code != 0 {
		t.Fatalf("exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	lines := jsonLinesOf(t, stdout)
	var end *jsonLine
	turnEnds := 0
	for i := range lines {
		switch lines[i].Type {
		case "agent_end":
			end = &lines[i]
		case "turn_end":
			turnEnds++
		case "error":
			t.Fatalf("a planned budget stop must not emit an error line: %+v", lines[i])
		}
	}
	if end == nil {
		t.Fatalf("no agent_end in output:\n%s", stdout)
	}
	if end.FinishReason != "token_budget" {
		t.Errorf("agent_end.finish_reason = %q, want token_budget", end.FinishReason)
	}
	// 12 tokens/turn vs a 30-token budget: three turns settle, the fourth
	// model call is never paid for.
	if got := b.count(); got != 3 {
		t.Errorf("backend requests = %d, want 3 (budget must stop the next call)", got)
	}
	if turnEnds != 3 {
		t.Errorf("turn_end lines = %d, want 3", turnEnds)
	}
}

func TestBudgetE2E_NegativeFlagsAreUsageErrors(t *testing.T) {
	workDir := t.TempDir()
	bin := buildSeekBin(t)
	for _, tc := range []struct {
		flag string
		val  string
		want string
	}{
		{"--max-total-tokens", "-1", "--max-total-tokens must be >= 0"},
		// A bare "-1" never reaches validation (flag's duration parser
		// rejects it first, also exit 2); "-1s" is the negative that does.
		{"--max-wall-clock", "-1s", "--max-wall-clock must be >= 0"},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			_, stderr, code := runSeekBinArgs(t, bin, workDir, []string{"-p", "hi", tc.flag, tc.val})
			if code != 2 {
				t.Fatalf("exit = %d, want 2\nstderr:\n%s", code, stderr)
			}
			if !strings.Contains(stderr, tc.want) {
				t.Errorf("stderr = %q, want it to contain %q", stderr, tc.want)
			}
		})
	}
}

func TestBudgetE2E_WallClockCutsInFlightCall(t *testing.T) {
	workDir := t.TempDir()
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: "+`{"choices":[{"delta":{"content":"partial"},"finish_reason":null}]}`+"\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)

	stdout, stderr, code := budgetRun(t, srv.URL, workDir, true, "--max-wall-clock", "150ms")
	if code != 0 {
		t.Fatalf("exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	lines := jsonLinesOf(t, stdout)
	var end *jsonLine
	for i := range lines {
		switch lines[i].Type {
		case "agent_end":
			end = &lines[i]
		case "error":
			t.Fatalf("a planned wall-clock stop must not emit an error line: %+v", lines[i])
		}
	}
	if end == nil {
		t.Fatalf("no agent_end in output:\n%s", stdout)
	}
	if end.FinishReason != "wall_clock" {
		t.Errorf("agent_end.finish_reason = %q, want wall_clock", end.FinishReason)
	}
}

func TestBudgetE2E_PrintLaneAnnouncesStopOnStderr(t *testing.T) {
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "note.txt"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := newBudgetLoopBackend(t)
	_, stderr, code := budgetRun(t, b.srv.URL, workDir, false, "--max-total-tokens", "30")
	if code != 0 {
		t.Fatalf("exit = %d, want 0\nstderr:\n%s", code, stderr)
	}
	if !strings.Contains(stderr, "[budget]") || !strings.Contains(stderr, "cumulative token budget") {
		t.Errorf("stderr missing the [budget] stop notice:\n%s", stderr)
	}
}

// TestBudgetE2E_MaxTurnsStopsLoop: --max-turns is the third round-level
// bound. The looping backend keeps asking for tools; with --max-turns 2
// the print lane stops after 2 model turns with agent_end.finish_reason=
// max_turns (not the last tool turn's upstream "tool_calls"), no error
// line, exit 0, and the human print lane says why on stderr.
func TestBudgetE2E_MaxTurnsStopsLoop(t *testing.T) {
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "note.txt"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := newBudgetLoopBackend(t)
	stdout, stderr, code := budgetRun(t, b.srv.URL, workDir, true, "--max-turns", "2")
	if code != 0 {
		t.Fatalf("exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	lines := jsonLinesOf(t, stdout)
	var end *jsonLine
	for i := range lines {
		switch lines[i].Type {
		case "agent_end":
			end = &lines[i]
		case "error":
			t.Fatalf("a MaxTurns stop is planned, not an error: %+v", lines[i])
		}
	}
	if end == nil {
		t.Fatalf("no agent_end in output:\n%s", stdout)
	}
	if end.FinishReason != "max_turns" {
		t.Errorf("agent_end.finish_reason = %q, want max_turns", end.FinishReason)
	}
	if got := b.count(); got != 2 {
		t.Errorf("backend requests = %d, want 2 (--max-turns 2)", got)
	}

	_, stderr, code = budgetRun(t, b.srv.URL, workDir, false, "--max-turns", "2")
	if code != 0 {
		t.Fatalf("print exit = %d, want 0\nstderr:\n%s", code, stderr)
	}
	if !strings.Contains(stderr, "[budget]") || !strings.Contains(stderr, "turn limit reached") {
		t.Errorf("stderr missing the [budget] max-turns notice:\n%s", stderr)
	}
}
