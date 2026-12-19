package main

// ACP-lane MID-TURN compaction (acp_compact.go handleMidTurnCommit,
// docs/design/midturn-compact.md). In-process against the real acpBackend
// like acp_compact_test.go; the upstream scripts a tool round that crosses
// the trigger, then a text answer, so the compaction happens INSIDE the
// prompt and the turn must finish on the compacted history by itself.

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

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/compact"
	"github.com/whyiyhw/seek/internal/hooks"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// midTurnUpstream: main request 1 → a tool call with 6000 prompt tokens,
// every later main request → "done" with 100. The summariser answers
// SUMMARY, or holds until release when gated. order logs "summary" for the
// hook-ordering check.
type midTurnUpstream struct {
	*httptest.Server
	mains      atomic.Int32
	summaries  atomic.Int32
	gated      atomic.Bool
	summarised chan struct{}
	release    chan struct{}
	order      *orderLog
}

type orderLog struct {
	mu sync.Mutex
	s  []string
}

func (o *orderLog) add(x string) { o.mu.Lock(); o.s = append(o.s, x); o.mu.Unlock() }
func (o *orderLog) get() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.s...)
}

func newMidTurnUpstream(t *testing.T) *midTurnUpstream {
	t.Helper()
	u := &midTurnUpstream{summarised: make(chan struct{}, 4), release: make(chan struct{}), order: &orderLog{}}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"stream":true`) {
			u.summaries.Add(1)
			u.order.add("summary")
			u.summarised <- struct{}{}
			if u.gated.Load() {
				select {
				case <-u.release:
				case <-r.Context().Done():
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"x","choices":[{"index":0,"message":{"role":"assistant","content":"SUMMARY"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if u.mains.Add(1) == 1 {
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_mt1","type":"function","function":{"name":"read","arguments":"{}"}}]}}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":6000,"completion_tokens":5}}`+"\n\n")
		} else {
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"done"},"finish_reason":null}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":2}}`+"\n\n")
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(u.Server.Close)
	return u
}

type preCompactSpy struct{ order *orderLog }

func (p preCompactSpy) OnPreCompact(context.Context, hooks.PreCompactEvent) { p.order.add("hook") }

func midTurnBackend(t *testing.T, up *midTurnUpstream) (*acpBackend, string) {
	t.Helper()
	b := multiBackend(t, up.URL)
	b.autoCompactAt = func(string) int { return 5000 }
	reg := hooks.NewRegistry()
	reg.Register(preCompactSpy{up.order})
	b.hooks = reg
	b.armMidTurnCompact()
	res, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	return b, res.SessionID
}

// updateKinds lists the sessionUpdate discriminators in order.
func updateKinds(rec *compactRec) []string {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	var out []string
	for _, u := range rec.ups {
		raw, _ := json.Marshal(u.Update)
		var m struct {
			K string `json:"sessionUpdate"`
		}
		_ = json.Unmarshal(raw, &m)
		out = append(out, m.K)
	}
	return out
}

func indexOfThought(rec *compactRec, prefix string) int {
	for i, s := range rec.notices() {
		if strings.HasPrefix(s, prefix) {
			return i
		}
	}
	return -1
}

// Acceptance 1/2/7/13 on the ACP lane: compacted mid-prompt, same session
// id, archive on disk, the turn finishes on its own, notices in order, the
// hook before the summary, the meter drops, nothing after the termination.
func TestACPMidTurn_CompactsAndFinishesTheTurn(t *testing.T) {
	up := newMidTurnUpstream(t)
	b, sid := midTurnBackend(t, up)
	rec := &compactRec{}

	if res := promptRec(context.Background(), t, b, sid, "build it", rec); res.StopReason != acp.StopEndTurn {
		t.Fatalf("stopReason = %q", res.StopReason)
	}
	if up.summaries.Load() != 1 || up.mains.Load() != 2 {
		t.Fatalf("summaries=%d mains=%d, want 1 and 2", up.summaries.Load(), up.mains.Load())
	}
	if got := up.order.get(); len(got) < 2 || got[0] != "hook" || got[1] != "summary" {
		t.Fatalf("order = %v, want PreCompact hook before the summary", got)
	}
	if b.sess.ID != sid {
		t.Fatalf("session id moved %s → %s", sid, b.sess.ID)
	}
	live, err := b.store.Load(sid)
	if err != nil {
		t.Fatal(err)
	}
	if live.ParentID == "" {
		t.Fatal("live ParentID empty")
	}
	archive, err := b.store.Load(live.ParentID)
	if err != nil {
		t.Fatalf("load archive: %v", err)
	}
	if !hasUser(archive, "build it") {
		t.Fatalf("archive lost the request: %v", userTexts(archive))
	}
	foundCall := false
	for _, m := range archive.Messages {
		for _, tc := range m.ToolCalls {
			foundCall = foundCall || tc.ID == "call_mt1"
		}
	}
	if !foundCall {
		t.Fatal("archive lost the tool round")
	}
	// Live: bootstrap pair, continuation, the tool round, then the answer
	// (after the system line saveTurn keeps, as for every ACP turn).
	m := live.Messages
	if len(m) > 0 && m[0].Role == deepseek.RoleSystem {
		m = m[1:]
	}
	if len(m) != 6 || !strings.HasPrefix(m[0].Content, compact.BootstrapUserPrefix+"SUMMARY") ||
		agent.MachineUserKind(m[2]) != agent.MachineCompactMidTurn || m[3].ToolCalls[0].ID != "call_mt1" ||
		m[4].Role != deepseek.RoleTool || m[5].Content != "done" {
		for i, x := range m {
			t.Logf("live[%d] %s %q", i, x.Role, x.Content)
		}
		t.Fatalf("live transcript shape wrong (%d msgs)", len(m))
	}
	if !strings.Contains(m[2].Content, "build it") {
		t.Fatal("continuation does not quote the request")
	}

	start := indexOfThought(rec, "Context reached 60") // 6005 + the tool result's estimate
	done := indexOfThought(rec, "Context compacted — continuing the task. Full history archived as session "+live.ParentID)
	if start < 0 || done < 0 || done < start {
		t.Fatalf("notices = %q", rec.notices())
	}
	// The frame right before the "compacted" notice is the meter update
	// carrying CompactEnd.Estimate (the client's gauge moves at once).
	kinds := updateKinds(rec)
	rec.mu.Lock()
	meterOK := false
	for i, u := range rec.ups {
		raw, _ := json.Marshal(u.Update)
		if !strings.Contains(string(raw), "Context compacted") || i == 0 {
			continue
		}
		prev, _ := json.Marshal(rec.ups[i-1].Update)
		var x struct {
			K    string `json:"sessionUpdate"`
			Used int    `json:"used"`
		}
		_ = json.Unmarshal(prev, &x)
		meterOK = x.K == "usage_update" && x.Used > 0
	}
	rec.mu.Unlock()
	if !meterOK {
		t.Fatalf("no usage_update right before the compacted notice; kinds=%v", kinds)
	}
	if last := kinds[len(kinds)-1]; last == "agent_message_chunk" || last == "compaction_update" {
		t.Fatal("a notice was sent after the termination frame")
	}
}

// Acceptance 8: the archive cannot be written → Ack(err), the agent runs on
// uncompacted, the client is told, the turn still ends normally.
func TestACPMidTurn_ArchiveSaveFailureLeavesAgentUntouched(t *testing.T) {
	up := newMidTurnUpstream(t)
	b, sid := midTurnBackend(t, up)
	dir := b.store.Dir()
	aside := dir + ".aside"
	if err := os.Rename(dir, aside); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := &compactRec{}
	res := promptRec(context.Background(), t, b, sid, "build it", rec)
	_ = os.Remove(dir)
	_ = os.Rename(aside, dir)
	if res.StopReason != acp.StopEndTurn {
		t.Fatalf("stopReason = %q", res.StopReason)
	}
	if indexOfThought(rec, "Auto-compact failed mid-task") < 0 {
		t.Fatalf("notices = %q", rec.notices())
	}
	for _, m := range b.ag.Messages() {
		if strings.HasPrefix(m.Content, compact.BootstrapUserPrefix) {
			t.Fatal("agent was reset although the archive never landed")
		}
	}
	if b.sess.ParentID != "" {
		t.Fatalf("slot ParentID = %q, want untouched", b.sess.ParentID)
	}
}

// Acceptance 8: archive saved, LIVE save fails → still Ack(nil): the agent
// was reset, so it must not believe "uncompacted". The next save heals it.
func TestACPMidTurn_LiveSaveFailureStillCompacted(t *testing.T) {
	up := newMidTurnUpstream(t)
	b, sid := midTurnBackend(t, up)
	livePath := filepath.Join(b.store.Dir(), sid+".jsonl")
	_ = os.Remove(livePath)
	if err := os.Mkdir(livePath, 0o700); err != nil { // a dir where the file goes: every live save fails
		t.Fatal(err)
	}
	rec := &compactRec{}
	res := promptRec(context.Background(), t, b, sid, "build it", rec)
	if res.StopReason != acp.StopEndTurn {
		t.Fatalf("stopReason = %q", res.StopReason)
	}
	if indexOfThought(rec, "Context compacted — continuing the task") < 0 {
		t.Fatalf("notices = %q, want the success notice", rec.notices())
	}
	hist := b.ag.Messages()
	if len(hist) < 2 || !strings.HasPrefix(hist[1].Content, compact.BootstrapUserPrefix) {
		t.Fatal("agent not on the compacted history")
	}
	if _, err := b.store.Load(b.sess.ParentID); err != nil {
		t.Fatalf("archive missing: %v", err)
	}
	if err := os.Remove(livePath); err != nil {
		t.Fatal(err)
	}
	b.saveTurn()
	live, err := b.store.Load(sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(live.Messages) != len(hist) || !strings.HasPrefix(live.Messages[1].Content, compact.BootstrapUserPrefix) {
		t.Fatalf("healed live file = %d msgs, want the %d-message compacted history", len(live.Messages), len(hist))
	}
}

// Acceptance 4 (ACP): a cancel seen before the handler writes anything
// acks the cancel and writes nothing.
func TestACPMidTurn_HandlerSeesCancelWritesNothing(t *testing.T) {
	up := newMidTurnUpstream(t)
	b, _ := midTurnBackend(t, up)
	before := transcripts(t, b)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if id := b.handleMidTurnCommit(ctx, agent.CompactCommit{Summary: "S", TailFrom: -1}); id != "" {
		t.Fatalf("archive %q written after cancel", id)
	}
	if transcripts(t, b) != before {
		t.Fatal("a transcript was written after cancel")
	}
}

// flipCtx is live at its first Err() check and cancelled from then on —
// a cancel landing just after handleMidTurnCommit's pre-check.
type flipCtx struct {
	context.Context
	n atomic.Int32
}

func (c *flipCtx) Err() error {
	if c.n.Add(1) == 1 {
		return nil
	}
	return context.Canceled
}

// Acceptance 4 (ACP): a cancel AFTER the handler started does not stop it
// half way — the compaction lands whole: archive on disk, live ParentID →
// archive, agent on the bootstrap.
func TestACPMidTurn_CancelAfterHandlerStartsCompactsWhole(t *testing.T) {
	up := newMidTurnUpstream(t)
	b, sid := midTurnBackend(t, up)
	ctx := &flipCtx{Context: context.Background()}
	id := b.handleMidTurnCommit(ctx, agent.CompactCommit{Summary: "S", Request: "build it", TailFrom: -1})
	if id == "" {
		t.Fatal("handler gave up after a late cancel")
	}
	if _, err := b.store.Load(id); err != nil {
		t.Fatalf("archive %s missing: %v", id, err)
	}
	live, err := b.store.Load(sid)
	if err != nil {
		t.Fatal(err)
	}
	if live.ParentID != id || b.sess.ParentID != id {
		t.Fatalf("live ParentID = %q (slot %q), want %q", live.ParentID, b.sess.ParentID, id)
	}
	hist := b.ag.Messages()
	if len(hist) < 2 || !strings.HasPrefix(hist[1].Content, compact.BootstrapUserPrefix+"S") {
		t.Fatal("agent not reset onto the summary")
	}
}

// Acceptance 4 (ACP): session/cancel while the mid-turn summary is in flight
// → cancelled, nothing rewritten in memory or on disk.
func TestACPMidTurn_CancelDuringSummary(t *testing.T) {
	up := newMidTurnUpstream(t)
	up.gated.Store(true)
	b, sid := midTurnBackend(t, up)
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
	if b.sess.ParentID != "" {
		t.Fatal("slot rewritten by a cancelled compaction")
	}
	for _, m := range b.ag.Messages() {
		if strings.HasPrefix(m.Content, compact.BootstrapUserPrefix) {
			t.Fatal("agent reset by a cancelled compaction")
		}
	}
	// The turn is ending cancelled — "continuing without compaction" would
	// be false.
	if indexOfThought(rec, "Auto-compact failed") >= 0 {
		t.Fatalf("stale failure notice after cancel: %q", rec.notices())
	}
}

// Acceptance 14 (-race): a FIRST session/new landing while the mid-turn
// summary is in flight keeps its CWD; the compaction still lands.
func TestACPMidTurn_FirstNewSessionDuringSummaryKeepsCWD(t *testing.T) {
	up := newMidTurnUpstream(t)
	up.gated.Store(true)
	b := multiBackend(t, up.URL)
	b.autoCompactAt = func(string) int { return 5000 }
	b.armMidTurnCompact()
	dir := multiDir(t)

	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := b.Prompt(context.Background(), acp.PromptParams{
			SessionID: "bare",
			Prompt:    []acp.ContentBlock{{Type: "text", Text: "build it"}},
		}, func(acp.SessionUpdate) {}); err != nil {
			t.Errorf("prompt: %v", err)
		}
	}()
	<-up.summarised
	if _, err := b.NewSession(acp.NewSessionParams{Cwd: dir}); err != nil {
		t.Fatalf("session/new during compaction: %v", err)
	}
	close(up.release)
	<-done

	b.mu.Lock()
	cwd, parent := b.sess.CWD, b.sess.ParentID
	b.mu.Unlock()
	if cwd != dir {
		t.Fatalf("slot CWD = %q, want %q — the mid-turn write-back clobbered it", cwd, dir)
	}
	if parent == "" {
		t.Fatal("slot not compacted")
	}
}

// Acceptance 11 (replay): session/load of a mid-turn-compacted session
// never renders the continuation turn as the user's words.
func TestACPMidTurn_ReplayHidesContinuation(t *testing.T) {
	up := newMidTurnUpstream(t)
	b, sid := midTurnBackend(t, up)
	promptRec(context.Background(), t, b, sid, "build it", &compactRec{})

	b2 := multiBackend(t, up.URL)
	b2.store = b.store
	rec := &compactRec{}
	if _, err := b2.LoadSession(acp.LoadSessionParams{SessionID: sid}, rec.send); err != nil {
		t.Fatalf("session/load: %v", err)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for _, u := range rec.ups {
		raw, _ := json.Marshal(u.Update)
		if strings.Contains(string(raw), "user_message_chunk") && strings.Contains(string(raw), compact.MidTurnContinuePrefix) {
			t.Fatalf("continuation replayed as a user message: %s", raw)
		}
	}
}

// Not armed (no store): the same over-trigger round runs uncompacted —
// --no-save has no archive to fall back on.
func TestACPMidTurn_NotArmedWithoutStore(t *testing.T) {
	up := newMidTurnUpstream(t)
	b := multiBackend(t, up.URL)
	b.autoCompactAt = func(string) int { return 5000 }
	b.store = nil
	b.armMidTurnCompact()
	if _, err := b.Prompt(context.Background(), acp.PromptParams{
		SessionID: "bare",
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "build it"}},
	}, func(acp.SessionUpdate) {}); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if up.summaries.Load() != 0 {
		t.Fatalf("summaries = %d, want 0 without a store", up.summaries.Load())
	}
}
