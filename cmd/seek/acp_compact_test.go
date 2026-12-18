package main

// ACP-lane auto-compact (acp_compact.go): in place, synchronous, inside the
// turn. In-process against the REAL acpBackend (agent + fake upstream +
// session store), like acp_multi_test.go. Every "must not compact" case is a
// real failure mode: a --no-save run losing its only history, a cancel or a
// failed summary rewriting state, a concurrent session/new tearing the slot.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/compact"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// compactUpstream answers streaming requests (model turns) with "ack" and a
// usage of 5000 prompt tokens, and non-streaming requests (the summariser)
// per mode: "ok" → SUMMARY, "fail" → HTTP 400, "hang" → blocks until the
// request ctx dies (or 5s). summarised signals each summariser arrival.
type compactUpstream struct {
	*httptest.Server
	mode       atomic.Value // string
	summaries  atomic.Int32
	summarised chan struct{}
	release    chan struct{} // "gate" mode: closed by the test to let the summary through
}

func newCompactUpstream(t *testing.T) *compactUpstream {
	t.Helper()
	u := &compactUpstream{summarised: make(chan struct{}, 8), release: make(chan struct{})}
	u.mode.Store("ok")
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"stream":true`) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"ack"},"finish_reason":null}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5000,"completion_tokens":2}}`+"\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		u.summaries.Add(1)
		u.summarised <- struct{}{}
		switch u.mode.Load().(string) {
		case "corrupt": // a truncated body: malformed JSON from upstream
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"x","choices":[{"index":0,"message":{"role":"assis`)
		case "empty": // 200 with a blank summary
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"x","model":"deepseek-v4.1-flash",
			  "choices":[{"index":0,"message":{"role":"assistant","content":"  \n"},"finish_reason":"stop"}],
			  "usage":{"prompt_tokens":10,"completion_tokens":1,"total_tokens":11}}`)
		case "gate": // hold the summary until the test releases it, then answer ok
			select {
			case <-u.release:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"x","model":"deepseek-v4.1-flash",
			  "choices":[{"index":0,"message":{"role":"assistant","content":"SUMMARY"},"finish_reason":"stop"}],
			  "usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`)
		case "fail":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"scripted failure"}}`)
		case "hang":
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"x","model":"deepseek-v4.1-flash",
			  "choices":[{"index":0,"message":{"role":"assistant","content":"SUMMARY"},"finish_reason":"stop"}],
			  "usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`)
		}
	}))
	t.Cleanup(u.Server.Close)
	return u
}

// compactBackend is multiBackend with the trigger set to at, one session
// opened, and a recorder for every update the lane sends.
type compactRec struct {
	mu  sync.Mutex
	ups []acp.SessionUpdate
}

func (r *compactRec) send(u acp.SessionUpdate) {
	r.mu.Lock()
	r.ups = append(r.ups, u)
	r.mu.Unlock()
}

// thoughts returns the agent_thought_chunk texts sent so far.
func (r *compactRec) thoughts() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, u := range r.ups {
		m, ok := u.Update.(map[string]any)
		if !ok || m["sessionUpdate"] != "agent_thought_chunk" {
			continue
		}
		if c, ok := m["content"].(map[string]any); ok {
			out = append(out, c["text"].(string))
		}
	}
	return out
}

func hasThought(r *compactRec, prefix string) bool {
	for _, s := range r.thoughts() {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func thoughtContains(r *compactRec, sub string) bool {
	for _, s := range r.thoughts() {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func compactBackend(t *testing.T, up *compactUpstream, at int) (*acpBackend, string) {
	t.Helper()
	b := multiBackend(t, up.URL)
	b.autoCompactAt = func(string) int { return at }
	res, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	return b, res.SessionID
}

func promptRec(ctx context.Context, t *testing.T, b *acpBackend, sid, text string, rec *compactRec) acp.PromptResult {
	t.Helper()
	res, err := b.Prompt(ctx, acp.PromptParams{
		SessionID: sid,
		Prompt:    []acp.ContentBlock{{Type: "text", Text: text}},
	}, rec.send)
	if err != nil {
		t.Fatalf("prompt %q: %v", text, err)
	}
	return res
}

// transcripts counts the session files in the store.
func transcripts(t *testing.T, b *acpBackend) int {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(b.store.Dir(), "*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return len(m)
}

// Over the trigger: the turn still ends normally, the client-held id keeps
// the conversation (bootstrap pair), the archive holds the full history,
// and the next prompt continues on the SAME id from the summary.
func TestACPAutoCompact_InPlaceKeepsSessionID(t *testing.T) {
	up := newCompactUpstream(t)
	b, sid := compactBackend(t, up, 1000)
	rec := &compactRec{}

	if res := promptRec(context.Background(), t, b, sid, "hello", rec); res.StopReason != acp.StopEndTurn {
		t.Fatalf("stopReason = %q, want end_turn", res.StopReason)
	}
	if up.summaries.Load() != 1 {
		t.Fatalf("summariser called %d times, want 1", up.summaries.Load())
	}
	if b.sess.ID != sid {
		t.Fatalf("live session id moved %s → %s", sid, b.sess.ID)
	}
	live, err := b.store.Load(sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(live.Messages) != 2 || live.Messages[0].Content != compact.BootstrapUserPrefix+"SUMMARY" {
		t.Fatalf("live transcript = %+v, want the bootstrap pair", live.Messages)
	}
	if live.ParentID == "" {
		t.Fatal("live ParentID empty, want the archive id")
	}
	archive, err := b.store.Load(live.ParentID)
	if err != nil {
		t.Fatalf("load archive: %v", err)
	}
	if !hasUser(archive, "hello") {
		t.Fatalf("archive lost the pre-compact history: %v", userTexts(archive))
	}
	if !hasThought(rec, "Context reached 5002 tokens") || !hasThought(rec, "Context compacted") {
		t.Fatalf("thought notices = %q, want the start and done notices", rec.thoughts())
	}
	// The done notice must say the turn is over: rendered below the answer,
	// anything vaguer reads as "interrupted, will resume" (2026-12-18).
	if !thoughtContains(rec, "This turn is finished") {
		t.Fatalf("thought notices = %q, want the done notice to say the turn is finished", rec.thoughts())
	}
	// The termination frame is still the last update ahead of the response.
	rec.mu.Lock()
	lastUp := rec.ups[len(rec.ups)-1]
	rec.mu.Unlock()
	if m, ok := lastUp.Update.(map[string]any); ok && m["sessionUpdate"] == "agent_thought_chunk" {
		t.Fatal("a compaction notice was sent after the termination frame")
	}

	// Next turn: same id, continues from the summary pair.
	b.autoCompactAt = func(string) int { return 0 }
	promptRec(context.Background(), t, b, sid, "next", &compactRec{})
	again, err := b.store.Load(sid)
	if err != nil {
		t.Fatal(err)
	}
	var users []string
	for _, m := range again.Messages {
		if m.Role == deepseek.RoleUser {
			users = append(users, m.Content)
		}
	}
	if len(users) != 2 || !strings.HasPrefix(users[0], compact.BootstrapUserPrefix) || !strings.HasPrefix(users[1], "next") {
		t.Fatalf("second turn users = %q, want [bootstrap, next]", users)
	}
	if again.ParentID != live.ParentID {
		t.Errorf("ParentID changed on a plain turn: %q → %q", live.ParentID, again.ParentID)
	}
}

// Under the trigger, with the feature off, and under --no-save: no
// summariser call, no archive.
func TestACPAutoCompact_GatesDoNotFire(t *testing.T) {
	t.Run("below trigger", func(t *testing.T) {
		up := newCompactUpstream(t)
		b, sid := compactBackend(t, up, 100000)
		promptRec(context.Background(), t, b, sid, "hello", &compactRec{})
		if up.summaries.Load() != 0 || transcripts(t, b) != 1 {
			t.Fatalf("summaries=%d transcripts=%d, want 0 and 1", up.summaries.Load(), transcripts(t, b))
		}
	})
	t.Run("configured off (resolver answers 0)", func(t *testing.T) {
		up := newCompactUpstream(t)
		b, sid := compactBackend(t, up, 0)
		promptRec(context.Background(), t, b, sid, "hello", &compactRec{})
		if up.summaries.Load() != 0 {
			t.Fatalf("summariser called with auto_compact off")
		}
	})
	t.Run("no resolver wired", func(t *testing.T) {
		up := newCompactUpstream(t)
		b, sid := compactBackend(t, up, 1000)
		b.autoCompactAt = nil
		promptRec(context.Background(), t, b, sid, "hello", &compactRec{})
		if up.summaries.Load() != 0 {
			t.Fatalf("summariser called with no resolver")
		}
	})
	t.Run("no-save", func(t *testing.T) {
		up := newCompactUpstream(t)
		b := multiBackend(t, up.URL)
		b.sess, b.store = nil, nil
		b.autoCompactAt = func(string) int { return 1000 }
		promptRec(context.Background(), t, b, "anything", "hello", &compactRec{})
		if up.summaries.Load() != 0 {
			t.Fatal("compacted under --no-save: no snapshot means no way back")
		}
	})
}

// A failed, malformed or blank summary leaves the session exactly as the
// turn saved it; the turn itself still completes.
func TestACPAutoCompact_SummaryFailureLeavesSessionUnchanged(t *testing.T) {
	for _, mode := range []string{"fail", "corrupt", "empty"} {
		t.Run(mode, func(t *testing.T) { summaryFailureCase(t, mode) })
	}
}

func summaryFailureCase(t *testing.T, mode string) {
	up := newCompactUpstream(t)
	up.mode.Store(mode)
	b, sid := compactBackend(t, up, 1000)
	rec := &compactRec{}

	if res := promptRec(context.Background(), t, b, sid, "hello", rec); res.StopReason != acp.StopEndTurn {
		t.Fatalf("stopReason = %q, want end_turn", res.StopReason)
	}
	got, err := b.store.Load(sid)
	if err != nil {
		t.Fatal(err)
	}
	if !hasUser(got, "hello") || got.ParentID != "" {
		t.Fatalf("session changed after a failed summary: parent=%q users=%q", got.ParentID, userTexts(got))
	}
	if transcripts(t, b) != 1 {
		t.Fatalf("%d transcripts, want 1 (no archive)", transcripts(t, b))
	}
	if !hasThought(rec, "Auto-compact failed") {
		t.Fatalf("thoughts = %q, want the failure notice", rec.thoughts())
	}
	if !hasUser(b.sess, "hello") {
		t.Fatal("agent-side session slot lost its history after a failed summary")
	}
}

// session/cancel while the summariser is in flight: the turn answers
// cancelled, and nothing is rewritten.
func TestACPAutoCompact_CancelDuringSummaryLeavesSessionUnchanged(t *testing.T) {
	up := newCompactUpstream(t)
	up.mode.Store("hang")
	b, sid := compactBackend(t, up, 1000)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-up.summarised
		cancel()
	}()

	res := promptRec(ctx, t, b, sid, "hello", &compactRec{})
	if res.StopReason != acp.StopCancelled {
		t.Fatalf("stopReason = %q, want cancelled", res.StopReason)
	}
	got, err := b.store.Load(sid)
	if err != nil {
		t.Fatal(err)
	}
	if !hasUser(got, "hello") || got.ParentID != "" || transcripts(t, b) != 1 {
		t.Fatalf("cancelled compaction rewrote state: parent=%q transcripts=%d", got.ParentID, transcripts(t, b))
	}
	msgs := b.ag.Messages()
	if len(msgs) < 2 || strings.HasPrefix(msgs[1].Content, compact.BootstrapUserPrefix) {
		t.Fatal("agent history was reset by a cancelled compaction")
	}
}

// session/new runs in the read loop WITHOUT the turn gate. A FIRST
// session/new (a prompt ran bare before any session existed) writes the
// live slot's CWD; landing while the summary is in flight, that write must
// survive the compaction. The summary is held at a gate so this interleave
// is deterministic, and -race watches the slot traffic. (The narrower
// window — session/new landing during InPlace's own disk writes — is what
// the field-wise write-back in maybeAutoCompact guards; it has no seam to
// hold it open from a test.)
func TestACPAutoCompact_FirstNewSessionDuringSummaryKeepsCWD(t *testing.T) {
	up := newCompactUpstream(t)
	up.mode.Store("gate")
	b := multiBackend(t, up.URL)
	b.autoCompactAt = func(string) int { return 1000 }
	dir := multiDir(t)

	done := make(chan acp.PromptResult, 1)
	go func() {
		res, err := b.Prompt(context.Background(), acp.PromptParams{
			SessionID: "bare",
			Prompt:    []acp.ContentBlock{{Type: "text", Text: "hello"}},
		}, func(acp.SessionUpdate) {})
		if err != nil {
			t.Errorf("prompt: %v", err)
		}
		done <- res
	}()
	<-up.summarised
	if _, err := b.NewSession(acp.NewSessionParams{Cwd: dir}); err != nil {
		t.Fatalf("session/new during compaction: %v", err)
	}
	close(up.release)
	<-done

	b.mu.Lock()
	cwd, msgs, parent := b.sess.CWD, b.sess.Messages, b.sess.ParentID
	b.mu.Unlock()
	if cwd != dir {
		t.Fatalf("slot CWD = %q, want session/new's %q — the compaction write-back clobbered it", cwd, dir)
	}
	if parent == "" || len(msgs) != 2 || !strings.HasPrefix(msgs[0].Content, compact.BootstrapUserPrefix) {
		t.Fatalf("slot not compacted: parent=%q msgs=%d", parent, len(msgs))
	}
}

// The point of compacting in place: after a restart, session/load of the
// SAME id brings back the compacted conversation, not the full history.
func TestACPAutoCompact_LoadAfterCompactionResumesSummary(t *testing.T) {
	up := newCompactUpstream(t)
	b, sid := compactBackend(t, up, 1000)
	promptRec(context.Background(), t, b, sid, "hello", &compactRec{})

	// A fresh process: new backend on the same store.
	b2 := multiBackend(t, up.URL)
	b2.store = b.store
	if _, err := b2.LoadSession(acp.LoadSessionParams{SessionID: sid}, func(acp.SessionUpdate) {}); err != nil {
		t.Fatalf("session/load after compaction: %v", err)
	}
	hist := b2.ag.Messages()
	if len(hist) != 3 || hist[1].Content != compact.BootstrapUserPrefix+"SUMMARY" || hist[2].Content != compact.BootstrapAssistantContent() {
		t.Fatalf("loaded history = %+v, want [system, bootstrap pair]", hist)
	}
	if b2.sess.ID != sid || b2.sess.ParentID == "" {
		t.Fatalf("loaded session id=%q parent=%q, want %q and the archive", b2.sess.ID, b2.sess.ParentID, sid)
	}
}

// The resolver reads the same config + env override as the other lanes.
func TestACPAutoCompactAt_ReadsEnvOverride(t *testing.T) {
	t.Setenv("SEEK_HOME", t.TempDir())
	t.Setenv("SEEK_AUTO_COMPACT", "350000")
	if got := acpAutoCompactAt()(deepseek.ModelV41Flash); got != 350000 {
		t.Fatalf("threshold = %d, want 350000", got)
	}
	t.Setenv("SEEK_AUTO_COMPACT", "off")
	if got := acpAutoCompactAt()(deepseek.ModelV41Flash); got != 0 {
		t.Fatalf("threshold with off = %d, want 0", got)
	}
}
