package main

// c_to53xf acceptance, at the seam where the judgement actually lives.
//
// These tests drive endCompact.maybeCompactAtProcessEnd directly — the
// function runJSON/runPrint call after their event loop and before agent_end.
// The binary-level end-to-end (real flags, real child process, JSONL on
// stdout) lives in compact_e2e_test.go.
//
// Why the direct seam matters as much as the e2e: every "must NOT compact"
// gate here is a real failure mode (a --no-save run destroying its only
// history, a cancelled run rewriting state, a child resumed from a summary
// pair immediately re-summarising itself).

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/cache"
	"github.com/whyiyhw/seek/internal/compact"
	"github.com/whyiyhw/seek/internal/hooks"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// compactFixture is one endCompact under test: a real agent against a fake
// backend, a tracker whose LAST turn sits at `used` tokens, and a real
// session store under a temp SEEK_SESSIONS_DIR.
type compactFixture struct {
	ec    endCompact
	ag    *agent.Agent
	tk    *cache.Tracker
	sess  *session.Session
	store *session.Store
	reqs  func() int32 // backend request count
	model string
	ctx   context.Context
}

// newCompactFixture wires the fixture. summarServer decides what the
// summariser call does; the fake history is 4 messages (system + u1/a1/u2)
// so the >2 gate passes.
func newCompactFixture(t *testing.T, at int, used int, srvURL string) *compactFixture {
	t.Helper()
	t.Setenv("SEEK_SESSIONS_DIR", t.TempDir())
	store, err := session.NewStore()
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	ag, err := agent.New(agent.Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srvURL)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: "sys",
		InitialMessages: []deepseek.Message{
			{Role: deepseek.RoleUser, Content: "u1"},
			{Role: deepseek.RoleAssistant, Content: "a1"},
			{Role: deepseek.RoleUser, Content: "u2"},
			{Role: deepseek.RoleAssistant, Content: "a2"},
		},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}

	tk := cache.New()
	tk.Record(deepseek.Usage{PromptTokens: used, CompletionTokens: 0}, deepseek.ModelV41Flash, 0)

	sess := session.New(deepseek.ModelV41Flash, t.TempDir(), "sys", false, false)
	sess.Messages = ag.Messages()
	if err := store.Save(sess); err != nil {
		t.Fatalf("seed session: %v", err)
	}

	return &compactFixture{
		ec:    endCompact{threshold: func(string) int { return at }},
		ag:    ag,
		tk:    tk,
		sess:  sess,
		store: store,
		model: deepseek.ModelV41Flash,
		ctx:   context.Background(),
	}
}

// run invokes the judgement.
func (f *compactFixture) run() (*session.Session, compactReport, error) {
	return f.ec.maybeCompactAtProcessEnd(f.ctx, f.ag, f.tk, f.model, f.sess, f.store)
}

// chatBackend is a fake non-streaming Chat endpoint — what Summarise hits.
// n counts requests so a test can prove the summariser was NOT called; status
// 400 scripts a hard failure; hang makes the handler SLEEP (a stalled
// upstream) for hangFor before answering nothing. The sleep is finite on
// purpose: an infinite handler would also hang httptest's Close.
type chatBackend struct {
	*httptest.Server
	n       *atomic.Int32
	hang    bool
	hangFor time.Duration
}

func newChatBackend(t *testing.T, body string, status int) *chatBackend {
	t.Helper()
	var n atomic.Int32
	b := &chatBackend{n: &n, hangFor: time.Second}
	b.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		if b.hang {
			time.Sleep(b.hangFor)
			return
		}
		if status == 0 {
			status = http.StatusOK
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(b.Server.Close)
	return b
}

func (b *chatBackend) count() int { return int(b.n.Load()) }

// preCompactRecorder is a PreCompact observer counting calls.
type preCompactRecorder struct {
	calls   int
	trigger string
}

func (p *preCompactRecorder) OnPreCompact(_ context.Context, ev hooks.PreCompactEvent) {
	p.calls++
	p.trigger = ev.Trigger
}

func newHookRegistry(t *testing.T, obs *preCompactRecorder) *hooks.Registry {
	t.Helper()
	r := hooks.NewRegistry()
	r.Register(obs)
	return r
}

// The happy path: over the trigger a compaction fires, the snapshot keeps
// the full history, the child holds exactly the bootstrap pair, and the
// returned child is what the run continues on.
func TestProcessEndCompact_FiresOverThreshold(t *testing.T) {
	srv := newChatBackend(t, `{
	  "id":"x","model":"deepseek-v4.1-flash",
	  "choices":[{"index":0,"message":{"role":"assistant","content":"SUMMARY"},"finish_reason":"stop"}],
	  "usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}
	}`, 0)
	f := newCompactFixture(t, 5000, 5000, srv.URL)

	child, rep, err := f.run()
	if err != nil {
		t.Fatalf("compaction failed: %v", err)
	}
	if child == nil {
		t.Fatal("no compaction fired at the trigger")
	}
	if rep.SnapshotID != f.sess.ID || rep.ChildID != child.ID {
		t.Errorf("report ids = %+v, want snapshot=%s child=%s", rep, f.sess.ID, child.ID)
	}

	// Snapshot: full history.
	snap, err := f.store.Load(f.sess.ID)
	if err != nil {
		t.Fatalf("load snapshot: %v", err)
	}
	if got := len(snap.Messages); got != 5 {
		t.Errorf("snapshot messages = %d, want 5 (system + 4)", got)
	}
	// Child: the summary pair.
	loaded, err := f.store.Load(child.ID)
	if err != nil {
		t.Fatalf("load child: %v", err)
	}
	if got := len(loaded.Messages); got != 2 {
		t.Errorf("child messages = %d, want 2 — this is what makes the NEXT run's trigger unreachable", got)
	}
	if !strings.HasPrefix(loaded.Messages[0].Content, "Here is a summary of our earlier conversation") {
		t.Errorf("child user turn = %q", loaded.Messages[0].Content[:60])
	}
	if loaded.ParentID != snap.ID {
		t.Errorf("child.ParentID = %q, want %q", loaded.ParentID, snap.ID)
	}
}

// Under the trigger nothing fires — and critically, the backend sees no
// extra request (proving the summariser was never called).
func TestProcessEndCompact_QuietUnderThreshold(t *testing.T) {
	srv := newChatBackend(t, `{
	  "choices":[{"index":0,"message":{"role":"assistant","content":"SUMMARY"},"finish_reason":"stop"}],
	  "usage":{"prompt_tokens":10,"completion_tokens":3}
	}`, 0)
	f := newCompactFixture(t, 5000, 4999, srv.URL)

	child, _, err := f.run()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if child != nil {
		t.Fatal("compacted below the trigger")
	}
	if n := srv.count(); n != 0 {
		t.Errorf("backend served %d request(s) — the summariser ran though nothing should have fired", n)
	}
	if len(f.ag.Messages()) != 5 {
		t.Error("agent history was rewritten though nothing fired")
	}
}

// --no-save: no snapshot, so no compaction, and the agent history is
// untouched. The session is nil in that lane, which is the same gate.
func TestProcessEndCompact_NoSaveNeverFires(t *testing.T) {
	srv := newChatBackend(t, `{}`, 0)
	f := newCompactFixture(t, 5000, 5000, srv.URL)
	f.ec.noSave = true
	if child, _, _ := f.run(); child != nil {
		t.Fatal("compacted under --no-save")
	}
	if n := srv.count(); n != 0 {
		t.Error("the summariser ran under --no-save")
	}

	// The other --no-save shape: session/store nil.
	f2 := newCompactFixture(t, 5000, 5000, srv.URL)
	f2.sess = nil
	if child, _, _ := f2.run(); child != nil {
		t.Fatal("compacted with no session to snapshot")
	}
}

// A cancelled run must never rewrite history — the answer never landed.
func TestProcessEndCompact_CancelledContextIsInert(t *testing.T) {
	srv := newChatBackend(t, `{
	  "choices":[{"index":0,"message":{"role":"assistant","content":"SUMMARY"},"finish_reason":"stop"}],
	  "usage":{"prompt_tokens":10,"completion_tokens":3}
	}`, 0)
	f := newCompactFixture(t, 5000, 5000, srv.URL)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.ctx = ctx

	if child, _, err := f.run(); err != nil || child != nil {
		t.Fatalf("a cancelled run compacted: child=%v err=%v", child, err)
	}
	if n := srv.count(); n != 0 {
		t.Error("summariser ran on a cancelled run")
	}
}

// A short history (≤2 messages) is nothing to summarise — the gate the TUI
// has, same number.
func TestProcessEndCompact_SkipsShortHistory(t *testing.T) {
	srv := newChatBackend(t, `{}`, 0)
	ag, err := agent.New(agent.Config{
		Client:          deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:           deepseek.ModelV41Flash,
		InitialMessages: []deepseek.Message{{Role: deepseek.RoleUser, Content: "only"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SEEK_SESSIONS_DIR", t.TempDir())
	store, _ := session.NewStore()
	sess := session.New(deepseek.ModelV41Flash, "/tmp", "", false, false)
	tk := cache.New()
	tk.Record(deepseek.Usage{PromptTokens: 9000}, deepseek.ModelV41Flash, 0)

	if child, _, _ := (endCompact{threshold: func(string) int { return 1000 }}).maybeCompactAtProcessEnd(
		context.Background(), ag, tk, deepseek.ModelV41Flash, sess, store); child != nil {
		t.Fatal("compacted a two-message history")
	}
	if n := srv.count(); n != 0 {
		t.Error("summariser ran on a two-message history")
	}
}

// Summariser 400: session unchanged, error returned (the caller warns and
// keeps the exit code). This is the (e) acceptance's spine.
func TestProcessEndCompact_SummariserFailureLeavesSessionAlone(t *testing.T) {
	srv := newChatBackend(t, `bad request`, 400)
	f := newCompactFixture(t, 5000, 5000, srv.URL)

	before := f.ag.Messages()
	child, _, err := f.run()
	if err == nil {
		t.Fatal("expected the summariser 400 to surface")
	}
	if child != nil {
		t.Fatal("a failed summariser must not yield a child session")
	}
	if len(f.ag.Messages()) != len(before) {
		t.Fatal("agent history changed despite the summariser failing")
	}
	// The snapshot session must still be exactly what was seeded.
	loaded, lerr := f.store.Load(f.sess.ID)
	if lerr != nil {
		t.Fatalf("load: %v", lerr)
	}
	if len(loaded.Messages) != 5 {
		t.Errorf("session messages = %d after a failed compaction, want the untouched 5", len(loaded.Messages))
	}
}

// A 200 whose summary is blank is a failure, not a compaction: no snapshot
// write, no fork, the agent untouched, an error the caller warns with.
func TestProcessEndCompact_BlankSummaryLeavesSessionAlone(t *testing.T) {
	srv := newChatBackend(t, `{
	  "choices":[{"index":0,"message":{"role":"assistant","content":" \n"},"finish_reason":"stop"}],
	  "usage":{"prompt_tokens":10,"completion_tokens":1}
	}`, 0)
	f := newCompactFixture(t, 5000, 5000, srv.URL)

	before := f.ag.Messages()
	child, _, err := f.run()
	if !errors.Is(err, compact.ErrEmptySummary) || child != nil {
		t.Fatalf("run = (%v, %v), want (nil, ErrEmptySummary)", child, err)
	}
	if len(f.ag.Messages()) != len(before) {
		t.Fatal("agent history changed on a blank summary")
	}
	loaded, lerr := f.store.Load(f.sess.ID)
	if lerr != nil {
		t.Fatalf("load: %v", lerr)
	}
	if len(loaded.Messages) != 5 {
		t.Errorf("session messages = %d after a blank summary, want the untouched 5", len(loaded.Messages))
	}
}

// The 60s ceiling is a real bound, not decoration: a stalled backend turns
// into a returned error inside the ceiling instead of a hung process.
func TestProcessEndCompact_SummariserTimesOut(t *testing.T) {
	srv := newChatBackend(t, `{}`, 0)
	srv.hang = true
	f := newCompactFixture(t, 5000, 5000, srv.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	f.ctx = ctx
	start := time.Now()
	child, _, err := f.run()
	if child != nil || err == nil {
		t.Fatalf("a stalled summariser must fail cleanly: child=%v err=%v", child, err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %s — the ceiling did not bound the call", d)
	}
}

// Progress reporter gate: a store that cannot be written surfaces as an error (the
// caller warns). The agent still holds the summary pair, because the
// snapshot landed before the fork — that asymmetry is intentional.
func TestProcessEndCompact_StoreFailureSurfaces(t *testing.T) {
	srv := newChatBackend(t, `{
	  "choices":[{"index":0,"message":{"role":"assistant","content":"S"},"finish_reason":"stop"}],
	  "usage":{"prompt_tokens":1,"completion_tokens":1}
	}`, 0)
	f := newCompactFixture(t, 5000, 5000, srv.URL)
	// A regular FILE where the store dir must be fails SaveTo's MkdirAll on
	// all three OSes; chmod 0500 does not stop writes on Windows.
	dir := f.store.Dir()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}

	child, _, err := f.run()
	if err == nil {
		t.Fatal("expected the unwritable store to surface")
	}
	if child != nil {
		t.Error("a failed snapshot must not produce a child")
	}
	if len(f.ag.Messages()) != 5 {
		t.Error("agent reset despite the snapshot failing — history would be lost")
	}
}

// A PreCompact hook observer sees the auto trigger, exactly once.
func TestProcessEndCompact_FiresPreCompactHook(t *testing.T) {
	srv := newChatBackend(t, `{
	  "choices":[{"index":0,"message":{"role":"assistant","content":"S"},"finish_reason":"stop"}],
	  "usage":{"prompt_tokens":1,"completion_tokens":1}
	}`, 0)
	f := newCompactFixture(t, 5000, 5000, srv.URL)
	rec := &preCompactRecorder{}
	f.ec.hooks = newHookRegistry(t, rec)
	if _, _, err := f.run(); err != nil {
		t.Fatalf("compact: %v", err)
	}
	if rec.calls != 1 || rec.trigger != "auto" {
		t.Errorf("PreCompact = %d call(s) trigger %q, want 1 / auto", rec.calls, rec.trigger)
	}
}

// errors.Is pass-through: the warning line names the cause, so a log reader
// can tell a 400 from a timeout.
func TestWarnCompactFailure_NamesTheCause(t *testing.T) {
	var buf strings.Builder
	warnCompactFailureTo(&buf, errors.New("summariser 400"))
	if !strings.Contains(buf.String(), "summariser 400") {
		t.Errorf("warning does not name the cause: %q", buf.String())
	}
	if strings.Count(buf.String(), "\n") != 1 {
		t.Errorf("warning must be ONE line, got %q", buf.String())
	}
}
