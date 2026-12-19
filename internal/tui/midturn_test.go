package tui

// Mid-turn compaction on the TUI lane (internal/tui/midturn.go;
// docs/design/midturn-compact.md §3.1). A real agent runs against a fake
// httptest upstream: two tool rounds, the second crossing the 5000 trigger,
// then a text answer — the round must compact INSIDE the single Prompt and
// finish by itself on the forked child.
//
// The Model is driven directly (Update + the returned tea.Cmd executed in
// turn) rather than through teatest: the PreCompact hook + Ready ride a
// tea.Cmd, so the handshake only completes when the program actually runs
// the cmds Update hands back. Driving it here keeps that explicit and avoids
// teatest's initialSizeCmd clobbering (docs/pitfalls/tui/initialSizeCmd-…).

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/whyiyhw/seek/internal/compact"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

type tuiMidTurnStep struct {
	tool   string
	text   string
	prompt int
}

type tuiMidTurnBackend struct {
	srv *httptest.Server

	mu        sync.Mutex
	steps     []tuiMidTurnStep
	mains     [][]byte
	summaries int
}

func newTuiMidTurnBackend(t *testing.T, steps ...tuiMidTurnStep) *tuiMidTurnBackend {
	t.Helper()
	b := &tuiMidTurnBackend{steps: steps}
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
		st := tuiMidTurnStep{text: "done", prompt: 10}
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

func (b *tuiMidTurnBackend) counts() (mains, summaries int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.mains), b.summaries
}

func (b *tuiMidTurnBackend) rawMains() [][]byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([][]byte(nil), b.mains...)
}

// tuiReadTool is the minimal Tool the scripted upstream calls.
type tuiReadTool struct{}

func (tuiReadTool) Name() string            { return "read" }
func (tuiReadTool) Description() string     { return "test read" }
func (tuiReadTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (tuiReadTool) Execute(context.Context, json.RawMessage) (string, error) {
	return "file body", nil
}

// driveCmd executes a tea.Cmd and returns the Msg it produced.
func driveCmd(cmd tea.Cmd) tea.Msg { return cmd() }

// printLineBody extracts the text of bubbletea's unexported
// printLineMessage (tea.Println's Msg) via reflection: the TUI commits
// scrollback with tea.Println, so that message is the scrollback.
func printLineBody(msg tea.Msg) (string, bool) {
	v := reflect.ValueOf(msg)
	if v.Kind() != reflect.Struct || !strings.HasSuffix(v.Type().Name(), "printLineMessage") {
		return "", false
	}
	f := v.FieldByName("messageBody")
	if !f.IsValid() || f.Kind() != reflect.String {
		return "", false
	}
	return f.String(), true
}

// driveTurn pumps one submitted turn to completion: it runs the cmds Update
// hands back (including the agent event reader, which blocks on the next
// event) until streamEndMsg lands. It returns every Println line seen, in
// order, so a test can assert the scrollback notices.
func driveTurn(t *testing.T, m *Model, first tea.Cmd) []string {
	t.Helper()
	var lines []string
	ended := false
	var step func(cmd tea.Cmd)
	step = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		msg := driveCmd(cmd)
		switch v := msg.(type) {
		case nil:
			return
		case tea.BatchMsg:
			for _, c := range v {
				step(c)
			}
		default:
			if body, ok := printLineBody(v); ok {
				lines = append(lines, body)
				return
			}
			if _, isEnd := v.(streamEndMsg); isEnd {
				ended = true
			}
			// Every other message (agent event, streamEndMsg, …) goes back
			// through Update; its returned cmds continue the loop.
			next, out := m.Update(v)
			if nm, ok := next.(Model); ok {
				*m = nm
			}
			step(out)
		}
	}
	step(first)
	if !ended {
		t.Fatal("turn never reached streamEndMsg")
	}
	return lines
}

// TestMidTurn_TUICompactsAndContinues: the TUI compacts mid-turn, adopts the
// forked child as its live session, writes both transcripts, and the round
// finishes on the child by itself.
func TestMidTurn_TUICompactsAndContinues(t *testing.T) {
	b := newTuiMidTurnBackend(t,
		tuiMidTurnStep{tool: "c1", prompt: 1000},
		tuiMidTurnStep{tool: "c2", prompt: 6000},
		tuiMidTurnStep{text: "all done", prompt: 300},
	)
	store := persistSessionTestFixture(t)
	ag, err := agent.New(agent.Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(b.srv.URL)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: "sys",
		Tools:        tools.New().Add(tuiReadTool{}),
		AskTools:     true,
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	// The same arming call cmd/seek makes for the TUI lane.
	ag.SetMidTurnCompact(&agent.MidTurnCompact{At: func(string) int { return 5000 }})

	rec := &notifyRecorder{}
	reg := newNotifyRegistry(rec)

	parent := session.New(deepseek.ModelV41Flash, t.TempDir(), "sys", false, false)
	if err := store.Save(parent); err != nil {
		t.Fatalf("seed session: %v", err)
	}

	m := testModel().
		WithAgent(ag).
		WithSession(parent).
		WithStore(store).
		WithAutoCompact(5000).
		WithCustomState(func(m *Model) {
			m.opts.Ctx = context.Background()
			m.opts.Hooks = reg
		}).
		BuildPtr()

	newModel, submitCmd := m.submit("build it")
	if nm, ok := newModel.(Model); ok {
		*m = nm
	}
	lines := driveTurn(t, m, submitCmd)
	joined := strings.Join(lines, "\n")

	if got := m.opts.Session.ID; got == parent.ID || got == "" {
		t.Fatalf("live session did not move to the child: %q (parent %s)", got, parent.ID)
	}
	if m.opts.Session.ParentID != parent.ID {
		t.Errorf("child.ParentID = %q, want %q", m.opts.Session.ParentID, parent.ID)
	}
	if m.streaming {
		t.Error("streaming still true after the round finished")
	}
	if m.lastErr != nil {
		t.Errorf("lastErr = %v", m.lastErr)
	}

	mains, summaries := b.counts()
	if summaries != 1 {
		t.Fatalf("summariser requests = %d, want exactly 1", summaries)
	}
	if mains != 3 {
		t.Fatalf("main requests = %d, want 3", mains)
	}
	// 3rd request = MidTurnBootstrap layout: [system, bootstrap summary,
	// ack, continuation, tail assistant (c2), tail tool result].
	var req struct {
		Messages []deepseek.Message `json:"messages"`
	}
	if err := json.Unmarshal(b.rawMains()[2], &req); err != nil {
		t.Fatalf("decode 3rd request: %v", err)
	}
	msgs := req.Messages
	if len(msgs) != 6 {
		for i, x := range msgs {
			t.Logf("msg[%d] %s %q", i, x.Role, x.Content)
		}
		t.Fatalf("3rd request = %d msgs, want 6", len(msgs))
	}
	if !strings.HasPrefix(msgs[1].Content, compact.BootstrapUserPrefix+"SUMMARY") {
		t.Fatalf("bootstrap turn = %q", msgs[1].Content)
	}
	if agent.MachineUserKind(msgs[3]) != agent.MachineCompactMidTurn || !strings.Contains(msgs[3].Content, "build it") {
		t.Fatalf("continuation turn = %q (kind %v)", msgs[3].Content, agent.MachineUserKind(msgs[3]))
	}
	if len(msgs[4].ToolCalls) == 0 || msgs[4].ToolCalls[0].ID != "c2" || msgs[5].Role != deepseek.RoleTool || msgs[5].ToolCallID != "c2" {
		t.Fatalf("tail not verbatim: assistant=%+v tool=%+v", msgs[4], msgs[5])
	}

	// Scrollback: the start notice, the commit notice, and the answer.
	for _, want := range []string{"compacting mid-turn", "compacted mid-turn: snapshot " + parent.ID, "all done"} {
		if !strings.Contains(joined, want) {
			t.Errorf("scrollback missing %q:\n%s", want, joined)
		}
	}
	// The PreCompact hook fired once, auto, BEFORE the summariser ran.
	if got := rec.Compacts(); len(got) != 1 || got[0].Trigger != "auto" {
		t.Errorf("PreCompact = %+v, want 1 auto", got)
	}

	// Disk: the parent keeps the full history, the child the compacted head
	// plus the answer.
	snap, err := store.Load(parent.ID)
	if err != nil {
		t.Fatalf("load snapshot: %v", err)
	}
	if len(snap.Messages) != 6 {
		t.Errorf("snapshot messages = %d, want the full 6", len(snap.Messages))
	}
	child, err := store.Load(m.opts.Session.ID)
	if err != nil {
		t.Fatalf("load child: %v", err)
	}
	if child.ParentID != parent.ID {
		t.Errorf("on-disk child.ParentID = %q, want %q", child.ParentID, parent.ID)
	}
	if len(child.Messages) != 7 || child.Messages[0].Role != deepseek.RoleSystem ||
		agent.MachineUserKind(child.Messages[3]) != agent.MachineCompactMidTurn {
		t.Errorf("on-disk child = %d msgs, want system + compacted head + answer", len(child.Messages))
	}
}

// TestMidTurn_TUIUnarmedStaysPut: with auto-compact off (nil resolver) the
// agent is unarmed; the same over-trigger script runs uncompacted, no
// summariser call, session id unchanged.
func TestMidTurn_TUIUnarmedStaysPut(t *testing.T) {
	b := newTuiMidTurnBackend(t,
		tuiMidTurnStep{tool: "c1", prompt: 1000},
		tuiMidTurnStep{tool: "c2", prompt: 6000},
		tuiMidTurnStep{text: "all done", prompt: 300},
	)
	store := persistSessionTestFixture(t)
	ag, err := agent.New(agent.Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(b.srv.URL)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: "sys",
		Tools:        tools.New().Add(tuiReadTool{}),
		AskTools:     true,
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	parent := session.New(deepseek.ModelV41Flash, t.TempDir(), "sys", false, false)
	if err := store.Save(parent); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	m := testModel().
		WithAgent(ag).
		WithSession(parent).
		WithStore(store).
		WithCustomState(func(m *Model) { m.opts.Ctx = context.Background() }).
		BuildPtr()
	newModel, submitCmd := m.submit("build it")
	if nm, ok := newModel.(Model); ok {
		*m = nm
	}
	lines := driveTurn(t, m, submitCmd)
	if _, summaries := b.counts(); summaries != 0 {
		t.Fatalf("summariser ran %d times with auto-compact off", summaries)
	}
	if m.opts.Session.ID != parent.ID {
		t.Errorf("session moved to %q with auto-compact off", m.opts.Session.ID)
	}
	if joined := strings.Join(lines, "\n"); !strings.Contains(joined, "all done") {
		t.Errorf("answer missing from scrollback:\n%s", joined)
	}
}
