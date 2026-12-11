package main

// session/load of a transcript whose cwd no longer exists (Paseo
// resuming an archived agent whose worktree was deleted): the history
// must still replay, and the session must never run somewhere else.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// countingSSE is multiSSE plus a request counter, so a refused prompt
// can prove it never reached the upstream.
func countingSSE(t *testing.T) (*httptest.Server, *int64) {
	t.Helper()
	var n int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&n, 1)
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"ack"},"finish_reason":null}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

// storeGoneSession saves a two-message transcript whose cwd is a
// directory that does not exist.
func storeGoneSession(t *testing.T, b *acpBackend) (*session.Session, string) {
	t.Helper()
	gone := filepath.Join(multiDir(t), "deleted-worktree")
	stored := session.New(deepseek.ModelV41Flash, gone, "sys", false, false)
	stored.Messages = []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "old question"},
		{Role: deepseek.RoleAssistant, Content: "old answer"},
	}
	if err := b.store.Save(stored); err != nil {
		t.Fatal(err)
	}
	return stored, gone
}

func TestACPBackend_LoadSession_MissingCwd_ReplaysAndRefusesPrompt(t *testing.T) {
	srv, reqs := countingSSE(t)
	b := multiBackend(t, srv.URL)
	stored, gone := storeGoneSession(t, b)
	wdBefore := mustGetwd(t)
	polBefore := b.policy.Cwd()

	var replayed []acp.SessionUpdate
	if _, err := b.LoadSession(acp.LoadSessionParams{SessionID: stored.ID, Cwd: gone}, func(u acp.SessionUpdate) {
		replayed = append(replayed, u)
	}); err != nil {
		t.Fatalf("load with a vanished cwd must degrade, not fail: %v", err)
	}
	if len(replayed) != 2 {
		t.Fatalf("replayed %d updates, want 2", len(replayed))
	}
	// Nothing in the shared machine moved.
	if got := mustGetwd(t); got != wdBefore {
		t.Fatalf("process cwd moved to %q", got)
	}
	if got := b.policy.Cwd(); got != polBefore {
		t.Fatalf("policy re-anchored to %q", got)
	}
	b.mu.Lock()
	inst, st := b.installed, b.sessions[stored.ID]
	b.mu.Unlock()
	if inst != nil {
		t.Fatalf("a cwd-gone session must not be installed, got %q", inst.id)
	}
	if st == nil || !st.cwdGone {
		t.Fatalf("session not recorded as cwd-gone: %+v", st)
	}

	var frames []acp.SessionUpdate
	_, err := b.Prompt(context.Background(), acp.PromptParams{
		SessionID: stored.ID,
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "continue"}},
	}, func(u acp.SessionUpdate) { frames = append(frames, u) })
	if !errors.Is(err, acp.ErrCwdGone) {
		t.Fatalf("prompt err = %v, want ErrCwdGone", err)
	}
	if !strings.Contains(err.Error(), gone) || !strings.Contains(err.Error(), "no longer exists") {
		t.Fatalf("error must name the dir and say it is gone: %v", err)
	}
	if n := atomic.LoadInt64(reqs); n != 0 {
		t.Fatalf("refused prompt reached the upstream %d time(s)", n)
	}
	if got := mustGetwd(t); got != wdBefore {
		t.Fatalf("refused prompt moved the process cwd to %q", got)
	}
	if len(frames) != 1 {
		t.Fatalf("want exactly one termination frame, got %d", len(frames))
	}
	if len(st.sess.Messages) != 2 {
		t.Fatalf("refused prompt mutated the transcript: %d messages", len(st.sess.Messages))
	}
}

// Restoring the directory revives the session: the next prompt anchors
// there and runs normally.
func TestACPBackend_LoadSession_MissingCwd_RevivesWhenDirReturns(t *testing.T) {
	srv, _ := countingSSE(t)
	b := multiBackend(t, srv.URL)
	stored, gone := storeGoneSession(t, b)
	if _, err := b.LoadSession(acp.LoadSessionParams{SessionID: stored.ID, Cwd: gone}, func(acp.SessionUpdate) {}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	runPrompt(t, b, stored.ID, "back again")
	if got := b.policy.Cwd(); got != gone {
		t.Fatalf("policy cwd = %q, want %q", got, gone)
	}
	if !hasUser(b.sessions[stored.ID].sess, "old question") || !hasUser(b.sessions[stored.ID].sess, "back again") {
		t.Fatalf("history = %q", userTexts(b.sessions[stored.ID].sess))
	}
}

// A cwd that is a file is as gone as a deleted dir.
func TestACPBackend_LoadSession_CwdIsFile_Degrades(t *testing.T) {
	b := multiBackend(t, multiSSE(t).URL)
	f := filepath.Join(multiDir(t), "file")
	if err := os.WriteFile(f, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	stored := session.New(deepseek.ModelV41Flash, f, "sys", false, false)
	stored.Messages = []deepseek.Message{{Role: deepseek.RoleUser, Content: "q"}}
	if err := b.store.Save(stored); err != nil {
		t.Fatal(err)
	}
	if _, err := b.LoadSession(acp.LoadSessionParams{SessionID: stored.ID, Cwd: f}, func(acp.SessionUpdate) {}); err != nil {
		t.Fatalf("load: %v", err)
	}
	if !b.sessions[stored.ID].cwdGone {
		t.Fatal("file-as-cwd not treated as gone")
	}
}

// Normal load is unchanged: installed, anchored, not cwd-gone.
func TestACPBackend_LoadSession_ExistingCwd_Unchanged(t *testing.T) {
	b := multiBackend(t, multiSSE(t).URL)
	dir := multiDir(t)
	stored := session.New(deepseek.ModelV41Flash, dir, "sys", false, false)
	stored.Messages = []deepseek.Message{{Role: deepseek.RoleUser, Content: "q"}}
	if err := b.store.Save(stored); err != nil {
		t.Fatal(err)
	}
	if _, err := b.LoadSession(acp.LoadSessionParams{SessionID: stored.ID, Cwd: dir}, func(acp.SessionUpdate) {}); err != nil {
		t.Fatal(err)
	}
	if b.installed == nil || b.installed.id != stored.ID || b.installed.cwdGone {
		t.Fatalf("installed = %+v", b.installed)
	}
	if got := mustGetwd(t); got != dir {
		t.Fatalf("process cwd = %q, want %q", got, dir)
	}
	runPrompt(t, b, stored.ID, "go on")
}

// Over the wire: load answers a result, the prompt answers a JSON-RPC
// error whose message tells the client why.
func TestACPWire_LoadMissingCwd_PromptGetsJSONRPCError(t *testing.T) {
	srv, _ := countingSSE(t)
	b := multiBackend(t, srv.URL)
	stored, gone := storeGoneSession(t, b)

	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	server := acp.NewServer(c2sR, s2cW, b)
	go func() { _ = server.Serve(ctx) }()
	t.Cleanup(func() { cancel(); c2sW.Close(); s2cW.Close() })
	enc, dec := json.NewEncoder(c2sW), json.NewDecoder(s2cR)

	type frame struct {
		ID     *int            `json:"id"`
		Method string          `json:"method"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	// One reader drains s2c for the whole test: the server writes
	// post-response notifications (SessionStarter's available_commands_update)
	// on its read loop, so a reader that stops after a response blocks that
	// loop on the unbuffered pipe — and the next request's write with it.
	responses := make(chan frame, 16)
	go func() {
		defer close(responses)
		for {
			var f frame
			if err := dec.Decode(&f); err != nil {
				return
			}
			if f.ID != nil && f.Method == "" {
				responses <- f
			}
		}
	}()
	await := func(id int) frame {
		t.Helper()
		select {
		case f, ok := <-responses:
			if ok && (f.ID == nil || *f.ID != id) {
				t.Fatalf("response %d arrived while awaiting %d", *f.ID, id)
			}
			if !ok {
				t.Fatalf("stream closed before response %d", id)
			}
			return f
		case <-time.After(10 * time.Second):
			t.Fatalf("no response %d", id)
		}
		return frame{}
	}
	send := func(id int, method string, params any) {
		t.Helper()
		if err := enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
	}

	send(1, "session/load", map[string]any{"sessionId": stored.ID, "cwd": gone, "mcpServers": []any{}})
	if f := await(1); f.Error != nil {
		t.Fatalf("session/load error: %+v", f.Error)
	}
	send(2, "session/prompt", map[string]any{"sessionId": stored.ID, "prompt": []any{map[string]any{"type": "text", "text": "hi"}}})
	f := await(2)
	if f.Error == nil {
		t.Fatalf("prompt on a cwd-gone session must be a JSON-RPC error, got result %s", f.Result)
	}
	if !strings.Contains(f.Error.Message, "no longer exists") || !strings.Contains(f.Error.Message, gone) {
		t.Fatalf("error message unclear: %+v", f.Error)
	}
}

func TestStartDirMismatchWarning(t *testing.T) {
	a, b := multiDir(t), multiDir(t)
	if w := acp.StartDirMismatch(a, b); !strings.Contains(w, "acp: WARNING session cwd") || !strings.Contains(w, a) {
		t.Fatalf("different dirs must warn, got %q", w)
	}
	if w := acp.StartDirMismatch(a, a); w != "" {
		t.Fatalf("same dir warned: %q", w)
	}
	if w := acp.StartDirMismatch("", b); w != "" {
		t.Fatalf("unknown start dir warned: %q", w)
	}
	// A symlinked spelling of the same dir (the /tmp vs /private/tmp
	// case on macOS) must not warn, in either direction.
	link := filepath.Join(multiDir(t), "link")
	if err := os.Symlink(a, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	if w := acp.StartDirMismatch(link, a); w != "" {
		t.Fatalf("symlinked start dir warned: %q", w)
	}
	if w := acp.StartDirMismatch(a, link+string(filepath.Separator)); w != "" {
		t.Fatalf("symlinked session cwd warned: %q", w)
	}
}

func TestStartDirMismatch_DarwinTmpAlias(t *testing.T) {
	if fi, err := os.Lstat("/tmp"); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Skip("/tmp is not a symlink here")
	}
	if w := acp.StartDirMismatch("/tmp", "/private/tmp"); w != "" {
		t.Fatalf("/tmp vs /private/tmp warned: %q", w)
	}
}

// The warning is a session/new (and session/load) event, not a per-turn
// one: two turns after one new → one warning line.
func TestACPBackend_NewSession_WarnsOnceOnStartDirMismatch(t *testing.T) {
	b := multiBackend(t, multiSSE(t).URL)
	b.startDir = multiDir(t)
	dir := multiDir(t)
	out := captureStderr(t, func() {
		res, err := b.NewSession(acp.NewSessionParams{Cwd: dir})
		if err != nil {
			t.Fatal(err)
		}
		runPrompt(t, b, res.SessionID, "one")
		runPrompt(t, b, res.SessionID, "two")
	})
	if n := strings.Count(out, "acp: WARNING session cwd"); n != 1 {
		t.Fatalf("want 1 warning, got %d:\n%s", n, out)
	}
	// Same dir → silent.
	b2 := multiBackend(t, multiSSE(t).URL)
	b2.startDir = dir
	out = captureStderr(t, func() {
		if _, err := b2.NewSession(acp.NewSessionParams{Cwd: dir}); err != nil {
			t.Fatal(err)
		}
	})
	if strings.Contains(out, "WARNING") {
		t.Fatalf("matching start dir warned:\n%s", out)
	}
}

// Concurrent prompts on a cwd-gone session while the directory comes
// back: each either refuses with ErrCwdGone or runs in the restored
// dir — never anywhere else — and the flag flip is race-free (-race).
func TestACPBackend_CwdGone_ConcurrentPromptsRaceFree(t *testing.T) {
	srv, _ := countingSSE(t)
	b := multiBackend(t, srv.URL)
	stored, gone := storeGoneSession(t, b)
	if _, err := b.LoadSession(acp.LoadSessionParams{SessionID: stored.ID, Cwd: gone}, func(acp.SessionUpdate) {}); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() {
			_, err := b.Prompt(context.Background(), acp.PromptParams{
				SessionID: stored.ID,
				Prompt:    []acp.ContentBlock{{Type: "text", Text: "x"}},
			}, func(acp.SessionUpdate) {})
			errs <- err
		}()
		if i == 3 {
			if err := os.Mkdir(gone, 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := 0; i < 8; i++ {
		if err := <-errs; err != nil && !errors.Is(err, acp.ErrCwdGone) {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if got := mustGetwd(t); got != gone && b.installed != nil {
		t.Fatalf("a turn ran outside the restored dir: cwd %q", got)
	}
}

// A detached (cwd-gone) load follows the normal effort rule: an empty
// saved effort keeps the process default and a saved one wins. Without
// it the session carried "" — which activate hands to the agent as
// effort OFF once the directory comes back (c_zbxkgu × c_7sqwnr merge).
func TestACPBackend_LoadSession_MissingCwd_KeepsEffort(t *testing.T) {
	for _, tc := range []struct{ saved, def, want string }{
		{"", "max", "max"},
		{"high", "max", "high"},
	} {
		b := multiBackend(t, multiSSE(t).URL)
		b.effortDefault = tc.def
		gone := filepath.Join(t.TempDir(), "deleted-worktree")
		stored := session.New(deepseek.ModelV41Flash, gone, "sys", false, false)
		stored.Effort = tc.saved
		stored.Messages = []deepseek.Message{{Role: deepseek.RoleUser, Content: "q"}}
		if err := b.store.Save(stored); err != nil {
			t.Fatal(err)
		}
		if _, err := b.LoadSession(acp.LoadSessionParams{SessionID: stored.ID, Cwd: gone}, func(acp.SessionUpdate) {}); err != nil {
			t.Fatalf("load: %v", err)
		}
		st := b.sessions[stored.ID]
		if !st.cwdGone || st.effort != tc.want || st.sess.Effort != tc.want {
			t.Fatalf("saved=%q default=%q: cwdGone=%v effort=%q sess.Effort=%q, want %q",
				tc.saved, tc.def, st.cwdGone, st.effort, st.sess.Effort, tc.want)
		}
	}
}
