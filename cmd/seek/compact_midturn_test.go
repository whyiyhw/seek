package main

// Mid-turn compaction on the synchronous print/json lanes
// (cmd/seek/compact_midturn.go; docs/design/midturn-compact.md §3.1).
//
// Same fake-upstream shape as acp_midturn_test.go: a non-streaming request is
// the summariser, a streaming one is a main turn. The upstream scripts two
// tool rounds (round 2 crosses the 5000 trigger) and a final text answer, so
// the compaction happens INSIDE the single Prompt round and the round must
// finish on the forked child by itself.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/whyiyhw/seek/internal/cache"
	"github.com/whyiyhw/seek/internal/compact"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

type midTurnStep struct {
	tool   string // non-empty: answer with a call to "read" carrying this id
	text   string // else: answer with this text and finish=stop
	prompt int    // usage.prompt_tokens of this answer
}

type midTurnLaneBackend struct {
	srv *httptest.Server

	mu        sync.Mutex
	steps     []midTurnStep
	mains     [][]byte // raw bodies of every main request
	summaries int
}

func newMidTurnLaneBackend(t *testing.T, steps ...midTurnStep) *midTurnLaneBackend {
	t.Helper()
	b := &midTurnLaneBackend{steps: steps}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(raw), `"stream":true`) {
			b.mu.Lock()
			b.summaries++
			b.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"s","model":"deepseek-v4.1-flash","choices":[{"index":0,"message":{"role":"assistant","content":"SUMMARY"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`)
			return
		}
		b.mu.Lock()
		n := len(b.mains)
		b.mains = append(b.mains, raw)
		st := midTurnStep{text: "done", prompt: 10}
		if n < len(b.steps) {
			st = b.steps[n]
		}
		b.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if st.tool != "" {
			_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":`+fmt.Sprintf("%q", st.tool)+`,"type":"function","function":{"name":"read","arguments":"{}"}}]}}]}`+"\n\n")
			_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":`+fmt.Sprint(st.prompt)+`,"completion_tokens":5}}`+"\n\n")
		} else {
			_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":`+fmt.Sprintf("%q", st.text)+`}}]}`+"\n\n")
			_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":`+fmt.Sprint(st.prompt)+`,"completion_tokens":2}}`+"\n\n")
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *midTurnLaneBackend) counts() (mains, summaries int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.mains), b.summaries
}

func (b *midTurnLaneBackend) rawMains() [][]byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([][]byte(nil), b.mains...)
}

// midTurnLaneFixture wires a real agent + tracker + session + store against
// the fake upstream: round 1 is under the trigger (prompt 1000), round 2
// crosses it (prompt 6000), round 3 is the text answer.
func midTurnLaneFixture(t *testing.T, b *midTurnLaneBackend) (*agent.Agent, *cache.Tracker, *session.Session, *session.Store) {
	t.Helper()
	t.Setenv("SEEK_SESSIONS_DIR", t.TempDir())
	store, err := session.NewStore()
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	ag, err := agent.New(agent.Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(b.srv.URL)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: "sys",
		Tools:        tools.New().Add(fakeNamedTool("read")),
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	sess := session.New(deepseek.ModelV41Flash, t.TempDir(), "sys", false, false)
	return ag, cache.New(), sess, store
}

func midTurnSteps() []midTurnStep {
	return []midTurnStep{
		{tool: "c1", prompt: 1000},
		{tool: "c2", prompt: 6000},
		{text: "all done", prompt: 300},
	}
}

// assertMidTurnThirdRequest pins acceptance 1's wire layout: the 3rd main
// request is [system, bootstrap summary, ack, continuation, tail assistant,
// tail tool result] — MidTurnBootstrap with the last tool round verbatim.
func assertMidTurnThirdRequest(t *testing.T, b *midTurnLaneBackend) {
	t.Helper()
	mains, summaries := b.counts()
	if summaries != 1 {
		t.Fatalf("summariser requests = %d, want exactly 1", summaries)
	}
	if mains != 3 {
		t.Fatalf("main requests = %d, want 3 (two tool rounds + the answer)", mains)
	}
	var req struct {
		Messages []deepseek.Message `json:"messages"`
	}
	if err := json.Unmarshal(b.rawMains()[2], &req); err != nil {
		t.Fatalf("decode 3rd request: %v", err)
	}
	m := req.Messages
	roles := func() string {
		var s strings.Builder
		for _, x := range m {
			s.WriteString(strings.ToUpper(x.Role[:1]))
		}
		return s.String()
	}
	if len(m) != 6 || roles() != "SUAUAT" {
		for i, x := range m {
			t.Logf("msg[%d] %s %q", i, x.Role, x.Content)
		}
		t.Fatalf("3rd request = %d msgs (%s), want SUAUAT", len(m), roles())
	}
	if !strings.HasPrefix(m[1].Content, compact.BootstrapUserPrefix+"SUMMARY") {
		t.Fatalf("bootstrap turn = %q", m[1].Content)
	}
	if agent.MachineUserKind(m[3]) != agent.MachineCompactMidTurn || !strings.Contains(m[3].Content, "build it") {
		t.Fatalf("continuation turn = %q (kind %v)", m[3].Content, agent.MachineUserKind(m[3]))
	}
	if len(m[4].ToolCalls) == 0 || m[4].ToolCalls[0].ID != "c2" || m[5].Role != deepseek.RoleTool || m[5].ToolCallID != "c2" {
		t.Fatalf("tail not verbatim: assistant=%+v tool=%+v", m[4], m[5])
	}
}

// captureStdoutString swaps os.Stdout for a pipe while f runs and returns
// everything written (drained on a goroutine so a chatty run cannot block
// on the pipe buffer).
func captureStdoutString(t *testing.T, f func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout = w
	var buf strings.Builder
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(&buf, r)
		close(done)
	}()
	defer func() { os.Stdout = old }()
	f()
	if err := w.Close(); err != nil {
		t.Fatalf("close pipe: %v", err)
	}
	<-done
	_ = r.Close()
	return buf.String()
}

// TestRunJSON_MidTurnCompactsAndContinues: the json lane compacts inside the
// round, advertises it on a `compact` line, and agent_end.session_id names
// the child — the control plane re-binds the conversation by that id.
func TestRunJSON_MidTurnCompactsAndContinues(t *testing.T) {
	b := newMidTurnLaneBackend(t, midTurnSteps()...)
	ag, tracker, sess, store := midTurnLaneFixture(t, b)
	rec := &preCompactRecorder{}
	ec := endCompact{threshold: func(string) int { return 5000 }, hooks: newHookRegistry(t, rec)}

	lines := captureRunJSONStdout(t, func() error {
		return runJSON(context.Background(), ag, tracker, deepseek.ModelV41Flash, false, false,
			"build it", nil, nil, sess, store, nil, ec)
	})

	assertMidTurnThirdRequest(t, b)

	var compactLine, end *jsonLine
	for i := range lines {
		switch lines[i].Type {
		case "compact":
			compactLine = &lines[i]
		case "agent_end":
			end = &lines[i]
		case "error":
			t.Fatalf("unexpected error line: %q", lines[i].Error)
		}
	}
	if compactLine == nil {
		t.Fatal("no compact line — the mid-turn compaction was not advertised")
	}
	if compactLine.Trigger != "auto" || compactLine.SnapshotID != sess.ID || compactLine.SessionID == "" || compactLine.SessionID == sess.ID {
		t.Fatalf("compact line = %+v (parent %s)", compactLine, sess.ID)
	}
	if compactLine.PromptTokens != 10 || compactLine.CompletionTokens != 3 {
		t.Errorf("compact line usage = %d/%d, want the summariser's 10/3", compactLine.PromptTokens, compactLine.CompletionTokens)
	}
	if end == nil || end.SessionID != compactLine.SessionID {
		t.Fatalf("agent_end = %+v, want session_id = the child %s", end, compactLine.SessionID)
	}
	if rec.calls != 1 || rec.trigger != "auto" {
		t.Errorf("PreCompact = %d calls (trigger %q), want 1 auto", rec.calls, rec.trigger)
	}

	// Disk: the parent holds the full pre-compact history, the child holds
	// the compacted head and points at the parent.
	snap, err := store.Load(sess.ID)
	if err != nil {
		t.Fatalf("load snapshot: %v", err)
	}
	if len(snap.Messages) != 6 {
		t.Errorf("snapshot messages = %d, want the full 6 (system + 2 tool rounds)", len(snap.Messages))
	}
	child, err := store.Load(compactLine.SessionID)
	if err != nil {
		t.Fatalf("load child: %v", err)
	}
	if child.ParentID != sess.ID {
		t.Errorf("child.parent_id = %q, want %q", child.ParentID, sess.ID)
	}
	// The child's last saveTurn wrote the whole agent history: the system
	// line saveTurn keeps, the compacted head (bootstrap pair, continuation,
	// tail), then the final answer.
	if len(child.Messages) != 7 || child.Messages[0].Role != deepseek.RoleSystem ||
		agent.MachineUserKind(child.Messages[3]) != agent.MachineCompactMidTurn ||
		child.Messages[6].Content != "all done" {
		for i, m := range child.Messages {
			t.Logf("child[%d] %s %q", i, m.Role, m.Content)
		}
		t.Fatalf("child messages = %d, want 7 (system + compacted head + answer)", len(child.Messages))
	}
}

// TestRunPrint_MidTurnCompactsAndContinues: the human print lane compacts too
// — the notice goes to stderr, stdout carries only the answer stream.
func TestRunPrint_MidTurnCompactsAndContinues(t *testing.T) {
	b := newMidTurnLaneBackend(t, midTurnSteps()...)
	ag, tracker, sess, store := midTurnLaneFixture(t, b)
	rec := &preCompactRecorder{}
	ec := endCompact{threshold: func(string) int { return 5000 }, hooks: newHookRegistry(t, rec)}

	var runErr error
	var stderr string
	stdout := captureStdoutString(t, func() {
		stderr = captureStderr(t, func() {
			runErr = runPrint(context.Background(), ag, tracker, deepseek.ModelV41Flash, false, false,
				"build it", nil, nil, sess, store, ec)
		})
	})
	if runErr != nil {
		t.Fatalf("runPrint: %v\nstderr:\n%s", runErr, stderr)
	}
	assertMidTurnThirdRequest(t, b)
	if !strings.Contains(stdout, "all done") {
		t.Errorf("stdout lost the answer: %q", stdout)
	}
	if !strings.Contains(stderr, "compacted mid-turn: snapshot "+sess.ID) {
		t.Errorf("stderr missing the mid-turn notice:\n%s", stderr)
	}
	if rec.calls != 1 || rec.trigger != "auto" {
		t.Errorf("PreCompact = %d calls (trigger %q), want 1 auto", rec.calls, rec.trigger)
	}
	if got := ag.Messages(); len(got) != 7 {
		t.Errorf("final history = %d msgs, want 7 (system + compacted head + answer)", len(got))
	}
	// The run ended on the child session: the saved child's ParentID is the
	// snapshot, and the snapshot still holds the full history.
	entries, err := os.ReadDir(store.Dir())
	if err != nil {
		t.Fatalf("read sessions dir: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("session files on disk = %d, want 2 (snapshot + child)", len(entries))
	}
	childID := ""
	for _, e := range entries {
		id := strings.TrimSuffix(e.Name(), ".jsonl")
		if id != sess.ID {
			childID = id
		}
	}
	if childID == "" {
		t.Fatal("no child session written")
	}
	child, err := store.Load(childID)
	if err != nil {
		t.Fatalf("load child: %v", err)
	}
	if child.ParentID != sess.ID || len(child.Messages) != 7 {
		t.Errorf("child = parent %q, %d msgs; want parent %q, 7 msgs (system + compacted head + answer)", child.ParentID, len(child.Messages), sess.ID)
	}
	// The header's counters were reset at commit: only the post-compact
	// work is credited to the child (the final TurnEnd's one turn).
	if child.Turns != 1 {
		t.Errorf("child.Turns = %d, want 1 (pre-compact turns are history, not credit)", child.Turns)
	}
}

// TestRunPrint_MidTurnUnarmedBytesIdentical: with the trigger off (nil
// resolver) the main-conversation requests are byte-identical to an armed
// agent whose trigger never fires, and no summariser call is made.
func TestRunPrint_MidTurnUnarmedBytesIdentical(t *testing.T) {
	run := func(ec endCompact) [][]byte {
		b := newMidTurnLaneBackend(t, midTurnSteps()...)
		ag, tracker, sess, store := midTurnLaneFixture(t, b)
		if err := runPrint(context.Background(), ag, tracker, deepseek.ModelV41Flash, false, false,
			"build it", nil, nil, sess, store, ec); err != nil {
			t.Fatalf("runPrint: %v", err)
		}
		if _, summaries := b.counts(); summaries != 0 {
			t.Fatalf("summariser ran %d times without crossing the trigger", summaries)
		}
		return b.rawMains()
	}
	unarmed := run(endCompact{})
	armedUnfired := run(endCompact{threshold: func(string) int { return 1_000_000 }})
	if len(unarmed) != len(armedUnfired) || len(unarmed) != 3 {
		t.Fatalf("request counts %d vs %d, want 3 / 3", len(unarmed), len(armedUnfired))
	}
	for i := range unarmed {
		if string(unarmed[i]) != string(armedUnfired[i]) {
			t.Fatalf("request %d differs between unarmed and armed-unfired:\n%s\n---\n%s", i, unarmed[i], armedUnfired[i])
		}
	}
}

// TestRunJSON_MidTurnNoSaveNeverArms: --no-save has no snapshot to fall back
// on, so the lane leaves its agent unarmed and the round runs uncompacted.
func TestRunJSON_MidTurnNoSaveNeverArms(t *testing.T) {
	b := newMidTurnLaneBackend(t, midTurnSteps()...)
	ag, tracker, sess, store := midTurnLaneFixture(t, b)
	ec := endCompact{threshold: func(string) int { return 5000 }, noSave: true}
	lines := captureRunJSONStdout(t, func() error {
		return runJSON(context.Background(), ag, tracker, deepseek.ModelV41Flash, false, false,
			"build it", nil, nil, sess, store, nil, ec)
	})
	if _, summaries := b.counts(); summaries != 0 {
		t.Fatalf("summariser ran %d times under --no-save", summaries)
	}
	for _, l := range lines {
		if l.Type == "compact" {
			t.Fatalf("compacted under --no-save: %+v", l)
		}
	}
}
