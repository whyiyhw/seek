package main

// Mid-turn prompt injection over ACP (cards c_n3hdal + c_c26s26). The
// engine half has existed since pkg/agent/inject.go (QueueUserMessage +
// the two drain sites); this file owns the ACP half: the spec-legal
// answer for a session/prompt that arrives while that session already
// has a turn in flight.
//
// Split of responsibility, which the tests below are built around:
//   - internal/acp's transport decides INJECT-or-REJECT (never queue
//     silently) and deletes only its own turn registration;
//   - acpBackend.PromptDuringTurn decides whether this particular prompt
//     can be injected (right session, text only, caps OK) and emits the
//     FrameStopInjected termination frame.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// blockingSSE answers the first request after release is closed, so a
// test can hold a turn open long enough to inject into it. Every request
// answers "ack"; the first one waits.
type blockingSSE struct {
	srv     *httptest.Server
	release chan struct{}
	once    sync.Once
	hits    int
	mu      sync.Mutex
}

func newBlockingSSE(t *testing.T) *blockingSSE {
	t.Helper()
	b := &blockingSSE{release: make(chan struct{})}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		b.mu.Lock()
		b.hits++
		first := b.hits == 1
		b.mu.Unlock()
		if first {
			// Hold the turn open: the stream must not produce a delta
			// until the test has injected.
			<-b.release
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"ack"},"finish_reason":null}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(func() {
		b.once.Do(func() { close(b.release) })
		b.srv.Close()
	})
	return b
}

// open releases the held turn (idempotent so a failing test never leaks
// a blocked server).
func (b *blockingSSE) open() { b.once.Do(func() { close(b.release) }) }

// injectBackend wires a minimal acpBackend for the injection fixtures:
// no store, no menu — the axes under test are the session table and the
// agent's injection queue.
func injectBackend(t *testing.T, srvURL string) *acpBackend {
	t.Helper()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
	pol, err := permission.New(old, permission.PrefAsk)
	if err != nil {
		t.Fatal(err)
	}
	ag, err := agent.New(agent.Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srvURL)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: "sys",
	})
	if err != nil {
		t.Fatal(err)
	}
	return &acpBackend{ag: ag, policy: pol}
}

// updateCollector records the session/updates a prompt's send callback
// produced, and is safe for the turn goroutine and the test goroutine.
type updateCollector struct {
	mu sync.Mutex
	u  []acp.SessionUpdate
}

func (c *updateCollector) send(u acp.SessionUpdate) {
	c.mu.Lock()
	c.u = append(c.u, u)
	c.mu.Unlock()
}

func (c *updateCollector) snapshot() []acp.SessionUpdate {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]acp.SessionUpdate(nil), c.u...)
}

// stopFrames returns the termination frames among the recorded updates.
func stopFrames(ups []acp.SessionUpdate) []acp.TurnStopUpdate {
	var out []acp.TurnStopUpdate
	for _, u := range ups {
		if ts, ok := u.Update.(acp.TurnStopUpdate); ok {
			out = append(out, ts)
		}
	}
	return out
}

// TestACPBackend_PromptDuringTurn_InjectsIntoRunningTurn is the card's
// headline acceptance: while A's turn is genuinely running (the upstream
// is held open), a second prompt for the SAME session must (a) be
// answered immediately with end_turn, (b) carry a FrameStopInjected
// termination frame, and (c) put its text into A's transcript — delivered
// at the running turn's settle point, not as a second round.
func TestACPBackend_PromptDuringTurn_InjectsIntoRunningTurn(t *testing.T) {
	srv := newBlockingSSE(t)
	b := injectBackend(t, srv.srv.URL)
	ns, nsErr := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if nsErr != nil {
		t.Fatalf("session/new: %v", nsErr)
	}
	sid := ns.SessionID

	var turns updateCollector
	var wg sync.WaitGroup
	var res acp.PromptResult
	var err error
	wg.Add(1)
	go func() {
		defer wg.Done()
		res, err = b.Prompt(context.Background(), acp.PromptParams{
			SessionID: sid,
			Prompt:    []acp.ContentBlock{{Type: "text", Text: "long task"}},
		}, turns.send)
	}()

	// Wait until the turn is really in flight. The transport registers the
	// cancel BEFORE spawning, so "the first POST reached the server" is a
	// sufficient signal (and better than a sleep).
	deadline := time.Now().Add(5 * time.Second)
	for {
		srv.mu.Lock()
		hits := srv.hits
		srv.mu.Unlock()
		if hits > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("first turn never reached the upstream")
		}
		time.Sleep(5 * time.Millisecond)
	}

	var injected updateCollector
	ires, ierr := b.PromptDuringTurn(context.Background(), acp.PromptParams{
		SessionID: sid,
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "and also check Y"}},
	}, injected.send)
	if ierr != nil {
		t.Fatalf("PromptDuringTurn: %v", ierr)
	}
	if ires.StopReason != acp.StopEndTurn {
		t.Errorf("injection response stopReason = %q, want end_turn (the prompt produced no turn of its own)", ires.StopReason)
	}
	frames := stopFrames(injected.snapshot())
	if len(frames) != 1 || frames[0].StopReason != acp.FrameStopInjected {
		t.Fatalf("injection frames = %+v, want exactly one %q", frames, acp.FrameStopInjected)
	}

	srv.open() // let the running turn finish
	wg.Wait()
	if err != nil {
		t.Fatalf("original turn: %v", err)
	}
	if res.StopReason != acp.StopEndTurn {
		t.Errorf("original turn stopReason = %q, want end_turn (the injection must not change it)", res.StopReason)
	}
	// The text must be in the SAME session's transcript — the drain
	// appended it as a user message at the settle point.
	hist := b.ag.Messages()
	var found bool
	for _, m := range hist {
		if m.Role == deepseek.RoleUser && strings.HasPrefix(m.Content, "and also check Y") {
			found = true
		}
	}
	if !found {
		t.Fatalf("injected text missing from the agent history: %+v", hist)
	}
	// Exactly ONE termination frame belongs to the original turn; the
	// injected prompt's frame went to its own send callback (above).
	if got := stopFrames(turns.snapshot()); len(got) != 1 || got[0].StopReason != acp.FrameStopEndTurn {
		t.Fatalf("original turn frames = %+v, want one end_turn", got)
	}
}

// TestACPBackend_PromptDuringTurn_RejectsCrossSession: the agent is a
// process-level singleton and the shared machine runs one turn at a time,
// so injecting B's text into A's turn would silently misroute it into A's
// conversation. The backend must refuse, which makes the transport fall
// through to its between-turns rejection.
func TestACPBackend_PromptDuringTurn_RejectsCrossSession(t *testing.T) {
	srv := newBlockingSSE(t)
	b := injectBackend(t, srv.srv.URL)
	resA, _ := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	resB, _ := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})

	var wg sync.WaitGroup
	var c updateCollector
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = b.Prompt(context.Background(), acp.PromptParams{
			SessionID: resA.SessionID,
			Prompt:    []acp.ContentBlock{{Type: "text", Text: "A is busy"}},
		}, c.send)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		srv.mu.Lock()
		hits := srv.hits
		srv.mu.Unlock()
		if hits > 0 {
			break
		}
		if time.Now().After(deadline) {
			srv.open()
			wg.Wait()
			t.Fatal("A's turn never reached the upstream")
		}
		time.Sleep(5 * time.Millisecond)
	}

	if _, err := b.PromptDuringTurn(context.Background(), acp.PromptParams{
		SessionID: resB.SessionID,
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "B speaking into A's turn"}},
	}, func(acp.SessionUpdate) {}); err == nil {
		t.Error("cross-session injection must be refused (a quiet misroute is worse than a rejection)")
	}
	srv.open()
	wg.Wait()
}

// TestACPBackend_PromptDuringTurn_RejectsImageAndDocument pins the two
// payload classes that HAVE no injection channel: an image block routes
// through a vision lane and a document reference needs an upload
// round-trip, so accepting only the prose would tell the model to look at
// something it never received.
func TestACPBackend_PromptDuringTurn_RejectsImageAndDocument(t *testing.T) {
	srv := newBlockingSSE(t)
	b := injectBackend(t, srv.srv.URL)
	ns, nsErr := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if nsErr != nil {
		t.Fatal(nsErr)
	}
	sid := ns.SessionID

	var wg sync.WaitGroup
	var c updateCollector
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = b.Prompt(context.Background(), acp.PromptParams{
			SessionID: sid,
			Prompt:    []acp.ContentBlock{{Type: "text", Text: "busy"}},
		}, c.send)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		srv.mu.Lock()
		hits := srv.hits
		srv.mu.Unlock()
		if hits > 0 {
			break
		}
		if time.Now().After(deadline) {
			srv.open()
			wg.Wait()
			t.Fatal("turn never reached the upstream")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// filerefs.Detect STATS the path, so the fixture needs a real file.
	pdf := filepath.Join(t.TempDir(), "report.pdf")
	if err := os.WriteFile(pdf, []byte("%PDF-1.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		blocks []acp.ContentBlock
	}{
		{"image block", []acp.ContentBlock{
			{Type: "text", Text: "look"},
			{Type: "image", Data: "aGVsbG8=", MimeType: "image/png"},
		}},
		{"document reference", []acp.ContentBlock{
			{Type: "text", Text: "read " + pdf + " please"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := b.PromptDuringTurn(context.Background(), acp.PromptParams{
				SessionID: sid, Prompt: c.blocks,
			}, func(acp.SessionUpdate) {})
			if err == nil {
				t.Fatalf("%s must be refused (no injection channel carries it)", c.name)
			}
			if !strings.Contains(err.Error(), "between turns") {
				t.Errorf("%s: error should tell the client to retry between turns, got %v", c.name, err)
			}
		})
	}
	srv.open()
	wg.Wait()
}

// TestACPBackend_PromptDuringTurn_NoRoundRunning: with no turn in
// flight the agent's injectActive flag is false and QueueUserMessage
// reports so — the backend turns that into an error rather than a
// false success.
func TestACPBackend_PromptDuringTurn_NoRoundRunning(t *testing.T) {
	b := injectBackend(t, newBlockingSSE(t).srv.URL)
	ns, nsErr := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if nsErr != nil {
		t.Fatal(nsErr)
	}
	if _, err := b.PromptDuringTurn(context.Background(), acp.PromptParams{
		SessionID: ns.SessionID,
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "hello"}},
	}, func(acp.SessionUpdate) {}); err == nil {
		t.Fatal("injection with no running round must fail")
	}
}
