package main

// ACP-lane auto-compact (acp_compact.go): in place, synchronous, inside the
// turn. In-process against the REAL acpBackend (agent + fake upstream +
// session store), like acp_multi_test.go. Every "must not compact" case is a
// real failure mode: a --no-save run losing its only history, a cancel or a
// failed summary rewriting state, a concurrent session/new tearing the slot.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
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
	turns      atomic.Int32 // streaming (agent-turn) requests, for "no model call" pins
	summarised chan struct{}
	release    chan struct{} // "gate" mode: closed by the test to let the summary through
}

func newCompactUpstream(t *testing.T) *compactUpstream {
	t.Helper()
	u := &compactUpstream{summarised: make(chan struct{}, 8), release: make(chan struct{})}
	u.mode.Store("ok")
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		// Classify by the summariser prompt, not by stream:true — the second-
		// tier lanes summarise through ChatStream, so a streaming request can
		// be either an agent turn or the summariser (card c_bhoej5). The
		// ANSWER encoding still follows the request: SSE for a streaming
		// call, JSON for the DeepSeek lane's one-shot Chat.
		if !strings.Contains(string(body), "Summarise the conversation so far") {
			u.turns.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"ack"},"finish_reason":null}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5000,"completion_tokens":2}}`+"\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		u.summaries.Add(1)
		u.summarised <- struct{}{}
		streaming := strings.Contains(string(body), `"stream":true`)
		answer := func(status int, text, errText string) {
			if streaming {
				w.Header().Set("Content-Type", "text/event-stream")
				if status != http.StatusOK {
					w.WriteHeader(status)
					_, _ = io.WriteString(w, `data: {"error":{"message":"`+errText+`"}}`+"\n\n")
					return
				}
				_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"`+text+`"},"finish_reason":null}]}`+"\n\n")
				_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":3}}`+"\n\n")
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			if status != http.StatusOK {
				_, _ = io.WriteString(w, `{"error":{"message":"`+errText+`"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"id":"x","model":"deepseek-v4.1-flash","choices":[{"index":0,"message":{"role":"assistant","content":"`+text+`"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`)
		}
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
			answer(http.StatusOK, "SUMMARY", "")
		case "fail":
			answer(http.StatusBadRequest, "", "scripted failure")
		case "hang":
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		default:
			answer(http.StatusOK, "SUMMARY", "")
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

func (r *compactRec) snapshot() []acp.SessionUpdate {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]acp.SessionUpdate(nil), r.ups...)
}

// notices returns the compaction-notice texts sent so far, whichever shape
// the lane used: a fallback agent_message_chunk's text, or a protocol
// compaction_update's summary (completed) / error (failed) text.
func (r *compactRec) notices() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, u := range r.ups {
		switch v := u.Update.(type) {
		case map[string]any:
			if v["sessionUpdate"] != "agent_message_chunk" {
				continue
			}
			if c, ok := v["content"].(map[string]any); ok {
				out = append(out, c["text"].(string))
			}
		case acp.CompactionUpdate:
			if len(v.Summary) > 0 {
				out = append(out, v.Summary[0].Text)
			}
			if v.Error != "" {
				out = append(out, v.Error)
			}
		}
	}
	return out
}

// compactionUpdates returns the protocol compaction_update frames sent.
func (r *compactRec) compactionUpdates() []acp.CompactionUpdate {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []acp.CompactionUpdate
	for _, u := range r.ups {
		if v, ok := u.Update.(acp.CompactionUpdate); ok {
			out = append(out, v)
		}
	}
	return out
}

// noticeChunks returns the compaction NOTICE chunks among the
// agent_message_chunk frames: those carrying a messageId (the answer
// stream's chunks have none; the notices' ids are "<compactionId>:<status>").
func (r *compactRec) noticeChunks() []struct{ ID, Text string } {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []struct{ ID, Text string }
	for _, u := range r.ups {
		m, ok := u.Update.(map[string]any)
		if !ok || m["sessionUpdate"] != "agent_message_chunk" {
			continue
		}
		id, _ := m["messageId"].(string)
		if id == "" {
			continue
		}
		c, _ := m["content"].(map[string]any)
		text, _ := c["text"].(string)
		out = append(out, struct{ ID, Text string }{ID: id, Text: text})
	}
	return out
}

func hasNotice(r *compactRec, prefix string) bool {
	for _, s := range r.notices() {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func noticeContains(r *compactRec, sub string) bool {
	for _, s := range r.notices() {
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
	if !hasNotice(rec, "Context reached 5002 tokens") || !hasNotice(rec, "Context compacted") {
		t.Fatalf("notices = %q, want the start and done notices", rec.notices())
	}
	// The done notice must say the turn is over: rendered below the answer,
	// anything vaguer reads as "interrupted, will resume" (2026-12-18).
	if !noticeContains(rec, "This turn is finished") {
		t.Fatalf("notices = %q, want the done notice to say the turn is finished", rec.notices())
	}
	// The termination frame is still the last update ahead of the response.
	rec.mu.Lock()
	lastUp := rec.ups[len(rec.ups)-1]
	rec.mu.Unlock()
	if _, ok := lastUp.Update.(acp.CompactionUpdate); ok {
		t.Fatal("a compaction_update was sent after the termination frame")
	}
	if m, ok := lastUp.Update.(map[string]any); ok && m["sessionUpdate"] == "agent_message_chunk" {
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
	if !hasNotice(rec, "Auto-compact failed") {
		t.Fatalf("notices = %q, want the failure notice", rec.notices())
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

// --- compaction-marker channel -------------------------------------------
//
// Two shapes, one gate (internal/acp/compaction.go):
//   - client advertised session.compaction → typed compaction_update frames
//     (in_progress → completed / failed / cancelled), keyed by one
//     compactionId per attempt;
//   - otherwise → visible agent_message_chunk notices, each with its OWN
//     messageId so a client merges neither with the answer text nor with
//     each other (Paseo renders thought chunks as collapsed reasoning, so
//     the old agent_thought_chunk fallback was invisible).

// advertisedBackend arms the marker channel on b exactly as Initialize does.
func advertisedBackend(t *testing.T, up *compactUpstream, at int) (*acpBackend, string) {
	t.Helper()
	b, sid := compactBackend(t, up, at)
	b.compactMarker = newACPCompactMarker()
	b.compactMarker.arm(true)
	return b, sid
}

// Fallback (Paseo today): the notices are assistant messages, one messageId
// each, start and done never share one, and no compaction_update is sent.
func TestACPAutoCompact_FallbackIsVisibleWithDistinctMessageIDs(t *testing.T) {
	up := newCompactUpstream(t)
	b, sid := compactBackend(t, up, 1000) // hand-built literal: marker nil = unadvertised
	rec := &compactRec{}
	promptRec(context.Background(), t, b, sid, "hello", rec)

	if ups := rec.compactionUpdates(); len(ups) != 0 {
		t.Fatalf("unadvertised client got compaction_update: %+v", ups)
	}
	chunks := rec.noticeChunks()
	if len(chunks) != 2 {
		t.Fatalf("fallback message chunks = %d (%+v), want the start and done notices", len(chunks), chunks)
	}
	if !strings.HasPrefix(chunks[0].Text, "Context reached 5002 tokens") || !strings.HasPrefix(chunks[1].Text, "Context compacted") {
		t.Fatalf("fallback texts = %+v", chunks)
	}
	if chunks[0].ID == "" || chunks[1].ID == "" || chunks[0].ID == chunks[1].ID {
		t.Fatalf("fallback messageIds = %q / %q, want distinct non-empty ids", chunks[0].ID, chunks[1].ID)
	}
	// No thought-channel notice survives: that channel is folded away.
	for _, u := range rec.snapshot() {
		if m, ok := u.Update.(map[string]any); ok && m["sessionUpdate"] == "agent_thought_chunk" {
			if c, _ := m["content"].(map[string]any); c != nil && strings.Contains(c["text"].(string), "Context ") {
				t.Fatalf("compaction notice still on the thought channel: %v", c["text"])
			}
		}
	}
}

// Advertised: turn-end compaction emits in_progress → completed under ONE
// compactionId, with the summary on completed, and no fallback chunk.
func TestACPAutoCompact_AdvertisedEmitsCompactionUpdates(t *testing.T) {
	up := newCompactUpstream(t)
	b, sid := advertisedBackend(t, up, 1000)
	rec := &compactRec{}
	promptRec(context.Background(), t, b, sid, "hello", rec)

	ups := rec.compactionUpdates()
	if len(ups) != 2 {
		t.Fatalf("compaction_updates = %+v, want in_progress then completed", ups)
	}
	if ups[0].Status != acp.CompactionInProgress || ups[1].Status != acp.CompactionCompleted {
		t.Fatalf("statuses = %q → %q, want in_progress → completed", ups[0].Status, ups[1].Status)
	}
	if ups[0].CompactionID == "" || ups[0].CompactionID != ups[1].CompactionID {
		t.Fatalf("compactionIds = %q / %q, want the same non-empty id", ups[0].CompactionID, ups[1].CompactionID)
	}
	if len(ups[0].Summary) != 0 || ups[0].Error != "" {
		t.Fatalf("in_progress carried summary/error: %+v", ups[0])
	}
	if len(ups[1].Summary) != 1 || !strings.HasPrefix(ups[1].Summary[0].Text, "Context compacted") || ups[1].Error != "" {
		t.Fatalf("completed summary = %+v, want the done notice as one text block", ups[1])
	}
	if chunks := rec.noticeChunks(); len(chunks) != 0 {
		t.Fatalf("advertised client also got fallback chunks: %+v", chunks)
	}
	// The termination frame is still last.
	rec.mu.Lock()
	lastUp := rec.ups[len(rec.ups)-1]
	rec.mu.Unlock()
	if _, ok := lastUp.Update.(acp.CompactionUpdate); ok {
		t.Fatal("a compaction_update was sent after the termination frame")
	}
}

// Advertised + failed summary: in_progress → failed carrying the error text
// (not a summary), and the marker still closes.
func TestACPAutoCompact_AdvertisedFailureClosesWithFailed(t *testing.T) {
	up := newCompactUpstream(t)
	up.mode.Store("fail")
	b, sid := advertisedBackend(t, up, 1000)
	rec := &compactRec{}
	promptRec(context.Background(), t, b, sid, "hello", rec)

	ups := rec.compactionUpdates()
	if len(ups) != 2 || ups[0].Status != acp.CompactionInProgress || ups[1].Status != acp.CompactionFailed {
		t.Fatalf("compaction_updates = %+v, want in_progress → failed", ups)
	}
	if ups[0].CompactionID != ups[1].CompactionID {
		t.Fatalf("failure changed the id: %q → %q", ups[0].CompactionID, ups[1].CompactionID)
	}
	if ups[1].Error == "" || !strings.Contains(ups[1].Error, "Auto-compact failed") || len(ups[1].Summary) != 0 {
		t.Fatalf("failed update = %+v, want the failure text in error and no summary", ups[1])
	}
}

// Advertised + cancelled while the summary is in flight: the opened
// in_progress marker gets its terminal `cancelled` status (a client would
// otherwise spin on it forever) and carries no text.
func TestACPAutoCompact_AdvertisedCancelClosesWithCancelled(t *testing.T) {
	up := newCompactUpstream(t)
	up.mode.Store("hang")
	b, sid := advertisedBackend(t, up, 1000)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-up.summarised
		cancel()
	}()
	rec := &compactRec{}
	promptRec(ctx, t, b, sid, "hello", rec)

	ups := rec.compactionUpdates()
	if len(ups) != 2 || ups[0].Status != acp.CompactionInProgress || ups[1].Status != acp.CompactionCancelled {
		t.Fatalf("compaction_updates = %+v, want in_progress → cancelled", ups)
	}
	if ups[1].Summary != nil || ups[1].Error != "" {
		t.Fatalf("cancelled update carried text: %+v", ups[1])
	}
	// No fallback chunk on a cancelled turn either (fallback path is silent).
	if chunks := rec.noticeChunks(); len(chunks) != 0 {
		t.Fatalf("cancelled turn emitted fallback chunks: %+v", chunks)
	}
}

// Mid-turn, advertised: CompactStart opens in_progress with the mid-task
// text, the meter frame lands first, then CompactEnd closes completed with
// the archive id in the summary — all under one compactionId, unchanged
// from the CompactStart site's mint to CompactEnd.
func TestACPMidTurn_AdvertisedEmitsCompactionUpdates(t *testing.T) {
	up := newMidTurnUpstream(t)
	b, sid := midTurnBackend(t, up)
	b.compactMarker = newACPCompactMarker()
	b.compactMarker.arm(true)
	rec := &compactRec{}
	if res := promptRec(context.Background(), t, b, sid, "build it", rec); res.StopReason != acp.StopEndTurn {
		t.Fatalf("stopReason = %q", res.StopReason)
	}
	live, err := b.store.Load(sid)
	if err != nil {
		t.Fatal(err)
	}
	ups := rec.compactionUpdates()
	if len(ups) != 2 {
		t.Fatalf("compaction_updates = %+v, want in_progress → completed", ups)
	}
	if ups[0].Status != acp.CompactionInProgress || ups[1].Status != acp.CompactionCompleted || ups[0].CompactionID != ups[1].CompactionID {
		t.Fatalf("lifecycle = %+v, want one id in_progress → completed", ups)
	}
	if len(ups[0].Summary) != 0 || ups[0].Error != "" {
		t.Fatalf("in_progress carried summary/error: %+v", ups[0])
	}
	if len(ups[1].Summary) != 1 || !strings.Contains(ups[1].Summary[0].Text, "Full history archived as session "+live.ParentID) {
		t.Fatalf("completed summary = %+v, want the archive id in the done notice", ups[1].Summary)
	}
	if chunks := rec.noticeChunks(); len(chunks) != 0 {
		t.Fatalf("advertised mid-turn also got fallback chunks: %+v", chunks)
	}
}

// Mid-turn, advertised, cancelled during the summary: the marker opened at
// CompactStart is closed with `cancelled` — no dangling in_progress.
func TestACPMidTurn_AdvertisedCancelClosesWithCancelled(t *testing.T) {
	up := newMidTurnUpstream(t)
	up.gated.Store(true)
	b, sid := midTurnBackend(t, up)
	b.compactMarker = newACPCompactMarker()
	b.compactMarker.arm(true)
	ctx, cancel := context.WithCancel(context.Background())
	rec := &compactRec{}
	done := make(chan acp.PromptResult, 1)
	go func() {
		res, _ := b.Prompt(ctx, acp.PromptParams{SessionID: sid, Prompt: []acp.ContentBlock{{Type: "text", Text: "build it"}}}, rec.send)
		done <- res
	}()
	<-up.summarised
	cancel()
	res := <-done
	if res.StopReason != acp.StopCancelled {
		t.Fatalf("stopReason = %q, want cancelled", res.StopReason)
	}
	ups := rec.compactionUpdates()
	if len(ups) != 2 || ups[0].Status != acp.CompactionInProgress || ups[1].Status != acp.CompactionCancelled {
		t.Fatalf("compaction_updates = %+v, want in_progress → cancelled", ups)
	}
	if ups[1].Summary != nil || ups[1].Error != "" {
		t.Fatalf("cancelled update carried text: %+v", ups[1])
	}
	if chunks := rec.noticeChunks(); len(chunks) != 0 {
		t.Fatalf("cancelled turn emitted fallback chunks: %+v", chunks)
	}
}

// Mid-turn, advertised, archive save fails: CompactEnd.Err closes the
// marker with `failed` and the failure text in error.
func TestACPMidTurn_AdvertisedFailureClosesWithFailed(t *testing.T) {
	up := newMidTurnUpstream(t)
	b, sid := midTurnBackend(t, up)
	b.compactMarker = newACPCompactMarker()
	b.compactMarker.arm(true)
	dir := b.store.Dir()
	aside := dir + ".aside"
	if err := os.Rename(dir, aside); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := &compactRec{}
	promptRec(context.Background(), t, b, sid, "build it", rec)
	_ = os.Remove(dir)
	_ = os.Rename(aside, dir)

	ups := rec.compactionUpdates()
	if len(ups) != 2 || ups[0].Status != acp.CompactionInProgress || ups[1].Status != acp.CompactionFailed {
		t.Fatalf("compaction_updates = %+v, want in_progress → failed", ups)
	}
	if !strings.Contains(ups[1].Error, "Auto-compact failed mid-task") || len(ups[1].Summary) != 0 {
		t.Fatalf("failed update = %+v", ups[1])
	}
}

// Two compactions in one process (two sessions) mint distinct ids: the
// schema requires compactionId unique within the session, and a per-process
// counter is what keeps a client from patching the wrong marker.
func TestACPCompactMarker_IDsAreDistinctPerAttempt(t *testing.T) {
	m := newACPCompactMarker()
	m.arm(true)
	a, b := m.nextID("s1"), m.nextID("s1")
	if a == b || a == "" {
		t.Fatalf("ids = %q / %q, want distinct non-empty", a, b)
	}
	if m.enabled() != true {
		t.Fatal("armed marker must report enabled")
	}
	var nilM *acpCompactMarker
	if nilM.enabled() {
		t.Fatal("nil marker must read as unadvertised")
	}
}

// Initialize arms the marker channel exactly as the schema demands: only a
// client whose initialize params carry `clientCapabilities.session.compaction`
// as an object flips the lane to compaction_update frames. Without it the
// lane stays on the visible message-chunk fallback.
func TestACPCompactMarker_InitializeArmsFromCapability(t *testing.T) {
	b := multiBackend(t, "http://127.0.0.1:1") // Initialize never reaches the lane
	b.compactMarker = newACPCompactMarker()

	b.Initialize(acp.InitializeParams{ProtocolVersion: 1})
	if b.compactMarker.enabled() {
		t.Fatal("no clientCapabilities must leave the marker channel off")
	}
	b.Initialize(acp.InitializeParams{ProtocolVersion: 1, ClientCapabilities: &acp.ClientCapabilities{
		Terminal: true,
		Session:  &acp.ClientSessionCapabilities{Compaction: json.RawMessage(`null`)},
	}})
	if b.compactMarker.enabled() {
		t.Fatal("null session.compaction must leave the marker channel off")
	}
	b.Initialize(acp.InitializeParams{ProtocolVersion: 1, ClientCapabilities: &acp.ClientCapabilities{
		Session: &acp.ClientSessionCapabilities{Compaction: json.RawMessage(`{}`)},
	}})
	if !b.compactMarker.enabled() {
		t.Fatal("session.compaction:{} must arm the marker channel")
	}
}
