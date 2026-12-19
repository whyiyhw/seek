package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/deepseek"
	"github.com/whyiyhw/seek/pkg/llm"
)

// slowReadTool is a read-only tool that sleeps for latency before
// returning so tests can distinguish parallel from sequential dispatch
// by measuring wall-clock time.
type slowReadTool struct {
	latency time.Duration
	called  atomic.Int32
}

func (t *slowReadTool) Name() string            { return "slow_read" }
func (t *slowReadTool) Description() string     { return "slow read" }
func (t *slowReadTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (t *slowReadTool) ReadOnly() bool          { return true }
func (t *slowReadTool) Execute(ctx context.Context, _ json.RawMessage) (string, error) {
	t.called.Add(1)
	select {
	case <-time.After(t.latency):
		return "contents", nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// stubTool records the args it received and returns a canned response.
type stubTool struct {
	name   string
	schema string
	gotArg atomic.Pointer[string]
	reply  string
}

func (t *stubTool) Name() string            { return t.name }
func (t *stubTool) Description() string     { return "test tool " + t.name }
func (t *stubTool) Schema() json.RawMessage { return json.RawMessage(t.schema) }
func (t *stubTool) Execute(_ context.Context, raw json.RawMessage) (string, error) {
	s := string(raw)
	t.gotArg.Store(&s)
	return t.reply, nil
}

// twoTurnBackend simulates a DeepSeek server that on the first request
// emits a tool_call delta, and on the second request emits a final text
// answer. Useful for end-to-end agent loop verification.
func twoTurnBackend(t *testing.T) (*httptest.Server, *int32) {
	t.Helper()
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		switch n {
		case 1:
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read","arguments":"{\"path\":\""}}]}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"hello.txt\"}"}}]}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
				``,
				`data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"prompt_cache_hit_tokens":0,"prompt_cache_miss_tokens":10}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
		default:
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"the file says hello"}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
				``,
				`data: {"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":4,"total_tokens":24,"prompt_cache_hit_tokens":8,"prompt_cache_miss_tokens":12}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
		}
	}))
	return srv, &calls
}

func TestAgent_ToolCallFlow(t *testing.T) {
	t.Parallel()
	srv, calls := twoTurnBackend(t)
	defer srv.Close()

	stub := &stubTool{
		name:   "read",
		schema: `{"type":"object"}`,
		reply:  "file contents: hello",
	}
	reg := tools.New().Add(stub)

	ag, err := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("test"), deepseek.WithBaseURL(srv.URL)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: "sys",
		Tools:        reg,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	var (
		seen      []string
		finalText string
		end       AgentEnd
		toolStart ToolExecStart
		toolEnd   ToolExecEnd
	)
	for ev := range ag.Prompt(context.Background(), "what's in hello.txt?") {
		switch e := ev.(type) {
		case AgentStart:
			seen = append(seen, "agent_start")
		case TurnStart:
			seen = append(seen, "turn_start")
		case MessageStart:
			seen = append(seen, "message_start:"+e.Message.Role)
		case MessageDelta:
			if !e.Reasoning {
				finalText += e.Delta
			}
			seen = append(seen, "message_delta")
		case MessageEnd:
			seen = append(seen, "message_end:"+e.Message.Role)
		case ToolExecStart:
			toolStart = e
			seen = append(seen, "tool_start:"+e.Name)
		case ToolExecEnd:
			toolEnd = e
			seen = append(seen, "tool_end:"+e.Name)
		case TurnEnd:
			seen = append(seen, "turn_end")
		case AgentEnd:
			end = e
			seen = append(seen, "agent_end")
		case ErrorEvent:
			t.Fatalf("unexpected error event: %v", e.Err)
		}
	}

	// Backend hit exactly twice.
	if got := atomic.LoadInt32(calls); got != 2 {
		t.Errorf("backend calls = %d, want 2", got)
	}

	// Stub tool was called with the assembled arguments.
	if got := stub.gotArg.Load(); got == nil || *got != `{"path":"hello.txt"}` {
		t.Errorf("tool args = %v, want {\"path\":\"hello.txt\"}", got)
	}

	// Tool start/end correlate by CallID.
	if toolStart.CallID != "call_1" || toolEnd.CallID != "call_1" {
		t.Errorf("tool ids = (%q, %q), want both call_1", toolStart.CallID, toolEnd.CallID)
	}
	if toolEnd.Err != nil {
		t.Errorf("tool end error: %v", toolEnd.Err)
	}

	// Final assistant text reached the consumer.
	if finalText != "the file says hello" {
		t.Errorf("finalText = %q", finalText)
	}

	// AgentEnd totals.
	if end.Turns != 2 {
		t.Errorf("Turns = %d, want 2", end.Turns)
	}
	if end.ToolCalls != 1 {
		t.Errorf("ToolCalls = %d, want 1", end.ToolCalls)
	}
	if end.Usage.PromptTokens != 30 {
		t.Errorf("PromptTokens = %d, want 30", end.Usage.PromptTokens)
	}
	if end.Usage.PromptCacheHitTokens != 8 {
		t.Errorf("PromptCacheHitTokens = %d, want 8", end.Usage.PromptCacheHitTokens)
	}

	// Event ordering: agent_start must precede turn_start; turn_end must
	// follow tool_end on the first turn; agent_end is terminal.
	if seen[0] != "agent_start" || seen[len(seen)-1] != "agent_end" {
		t.Errorf("bad envelope: first=%s last=%s (full=%v)", seen[0], seen[len(seen)-1], seen)
	}
	// Sanity: the assistant message that requested the tool, the tool
	// result message, and the final assistant message all reach MessageEnd.
	assistantEnds := 0
	toolEnds := 0
	for _, s := range seen {
		switch s {
		case "message_end:assistant":
			assistantEnds++
		case "message_end:tool":
			toolEnds++
		}
	}
	if assistantEnds != 2 || toolEnds != 1 {
		t.Errorf("message_end counts: assistant=%d tool=%d, want 2 and 1", assistantEnds, toolEnds)
	}
}

func TestAgent_NoTools_StraightAnswer(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"42"}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			``,
			`data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	ag, _ := New(Config{
		Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
	})

	var text string
	var end AgentEnd
	for ev := range ag.Prompt(context.Background(), "what is 6*7?") {
		switch e := ev.(type) {
		case MessageDelta:
			text += e.Delta
		case AgentEnd:
			end = e
		}
	}
	if text != "42" {
		t.Errorf("text = %q", text)
	}
	if end.Turns != 1 || end.ToolCalls != 0 {
		t.Errorf("Turns=%d ToolCalls=%d", end.Turns, end.ToolCalls)
	}
}

// TestAgent_PreservesReasoningContentOnToolCallTurns is the wire-level
// pin for the V4 thinking-mode contract: when a prior assistant turn
// performed tool_calls, its reasoning_content MUST be replayed in
// subsequent requests (api-docs.deepseek.com/guides/thinking_mode).
// Stripping it would yield a 400 from DeepSeek and brick the session.
//
// The test runs a two-request agent loop. Request 1 returns a
// tool_call + reasoning_content; the agent dispatches the (stub) tool
// and immediately fires Request 2. Request 2's body is captured and
// the prior assistant message inside its `messages` array is asserted
// to STILL carry reasoning_content. Companion check: an earlier
// assistant turn WITHOUT tool_calls in the same history (we inject
// one via InitialMessages) has its reasoning_content STRIPPED, since
// the contract only protects tool-call turns.
func TestAgent_PreservesReasoningContentOnToolCallTurns(t *testing.T) {
	t.Parallel()
	var (
		callCount int32
		req2Body  struct {
			Messages []deepseek.Message `json:"messages"`
		}
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&callCount, 1)
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 2 {
			_ = json.NewDecoder(r.Body).Decode(&req2Body)
		}
		switch n {
		case 1:
			// Stream a tool_call delta WITH reasoning_content interleaved.
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"I should read the file."}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"stub","arguments":"{}"}}]}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
		default:
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"done"}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
		}
	}))
	defer srv.Close()

	reg := tools.New().Add(&stubTool{name: "stub", schema: `{"type":"object"}`, reply: "ok"})
	ag, _ := New(Config{
		Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:  deepseek.ModelV41Flash,
		Tools:  reg,
		InitialMessages: []deepseek.Message{
			// Plain assistant turn (no tool_calls) with reasoning — should
			// be STRIPPED on the wire. Pins the negative case.
			{Role: deepseek.RoleUser, Content: "earlier prompt"},
			{Role: deepseek.RoleAssistant, Content: "earlier answer",
				ReasoningContent: "earlier CoT (drop me)"},
		},
	})

	for range ag.Prompt(context.Background(), "do it") {
	}

	if atomic.LoadInt32(&callCount) != 2 {
		t.Fatalf("expected 2 backend calls (turn 1 → tool, turn 2 → final), got %d", callCount)
	}

	// Locate the two assistant turns in req2Body.Messages and check both contracts.
	var (
		toolCallAssistant *deepseek.Message
		plainAssistant    *deepseek.Message
	)
	for i := range req2Body.Messages {
		m := &req2Body.Messages[i]
		if m.Role != deepseek.RoleAssistant {
			continue
		}
		if len(m.ToolCalls) > 0 {
			toolCallAssistant = m
		} else {
			plainAssistant = m
		}
	}

	if toolCallAssistant == nil {
		t.Fatalf("turn-2 request body missing the tool-call assistant turn; got messages=%+v", req2Body.Messages)
	}
	if toolCallAssistant.ReasoningContent != "I should read the file." {
		t.Errorf("tool-call assistant turn LOST reasoning_content on resend — would 400 from DeepSeek; got %q",
			toolCallAssistant.ReasoningContent)
	}

	if plainAssistant == nil {
		t.Fatalf("turn-2 request body missing the plain assistant turn from InitialMessages; got messages=%+v", req2Body.Messages)
	}
	if plainAssistant.ReasoningContent != "" {
		t.Errorf("plain assistant turn (no tool_calls) should have reasoning_content stripped to save tokens; got %q",
			plainAssistant.ReasoningContent)
	}
}

// TestAgent_ThinkingParamForReasoningModels verifies the agent sends
// {"thinking":{"type":"enabled"}} for reasoning models and omits it
// for fast-chat models. This is the wire-level pin for the V4 routing
// fix — without it, deepseek-reasoner silently falls back to V4-Flash
// (the bug that motivated pkg/deepseek.ShouldEnableThinking).
func TestAgent_ThinkingParamForReasoningModels(t *testing.T) {
	t.Parallel()
	cases := []struct {
		model       string
		wantEnabled bool
	}{
		{deepseek.ModelV41Flash, true},
		// "" resolves to the ModelV41Flash default at construction —
		// thinking travels with the default.
		{"", true},
		// Retired ids (server-routed to V4.1 Flash) and custom names
		// omit the field and inherit the backend's default.
		{"deepseek-v4-pro", false},
		{"deepseek-v4-flash", false},
		{"some-future-custom-model", false},
	}
	for _, c := range cases {
		t.Run(c.model, func(t *testing.T) {
			var captured struct {
				Thinking *deepseek.ThinkingMode `json:"thinking"`
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewDecoder(r.Body).Decode(&captured)
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, strings.Join([]string{
					`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
					``,
					`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
					``,
					`data: [DONE]`,
					``,
				}, "\n"))
			}))
			defer srv.Close()

			ag, _ := New(Config{
				Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
				Model:  c.model,
			})
			for range ag.Prompt(context.Background(), "hi") {
			}

			gotEnabled := captured.Thinking != nil && captured.Thinking.Type == "enabled"
			if gotEnabled != c.wantEnabled {
				t.Errorf("model=%s: thinking enabled = %v (raw=%+v), want %v",
					c.model, gotEnabled, captured.Thinking, c.wantEnabled)
			}
		})
	}
}

// TestBuildToolResultMsg covers the empty-content contract directly.
// The helper exists for exactly this case, so a unit test against it
// (no HTTP, no stream) is the right level of detail to pin the rule:
//
//   - non-empty result → passes through unchanged
//   - empty result + nil error → "(no output)" placeholder
//   - error → "tool error: ..." takes precedence over result
//   - error wins even when the partial result is non-empty
func TestBuildToolResultMsg(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		id   string
		res  string
		err  error
		want string
	}{
		{"normal", "c1", "real content", nil, "real content"},
		{"empty success", "c2", "", nil, emptyToolContentPlaceholder},
		{"error wins over empty result", "c3", "", errors.New("boom"), "tool error: boom"},
		{"error wins over partial result", "c4", "partial", errors.New("boom"), "tool error: boom"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			msg := buildToolResultMsg(c.id, c.res, c.err, nil)
			if msg.Role != deepseek.RoleTool {
				t.Errorf("Role = %q, want %q", msg.Role, deepseek.RoleTool)
			}
			if msg.ToolCallID != c.id {
				t.Errorf("ToolCallID = %q, want %q", msg.ToolCallID, c.id)
			}
			if msg.Content != c.want {
				t.Errorf("Content = %q, want %q", msg.Content, c.want)
			}
		})
	}
}

// TestAgent_EmptyToolResult_WirePresent is the end-to-end regression
// for the "messages[N]: missing field `content`" failure mode we hit
// in the wild: memory_observe returned ("", nil), the agent persisted
// a tool message with Content="", and on the next turn DeepSeek
// rejected the request because omitempty stripped the `content` key
// from the wire body. This test captures the second-turn request and
// asserts the tool message has a `content` field with the placeholder.
func TestAgent_EmptyToolResult_WirePresent(t *testing.T) {
	t.Parallel()
	var (
		callCount     atomic.Int32
		secondReqBody []byte
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := callCount.Add(1)
		if n == 2 {
			secondReqBody, _ = io.ReadAll(r.Body)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		switch n {
		case 1:
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"memory_observe","arguments":"{}"}}]}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
		default:
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
		}
	}))
	defer srv.Close()

	silent := &stubTool{name: "memory_observe", schema: `{"type":"object"}`, reply: ""}
	reg := tools.New().Add(silent)

	ag, _ := New(Config{
		Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:  deepseek.ModelV41Flash,
		Tools:  reg,
	})
	for ev := range ag.Prompt(context.Background(), "go") {
		if e, ok := ev.(ErrorEvent); ok {
			t.Fatalf("unexpected error event: %v", e.Err)
		}
	}

	// In-memory history must already have the placeholder so a session
	// save/resume round-trip doesn't re-introduce the bug.
	var toolMsgs int
	for _, m := range ag.Messages() {
		if m.Role == deepseek.RoleTool {
			toolMsgs++
			if m.Content == "" {
				t.Errorf("in-memory tool message has empty Content")
			}
		}
	}
	if toolMsgs != 1 {
		t.Fatalf("expected exactly 1 tool message in history, got %d", toolMsgs)
	}

	// The wire body for turn 2 must contain a `content` field on the
	// tool message. We do a structural decode rather than a substring
	// match so a future Message field reorder can't false-pass.
	var body struct {
		Messages []map[string]json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(secondReqBody, &body); err != nil {
		t.Fatalf("decode 2nd req body: %v\n%s", err, secondReqBody)
	}
	var sawToolWithContent bool
	for _, m := range body.Messages {
		role, _ := m["role"]
		if string(role) != `"tool"` {
			continue
		}
		content, present := m["content"]
		if !present {
			t.Errorf("tool message on the wire is missing `content` field: %+v", m)
			continue
		}
		if len(content) == 0 || string(content) == `""` {
			t.Errorf("tool message `content` is empty on the wire: %s", content)
			continue
		}
		sawToolWithContent = true
	}
	if !sawToolWithContent {
		t.Errorf("no tool-role message with non-empty content in 2nd request body")
	}
}

// TestAgent_EffortOverridesThinking covers the /effort wire contract:
//   - Effort="" sends no reasoning_effort and only enables Thinking when
//     ShouldEnableThinking(Model) returns true (the old behaviour).
//   - Effort="high"/"max" forces Thinking on AND sets reasoning_effort —
//     even on a model that wouldn't think on its own (here: a retired
//     id, i.e. an unknown model). The explicit user intent ("I want
//     this turn to think harder") trumps the model's stock default.
//   - SetEffort changes the value visible on the very next prompt,
//     without rebuilding the agent.
func TestAgent_EffortOverridesThinking(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name              string
		model             string
		effort            string
		wantThinking      bool
		wantReasoningSent string // "" means field absent
	}{
		{"empty effort on flash → thinking on, no effort", deepseek.ModelV41Flash, "", true, ""},
		{"empty effort on retired id → no thinking (unknown model)", "deepseek-v4-pro", "", false, ""},
		{"high on flash → thinking on, effort=high", deepseek.ModelV41Flash, "high", true, "high"},
		// "low" is the cheapest reasoning rung and the one a one-shot
		// judge batch pins (cmd/seek --effort low, card c_trrsn7). It
		// must reach the wire verbatim, like every other explicit level.
		{"low on flash → thinking on, effort=low", deepseek.ModelV41Flash, "low", true, "low"},
		{"max on flash → thinking on, effort=max", deepseek.ModelV41Flash, "max", true, "max"},
		{"max on retired id → effort still forces thinking", "deepseek-v4-pro", "max", true, "max"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var captured struct {
				Thinking        *deepseek.ThinkingMode `json:"thinking"`
				ReasoningEffort string                 `json:"reasoning_effort"`
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewDecoder(r.Body).Decode(&captured)
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, strings.Join([]string{
					`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
					``,
					`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
					``,
					`data: [DONE]`,
					``,
				}, "\n"))
			}))
			defer srv.Close()

			ag, _ := New(Config{
				Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
				Model:  c.model,
				Effort: c.effort,
			})
			for range ag.Prompt(context.Background(), "hi") {
			}

			gotThinking := captured.Thinking != nil && captured.Thinking.Type == "enabled"
			if gotThinking != c.wantThinking {
				t.Errorf("thinking enabled = %v, want %v (Thinking=%+v)",
					gotThinking, c.wantThinking, captured.Thinking)
			}
			if captured.ReasoningEffort != c.wantReasoningSent {
				t.Errorf("reasoning_effort = %q, want %q",
					captured.ReasoningEffort, c.wantReasoningSent)
			}
		})
	}
}

// TestAgent_SetEffortVisibleNextPrompt pins that flipping effort
// between turns takes effect immediately (no rebuild needed). Without
// this, /effort would feel "sticky" — the user toggles max, sends a
// prompt, and the agent quietly keeps running at the prior level.
func TestAgent_SetEffortVisibleNextPrompt(t *testing.T) {
	t.Parallel()
	var lastEffort string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ReasoningEffort string `json:"reasoning_effort"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		lastEffort = body.ReasoningEffort
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	ag, _ := New(Config{
		Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:  deepseek.ModelV41Flash,
	})
	for range ag.Prompt(context.Background(), "hi") {
	}
	if lastEffort != "" {
		t.Errorf("turn 1: expected no effort, got %q", lastEffort)
	}

	ag.SetEffort("max")
	if got := ag.Effort(); got != "max" {
		t.Errorf("Effort() after SetEffort: got %q, want %q", got, "max")
	}
	for range ag.Prompt(context.Background(), "again") {
	}
	if lastEffort != "max" {
		t.Errorf("turn 2: expected effort=max, got %q", lastEffort)
	}
}

func TestAgent_Reset_PreservesSystemDropsSystemInHistory(t *testing.T) {
	t.Parallel()
	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL("http://unused")),
		SystemPrompt: "you are seek",
	})
	// Seed the agent with messages as if a few turns ran.
	ag.messages = append(ag.messages,
		deepseek.Message{Role: deepseek.RoleUser, Content: "first"},
		deepseek.Message{Role: deepseek.RoleAssistant, Content: "reply"},
	)

	ag.Reset([]deepseek.Message{
		{Role: deepseek.RoleSystem, Content: "should-be-dropped"},
		{Role: deepseek.RoleUser, Content: "summary"},
		{Role: deepseek.RoleAssistant, Content: "ack"},
	})

	got := ag.Messages()
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3 (system + 2)", len(got))
	}
	if got[0].Role != deepseek.RoleSystem || got[0].Content != "you are seek" {
		t.Errorf("system prompt not preserved: %+v", got[0])
	}
	if got[1].Content != "summary" || got[2].Content != "ack" {
		t.Errorf("history mismatch: %+v", got)
	}
}

func TestAgent_Reset_EmptyHistoryLeavesJustSystem(t *testing.T) {
	t.Parallel()
	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL("http://unused")),
		SystemPrompt: "sys",
	})
	ag.messages = append(ag.messages, deepseek.Message{Role: deepseek.RoleUser, Content: "x"})
	ag.Reset(nil)
	got := ag.Messages()
	if len(got) != 1 || got[0].Role != deepseek.RoleSystem {
		t.Errorf("expected [system], got %+v", got)
	}
}

func TestAgent_Summarise_ReturnsContentDoesNotMutateHistory(t *testing.T) {
	t.Parallel()
	// Non-streaming Chat endpoint returns one assistant message.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify request body has both the real history AND the appended
		// summariser user turn — i.e. Summarise didn't accidentally
		// truncate context before asking.
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "earlier work") {
			t.Errorf("request body missing seeded history: %s", string(body))
		}
		if !strings.Contains(string(body), "Summarise the conversation") {
			t.Errorf("request body missing summariser prompt: %s", string(body))
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{
			"id":"x","model":"deepseek-v4-flash",
			"choices":[{"index":0,"message":{"role":"assistant","content":"## briefing\n- goal: X"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":50,"completion_tokens":12,"total_tokens":62}
		}`)
	}))
	defer srv.Close()

	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
	})
	ag.messages = append(ag.messages,
		deepseek.Message{Role: deepseek.RoleUser, Content: "do earlier work"},
		deepseek.Message{Role: deepseek.RoleAssistant, Content: "ok"},
	)
	before := len(ag.messages)

	summary, usage, err := ag.Summarise(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "briefing") {
		t.Errorf("summary = %q", summary)
	}
	if usage.PromptTokens != 50 || usage.CompletionTokens != 12 {
		t.Errorf("usage = %+v", usage)
	}
	if len(ag.messages) != before {
		t.Errorf("Summarise mutated history: len %d → %d", before, len(ag.messages))
	}
}

// TestAgent_CancelDuringToolCallStreamDoesNotPoisonHistory guards the
// "An assistant message with 'tool_calls' must be followed by tool
// messages" regression. The server streams an assistant message that
// is mid-way through emitting a tool_call delta; the test cancels
// ctx before [DONE] arrives. We then verify that:
//
//   - the agent's history does NOT end with a tool_calls-bearing
//     assistant message (which would orphan tool_call_ids); and
//   - a follow-up Prompt against a normal server succeeds, proving
//     the session is still usable.
func TestAgent_CancelDuringToolCallStreamDoesNotPoisonHistory(t *testing.T) {
	t.Parallel()
	// First server: streams a tool_call delta then blocks forever.
	// The test cancels ctx to trigger the cleanup path.
	firstBlock := make(chan struct{})
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_x","type":"function","function":{"name":"edit","arguments":"{\"path\":\""}}]}}]}`+"\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		// Hold the connection open until the test cancels.
		select {
		case <-firstBlock:
		case <-r.Context().Done():
		}
	}))
	defer first.Close()
	defer close(firstBlock)

	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(first.URL)),
		SystemPrompt: "sys",
	})

	ctx, cancel := context.WithCancel(context.Background())
	stream := ag.Prompt(ctx, "do something that triggers a tool call")

	// Wait until we see the tool-call delta, then cancel — that's
	// the exact race the bug fired in.
	gotToolCallDelta := make(chan struct{})
	go func() {
		for ev := range stream {
			if _, ok := ev.(MessageStart); ok {
				close(gotToolCallDelta)
				return
			}
		}
	}()
	select {
	case <-gotToolCallDelta:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("never saw MessageStart from blocking server")
	}
	cancel()

	// Drain the channel.
	for range stream {
	}

	hist := ag.Messages()
	if n := len(hist); n == 0 {
		t.Fatalf("history empty after cancel")
	}
	last := hist[len(hist)-1]
	if last.Role == deepseek.RoleAssistant && len(last.ToolCalls) > 0 {
		t.Errorf("history left with orphan tool_calls assistant message: %+v", last)
	}
	// The user message MAY or MAY NOT be in history depending on
	// where exactly the cancel landed; the load-bearing assertion is
	// just "no orphan tool_calls". If the user message is present
	// without an assistant reply, that's fine — the next turn will
	// send it together with a new prompt.

	// Second server: a normal happy-path turn. If the history above
	// is well-formed, this Prompt should succeed without DeepSeek
	// rejecting it.
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		body, _ := io.ReadAll(r.Body)
		// Sanity: the request body MUST NOT contain a dangling
		// assistant tool_calls message. Test the literal field name
		// — that's what DeepSeek would reject on.
		if strings.Contains(string(body), `"role":"assistant"`) &&
			strings.Contains(string(body), `"tool_calls"`) {
			t.Errorf("follow-up request includes orphan assistant tool_calls: %s", string(body))
		}
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			``,
			`data: {"choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer second.Close()

	// Point the client at the second server. We do this by
	// rebuilding the agent with the same history — same shape as
	// what would happen if the user saved + resumed.
	ag2, _ := New(Config{
		Client:          deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(second.URL)),
		SystemPrompt:    "sys",
		InitialMessages: hist,
	})

	var sawError bool
	for ev := range ag2.Prompt(context.Background(), "still there?") {
		if _, ok := ev.(ErrorEvent); ok {
			sawError = true
		}
	}
	if sawError {
		t.Errorf("follow-up Prompt errored after cancel cleanup")
	}
}

// streamingStub is a Tool that also implements tools.StreamingTool —
// used to verify the agent routes deltas through as ToolDelta events.
type streamingStub struct {
	stubTool
	chunks []tools.StreamDelta
}

func (s *streamingStub) ExecuteStream(_ context.Context, _ json.RawMessage, push func(tools.StreamDelta) error) (string, error) {
	for _, d := range s.chunks {
		if err := push(d); err != nil {
			return "", err
		}
	}
	return "final result", nil
}

// TestAgent_StreamingTool_RoutesToolDeltaEvents pins the contract
// dispatchTool relies on: when a tool implements tools.StreamingTool,
// the agent must surface its intermediate output as ToolDelta events
// in-order between the matching ToolExecStart and ToolExecEnd.
func TestAgent_StreamingTool_RoutesToolDeltaEvents(t *testing.T) {
	t.Parallel()
	// Server: emits one tool_call delta for "stream_me" then closes.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_z","type":"function","function":{"name":"stream_me","arguments":"{}"}}]}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			``,
			`data: {"choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	streamer := &streamingStub{
		stubTool: stubTool{name: "stream_me", schema: `{}`},
		chunks: []tools.StreamDelta{
			{Delta: "thinking...", Reasoning: true},
			{Delta: " more thoughts", Reasoning: true},
			{Delta: "the answer", Reasoning: false},
		},
	}
	reg := tools.New().Add(streamer)

	ag, _ := New(Config{
		Client:   deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Tools:    reg,
		MaxTurns: 1,
	})

	var (
		seen     []string // event-type names in order
		deltas   []ToolDelta
		startCID string
		endCID   string
	)
	for ev := range ag.Prompt(context.Background(), "go") {
		switch e := ev.(type) {
		case ToolExecStart:
			seen = append(seen, "start")
			startCID = e.CallID
		case ToolDelta:
			seen = append(seen, "delta")
			deltas = append(deltas, e)
		case ToolExecEnd:
			seen = append(seen, "end")
			endCID = e.CallID
		}
	}

	// Event order must be start → delta* → end (no reordering across
	// goroutine boundaries — the pump goroutine in dispatchTool MUST
	// fully drain before ToolExecEnd lands).
	if got := strings.Join(seen, ","); got != "start,delta,delta,delta,end" {
		t.Errorf("event order = %q, want start,delta×3,end", got)
	}
	if startCID != "call_z" || endCID != "call_z" {
		t.Errorf("CallIDs mismatched: start=%q end=%q", startCID, endCID)
	}
	if len(deltas) != 3 ||
		deltas[0].Delta != "thinking..." || !deltas[0].Reasoning ||
		deltas[1].Delta != " more thoughts" || !deltas[1].Reasoning ||
		deltas[2].Delta != "the answer" || deltas[2].Reasoning {
		t.Errorf("delta sequence wrong: %+v", deltas)
	}
	for _, d := range deltas {
		if d.CallID != "call_z" {
			t.Errorf("delta CallID = %q, want call_z", d.CallID)
		}
		if d.Name != "stream_me" {
			t.Errorf("delta Name = %q, want stream_me", d.Name)
		}
	}
}

// --- Boundary stress: paths to corrupt state -----------------------
//
// The orphan-tool_calls regression (commit 986a485) lived under green
// CI for weeks because the suite only covered the happy-path stream
// shape. The tests below exercise every way runTurn can return an
// assistant message whose finish_reason disagrees with its tool_calls
// — ctx-cancel was just one of them. Each test asserts the same
// invariant: history MUST NOT end with an assistant message that
// carries unverified tool_calls, and a follow-up Prompt against the
// same agent must succeed.

// agentTurnResult drains every event off an agent.Prompt channel and
// returns a categorized summary. Pulled out so the assertions in each
// test stay readable.
type agentTurnResult struct {
	events    []string // event-type names in order
	errors    []error
	toolEnds  []ToolExecEnd
	assistant deepseek.Message // last MessageEnd carrying a non-empty assistant
}

func drainAgent(stream <-chan Event) agentTurnResult {
	var r agentTurnResult
	for ev := range stream {
		switch e := ev.(type) {
		case AgentStart:
			r.events = append(r.events, "AgentStart")
		case TurnStart:
			r.events = append(r.events, "TurnStart")
		case MessageStart:
			r.events = append(r.events, "MessageStart")
		case MessageDelta:
			r.events = append(r.events, "MessageDelta")
		case MessageEnd:
			r.events = append(r.events, "MessageEnd")
			if e.Message.Role == deepseek.RoleAssistant {
				r.assistant = e.Message
			}
		case ToolExecStart:
			r.events = append(r.events, "ToolExecStart")
		case ToolExecEnd:
			r.events = append(r.events, "ToolExecEnd")
			r.toolEnds = append(r.toolEnds, e)
		case ToolDelta:
			r.events = append(r.events, "ToolDelta")
		case TurnEnd:
			r.events = append(r.events, "TurnEnd")
		case AgentEnd:
			r.events = append(r.events, "AgentEnd")
		case ErrorEvent:
			r.events = append(r.events, "ErrorEvent")
			r.errors = append(r.errors, e.Err)
		}
	}
	return r
}

// assertNoOrphanToolCalls is the load-bearing assertion shared by
// every boundary-stress test: the agent's history must NEVER end with
// an assistant message that has tool_calls but no matching tool
// result messages after it. That's exactly the shape DeepSeek rejects.
func assertNoOrphanToolCalls(t *testing.T, hist []deepseek.Message) {
	t.Helper()
	if len(hist) == 0 {
		return
	}
	for i, m := range slices.Backward(hist) {
		if m.Role != deepseek.RoleAssistant || len(m.ToolCalls) == 0 {
			continue
		}
		// Found an assistant message with tool_calls. Every ID must
		// be matched by a tool message later in the slice.
		needed := map[string]bool{}
		for _, tc := range m.ToolCalls {
			needed[tc.ID] = true
		}
		for j := i + 1; j < len(hist); j++ {
			if hist[j].Role == deepseek.RoleTool {
				delete(needed, hist[j].ToolCallID)
			}
		}
		if len(needed) > 0 {
			t.Errorf("orphan tool_calls in history at index %d: unmatched IDs %v\nhistory: %+v",
				i, needed, hist)
		}
		return
	}
}

// happyChatServer emits a single content delta + finish=stop. Used to
// confirm that an agent whose history survived a corrupt turn can
// still run a follow-up turn without being rejected by the API. Also
// asserts on the request body that no orphan tool_calls leaked.
func happyChatServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"role":"assistant"`) &&
			strings.Contains(string(body), `"tool_calls"`) {
			t.Errorf("follow-up request leaked orphan assistant tool_calls: %s", string(body))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			``,
			`data: {"choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
}

// TestAgent_StreamTruncatedMidToolCall is the non-ctx-cancel sibling
// of 986a485's regression test. The server flushes a tool_call delta
// and then closes the connection — no [DONE], no finish_reason, no
// user cancellation. Pre-fix, the agent appended the orphan assistant
// and the session was bricked.
func TestAgent_StreamTruncatedMidToolCall(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_t","type":"function","function":{"name":"edit","arguments":"{\"path\":\"x\"}"}}]}}]}`+"\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		// Close the response without sending finish_reason or [DONE].
		// httptest closes when the handler returns.
	}))
	defer srv.Close()

	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
	})
	res := drainAgent(ag.Prompt(context.Background(), "trigger a tool"))
	if len(res.errors) == 0 {
		t.Errorf("expected ErrorEvent for truncated stream; events=%v", res.events)
	}
	// Card c_7kco3z deliberately left this shape alone: only
	// finish_reason="length" is salvageable. A hang-up mid-tool-call has
	// NO known reason, so the turn still dies with the refusal.
	if len(res.errors) > 0 && !strings.Contains(res.errors[0].Error(), "refusing to commit turn") {
		t.Errorf("non-length truncation must keep the death sentence, got: %v", res.errors)
	}
	assertNoOrphanToolCalls(t, ag.Messages())

	// Follow-up: the agent must still be usable. Build a clean server
	// and prove the request body contains no orphan tool_calls.
	second := happyChatServer(t)
	defer second.Close()
	ag2, _ := New(Config{
		Client:          deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(second.URL)),
		SystemPrompt:    "sys",
		InitialMessages: ag.Messages(),
	})
	res2 := drainAgent(ag2.Prompt(context.Background(), "retry"))
	if len(res2.errors) > 0 {
		t.Errorf("follow-up Prompt errored: %v", res2.errors)
	}
}

// TestAgent_FinishReasonMismatch_DropsOrphanToolCalls covers the
// defensive case where the server emits tool_calls AND a non-matching
// finish_reason in the same stream — should never happen per spec
// but we don't trust the spec to hold across proxies / SDKs.
func TestAgent_FinishReasonMismatch_DropsOrphanToolCalls(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, strings.Join([]string{
			// Tool-call delta…
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_m","type":"function","function":{"name":"edit","arguments":"{}"}}]}}]}`,
			``,
			// …but finish_reason says "stop", not "tool_calls".
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			``,
			`data: {"choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
	})
	res := drainAgent(ag.Prompt(context.Background(), "go"))
	if len(res.errors) == 0 {
		t.Errorf("expected ErrorEvent for finish=stop with tool_calls present")
	}
	// The error message should name what went wrong so an operator
	// can tell at a glance from the TUI scrollback.
	if len(res.errors) > 0 {
		msg := res.errors[0].Error()
		if !strings.Contains(msg, "tool_call") || !strings.Contains(msg, "stop") {
			t.Errorf("error message lacks diagnostic detail: %q", msg)
		}
	}
	assertNoOrphanToolCalls(t, ag.Messages())
}

// TestAgent_DecodeErrorMidStream_DropsTurn pins behaviour for the
// SSE-decode-failure path. ChatStream surfaces finish_reason like
// "decode_error:..." in that case, which the new invariant treats as
// "anything that isn't 'tool_calls' means drop the tool_calls".
func TestAgent_DecodeErrorMidStream_DropsTurn(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		// Valid tool_call delta first…
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_d","type":"function","function":{"name":"edit","arguments":"{}"}}]}}]}`+"\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		// …then a chunk whose payload is malformed JSON. ChatStream
		// reports finish_reason="decode_error:..." for this.
		io.WriteString(w, "data: {not valid json here\n\n")
	}))
	defer srv.Close()

	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
	})
	res := drainAgent(ag.Prompt(context.Background(), "go"))
	if len(res.errors) == 0 {
		t.Errorf("expected ErrorEvent for decode error mid-stream")
	}
	// Only finish_reason="length" was made salvageable (card c_7kco3z);
	// a decode error after the retry budget keeps the refusal.
	if len(res.errors) > 0 && !strings.Contains(res.errors[0].Error(), "refusing to commit turn") {
		t.Errorf("decode-error path must keep the death sentence, got: %v", res.errors)
	}
	assertNoOrphanToolCalls(t, ag.Messages())
}

// TestAgent_LengthTruncatedToolCalls_SalvagedAndNudged (card c_7kco3z,
// defect 1): the stream emitted two tool_call deltas and then closed with
// finish_reason="length" — the output budget ran out mid-argument (11-21
// session 628903ab on the flash lane: two big Write calls against the 16K
// default). Pre-fix that was a turn-level (and in practice session-level)
// death sentence. Now the unverified calls are dropped, the turn is booked
// with truncationMarker, the model is nudged to resend smaller, and the
// loop continues.
//
// The assertions are the four from the card: no tool executed, no orphan
// tool_call_id on disk, the follow-up request is legal (the fake backend
// answers 400 to any assistant message carrying tool_calls, exactly as the
// real API does), and the nudge actually rode the continuation.
func TestAgent_LengthTruncatedToolCalls_SalvagedAndNudged(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	var secondBody atomic.Pointer[string]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		n := hits.Add(1)
		// Same 400 the real API returns for an orphaned tool_calls turn.
		if strings.Contains(string(body), `"tool_calls"`) {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"message":"An assistant message with 'tool_calls' must be followed by tool messages"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"slow_read","arguments":"{\"p\":\"a\"}"}}]}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_b","type":"function","function":{"name":"slow_read","arguments":"{\"p\":\"b\"}"}}]}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`,
				``,
				`data: {"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":4096,"total_tokens":4105}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
			return
		}
		s := string(body)
		secondBody.Store(&s)
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"recovered"}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			``,
			`data: {"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":2,"total_tokens":11}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	tool := &slowReadTool{}
	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
		Tools:        tools.New().Add(tool),
	})
	res := drainAgent(ag.Prompt(context.Background(), "write two big files"))

	// ① Zero tool executions — the calls were truncated, so they are
	// unverified and must never run.
	if got := tool.called.Load(); got != 0 {
		t.Errorf("tool executed %d time(s), want 0 — truncated tool_calls must not dispatch", got)
	}
	// The only error is the visible truncation notice, NOT the death
	// sentence. Exactly one, so the user sees it once.
	if len(res.errors) != 1 {
		t.Fatalf("errors = %v, want exactly the one visible truncation notice", res.errors)
	}
	msg := res.errors[0].Error()
	if !strings.Contains(msg, "truncated") || !strings.Contains(msg, "max_tokens=") {
		t.Errorf("notice should be the finish=length shape (finish_reason=length, max_tokens=N), got: %q", msg)
	}
	if strings.Contains(msg, "refusing to commit turn") {
		t.Errorf("length truncation must no longer take the death-sentence branch: %q", msg)
	}
	// ② The transcript carries no orphan tool_call_id, and the dropped
	// call batch left a visible marker as the assistant content.
	hist := ag.Messages()
	assertNoOrphanToolCalls(t, hist)
	markers := 0
	for _, m := range hist {
		if m.Role == deepseek.RoleAssistant && m.Content == truncationMarker {
			markers++
			if len(m.ToolCalls) != 0 {
				t.Errorf("salvaged turn must carry no tool_calls, got %d", len(m.ToolCalls))
			}
		}
	}
	if markers != 1 {
		t.Errorf("history holds %d truncation markers, want 1: %+v", markers, hist)
	}
	// ③ The loop actually continued and the follow-up was legal (the
	// backend would have 400'd otherwise): two turns, real recovery.
	if got := hits.Load(); got != 2 {
		t.Fatalf("server hits = %d, want 2 (truncated turn + continuation)", got)
	}
	if n := strings.Count(strings.Join(res.events, ","), "TurnEnd"); n != 2 {
		t.Errorf("TurnEnd count = %d, want 2: %v", n, res.events)
	}
	if n := len(hist); n == 0 || hist[n-1].Role != deepseek.RoleAssistant || hist[n-1].Content != "recovered" {
		t.Errorf("history tail = %+v, want the recovered assistant message", hist)
	}
	// The corrective nudge rode the continuation: without the "one call at
	// a time, smaller arguments" signal the self-heal is just padding.
	body := ""
	if p := secondBody.Load(); p != nil {
		body = *p
	}
	if !strings.Contains(body, "tool_calls 被输出上限截断") || !strings.Contains(body, "max_tokens=") ||
		!strings.Contains(body, "一次一个调用") || !strings.Contains(body, "参数拆小") {
		t.Errorf("continuation request lacks the corrective nudge: %s", body)
	}
	// Session readers must not take the notice for the human (c_eegyfs).
	notices := 0
	for _, m := range hist {
		if MachineUserKind(m) == MachineTruncation {
			notices++
		}
	}
	if notices != 1 {
		t.Errorf("history holds %d recognized truncation notices, want 1: %+v", notices, hist)
	}
}

// TestAgent_LengthTruncatedToolCalls_HardStopsAfterTwo: the upstream
// keeps truncating tool_calls. One salvage is worth self-healing; two in
// a row means the model cannot fit its next step into the budget at all,
// so Prompt stops with a clear error instead of padding the transcript
// forever (same shape as emptyPlaceholderHardStop).
func TestAgent_LengthTruncatedToolCalls_HardStopsAfterTwo(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"tool_calls"`) {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"message":"orphaned tool_calls"}}`)
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"slow_read","arguments":"{\"p\":\"a\"}"}}]}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`,
			``,
			`data: {"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":4096,"total_tokens":4105}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	tool := &slowReadTool{}
	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
		Tools:        tools.New().Add(tool),
	})
	res := drainAgent(ag.Prompt(context.Background(), "write"))
	// Two salvages, then the gate fires on the second.
	if got := hits.Load(); got != truncationHardStop {
		t.Errorf("server hits = %d, want %d (the gate fires on the second consecutive truncation)", got, truncationHardStop)
	}
	if got := tool.called.Load(); got != 0 {
		t.Errorf("tool executed %d time(s), want 0", got)
	}
	if len(res.errors) == 0 {
		t.Fatal("expected the consecutive-truncation hard-stop, got none")
	}
	last := res.errors[len(res.errors)-1].Error()
	if !strings.Contains(last, "截断") || !strings.Contains(last, "停止本回合") {
		t.Errorf("terminal error should be the truncation hard-stop, got: %v", res.errors)
	}
	// Both salvaged turns are committed before the gate fires, so the
	// history stays a valid continuation for whatever the user does next.
	hist := ag.Messages()
	assertNoOrphanToolCalls(t, hist)
	markers := 0
	for _, m := range hist {
		if m.Content == truncationMarker {
			markers++
		}
	}
	if markers != truncationHardStop {
		t.Errorf("history holds %d truncation markers, want %d", markers, truncationHardStop)
	}
}

// TestAgent_LengthTruncatedToolCalls_StreakResetsOnRealTurn: the gate
// counts CONSECUTIVE truncations. A productive turn in between resets the
// streak, so a lane that truncates once and then works must not trip it.
func TestAgent_LengthTruncatedToolCalls_StreakResetsOnRealTurn(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		switch hits.Add(1) {
		case 1, 3:
			// Truncated turn.
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_t","type":"function","function":{"name":"slow_read","arguments":"{}"}}]}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`,
				``,
				`data: {"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":4096,"total_tokens":4105}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
		default:
			if hits.Load() == 2 {
				// A real tool-call turn — productive, so the streak resets.
				io.WriteString(w, strings.Join([]string{
					`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_ok","type":"function","function":{"name":"slow_read","arguments":"{}"}}]}}]}`,
					``,
					`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
					``,
					`data: {"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":5,"total_tokens":14}}`,
					``,
					`data: [DONE]`,
					``,
				}, "\n"))
				return
			}
			// Finally a plain answer, so the round settles.
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"done"}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
				``,
				`data: {"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":2,"total_tokens":11}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
		}
	}))
	defer srv.Close()

	tool := &slowReadTool{}
	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
		Tools:        tools.New().Add(tool),
		MaxTurns:     6,
	})
	res := drainAgent(ag.Prompt(context.Background(), "write"))
	if got := tool.called.Load(); got != 1 {
		t.Errorf("tool executions = %d, want 1 (only the productive turn dispatches)", got)
	}
	// Truncation, productive turn, truncation: no hard-stop — the streak
	// was reset by the productive turn in the middle.
	for _, e := range res.errors {
		if strings.Contains(e.Error(), "停止本回合") {
			t.Fatalf("a non-consecutive truncation must not hard-stop: %v", res.errors)
		}
	}
	assertNoOrphanToolCalls(t, ag.Messages())
}

// TestAgent_EmptyChoicesUsageOnly verifies that a stream yielding no
// content and no tool_calls can never poison the next request: the empty
// assistant message would otherwise leave role=assistant with no content
// and no tool_calls, which DeepSeek rejects with "content or tool_calls
// must be set".
//
// Since card c_jdel6u the exhausted retry no longer errors immediately —
// the turn closes with emptyResponseMarker and the loop continues. Two
// consecutive placeholder turns then trip the hard-stop, which IS an
// error: this test pins that the terminal outcome still surfaces loudly,
// that history never holds a contentless assistant message, and that the
// gate fires only after the per-turn retry budget is spent (2 attempts per
// turn = 4 requests).
func TestAgent_EmptyChoicesUsageOnly(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, cleanEmptySSE())
	}))
	defer srv.Close()

	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
	})
	res := drainAgent(ag.Prompt(context.Background(), "hello"))
	if len(res.errors) == 0 {
		t.Fatal("expected the consecutive-placeholder hard-stop for an always-empty upstream, got none")
	}
	if !strings.Contains(res.errors[0].Error(), "连续空补全占位") {
		t.Errorf("error should be the placeholder hard-stop, got: %v", res.errors[0])
	}
	// Retry budget: each placeholder turn is re-issued once; the gate
	// fires on the second turn — 4 requests total.
	if got := hits.Load(); got != 4 {
		t.Errorf("server hits = %d, want 4 (two turns, one retry each)", got)
	}
	// No orphan tool_calls, and no assistant message with empty content.
	assertNoOrphanToolCalls(t, ag.Messages())
	for _, m := range ag.Messages() {
		if m.Role == deepseek.RoleAssistant && m.Content == "" && len(m.ToolCalls) == 0 {
			t.Errorf("history holds a contentless assistant message: %+v", ag.Messages())
		}
	}
}

// TestAgent_EmptyResponse_RetriedOnceAndRecovers: the first attempt is a
// clean empty (200, finish=stop, no deltas at all); the second streams
// real content. The retry must be invisible in the event stream — one
// MessageStart, one TurnEnd, no ErrorEvent — because attempt 1 emitted
// nothing for the UI to duplicate (see errEmptyResponse).
func TestAgent_EmptyResponse_RetriedOnceAndRecovers(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if hits.Add(1) == 1 {
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
				``,
				`data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":0,"total_tokens":3}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
			return
		}
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"recovered"}}]}`+"\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			``,
			`data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
	})
	res := drainAgent(ag.Prompt(context.Background(), "hello"))
	if len(res.errors) > 0 {
		t.Fatalf("empty retry should recover without an error, got: %v", res.errors)
	}
	if got := hits.Load(); got != 2 {
		t.Errorf("server hits = %d, want 2", got)
	}
	if res.assistant.Content != "recovered" {
		t.Errorf("assistant content = %q, want %q", res.assistant.Content, "recovered")
	}
	if n := strings.Count(strings.Join(res.events, ","), "MessageStart"); n != 1 {
		t.Errorf("MessageStart count = %d, want 1 — the retry must not re-open the block: %v", n, res.events)
	}
	if n := strings.Count(strings.Join(res.events, ","), "TurnEnd"); n != 1 {
		t.Errorf("TurnEnd count = %d, want 1 (one logical turn): %v", n, res.events)
	}
	hist := ag.Messages()
	if n := len(hist); n == 0 || hist[n-1].Content != "recovered" {
		t.Errorf("history tail = %+v, want the recovered assistant message", hist)
	}
}

// cleanEmptySSE is the pure-flake shape: 200, finish=stop, zero deltas.
// Both retry attempts returning this is what exhausts the empty budget.
func cleanEmptySSE() string {
	return strings.Join([]string{
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		``,
		`data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":0,"total_tokens":3}}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")
}

// TestAgent_EmptyResponse_ExhaustedBooksMarkerAndContinues: the retry
// budget is spent and the upstream is STILL empty. Instead of killing the
// turn (which killed whole sessions on the opencode:deepseek-v4.1-flash
// lane, card c_jdel6u), the agent books emptyResponseMarker as a real
// assistant message and keeps going: the next turn's history is non-empty
// and therefore a legal request.
func TestAgent_EmptyResponse_ExhaustedBooksMarkerAndContinues(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if hits.Add(1) <= 2 {
			io.WriteString(w, cleanEmptySSE())
			return
		}
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"recovered"}}]}`+"\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			``,
			`data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
	})
	res := drainAgent(ag.Prompt(context.Background(), "hello"))
	if len(res.errors) > 0 {
		t.Fatalf("exhausted clean empty must self-heal, not error: %v", res.errors)
	}
	// 2 attempts for the placeholder turn + 1 for the recovering turn.
	if got := hits.Load(); got != 3 {
		t.Errorf("server hits = %d, want 3 (retry budget 2, then one recovery turn)", got)
	}
	joined := strings.Join(res.events, ",")
	if strings.Contains(joined, "ErrorEvent") {
		t.Errorf("placeholder turn must not surface an error, events: %v", res.events)
	}
	if n := strings.Count(joined, "TurnEnd"); n != 2 {
		t.Errorf("TurnEnd count = %d, want 2 (placeholder turn + recovering turn): %v", n, res.events)
	}
	// The marker reached the live stream (the TUI commits deltas).
	if n := strings.Count(joined, "MessageDelta"); n < 2 {
		t.Errorf("marker + recovery must both stream deltas, events: %v", res.events)
	}
	// Exactly one marker in history, and it is a legal assistant message.
	hist := ag.Messages()
	markers := 0
	for _, m := range hist {
		if m.Role == deepseek.RoleAssistant && m.Content == emptyResponseMarker {
			markers++
			if len(m.ToolCalls) != 0 {
				t.Errorf("placeholder must carry no tool_calls, got %d", len(m.ToolCalls))
			}
		}
	}
	if markers != 1 {
		t.Errorf("history holds %d empty markers, want exactly 1: %+v", markers, hist)
	}
	if n := len(hist); n == 0 || hist[n-1].Content != "recovered" {
		t.Errorf("history tail = %+v, want the recovered assistant message", hist)
	}
	assertNoOrphanToolCalls(t, ag.Messages())
}

// TestAgent_EmptyResponse_ConsecutivePlaceholdersHardStop: two turns in a
// row closing with the marker means the upstream is broken, not flaking.
// Prompt must stop with an error that names the count, so it is
// distinguishable from a plain empty-response error.
func TestAgent_EmptyResponse_ConsecutivePlaceholdersHardStop(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, cleanEmptySSE())
	}))
	defer srv.Close()

	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
	})
	res := drainAgent(ag.Prompt(context.Background(), "hello"))
	if len(res.errors) == 0 {
		t.Fatalf("two consecutive placeholders must hard-stop, events: %v", res.events)
	}
	if msg := res.errors[0].Error(); !strings.Contains(msg, "连续空补全占位 2 次") {
		t.Errorf("hard-stop error must name the count, got: %v", res.errors[0])
	}
	// 2 attempts per placeholder turn × 2 turns.
	if got := hits.Load(); got != 4 {
		t.Errorf("server hits = %d, want 4 (two turns, two attempts each)", got)
	}
	// Both placeholder turns are committed before the gate fires, so the
	// history stays a valid continuation for whatever the user does next.
	markers := 0
	for _, m := range ag.Messages() {
		if m.Content == emptyResponseMarker {
			markers++
		}
	}
	if markers != 2 {
		t.Errorf("history holds %d markers, want 2", markers)
	}
	assertNoOrphanToolCalls(t, ag.Messages())
}

// TestAgent_EmptyResponse_StreakResetsOnRealContent: the hard-stop counts
// CONSECUTIVE placeholders. A turn that produces real content in between
// resets the streak, so a flaky lane that recovers once must not trip the
// gate on the next placeholder.
func TestAgent_EmptyResponse_StreakResetsOnRealContent(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		// First prompt: hits 1-2 empty (placeholder turn), hit 3 text.
		// Second prompt: hits 4-5 empty (another placeholder turn, allowed
		// because the streak was reset), hit 6 text.
		if n <= 2 || (n >= 4 && n <= 5) {
			io.WriteString(w, cleanEmptySSE())
			return
		}
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"recovered"}}]}`+"\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			``,
			`data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
	})
	// First Prompt: placeholder, then recovery — the streak is reset by
	// the real content.
	res := drainAgent(ag.Prompt(context.Background(), "hello"))
	if len(res.errors) > 0 {
		t.Fatalf("first prompt must self-heal: %v", res.errors)
	}
	// Second Prompt: another single placeholder turn. It must be allowed
	// (streak was reset) rather than tripping the 2-in-a-row gate, and
	// the following turn recovers again.
	res2 := drainAgent(ag.Prompt(context.Background(), "again"))
	if len(res2.errors) > 0 {
		t.Fatalf("a lone placeholder after real content must not hard-stop: %v", res2.errors)
	}
	if n := strings.Count(strings.Join(res2.events, ","), "TurnEnd"); n != 2 {
		t.Errorf("second prompt TurnEnd count = %d, want 2 (placeholder + recovery): %v", n, res2.events)
	}
}

// TestAgent_ReasoningOnlyEmpty_SelfHealsWithoutRetry: reasoning streamed,
// then the response ended with no content. The partial block is already
// visible, so it must NOT be retried (a retry would render the thinking
// twice) — but since card c_7kco3z it is no longer a session death
// sentence either: the marker is booked as the assistant content, the
// loop nudges a continuation, and exactly ONE MessageStart opens the block
// (the reasoning's), so the TUI never double-renders.
func TestAgent_ReasoningOnlyEmpty_SelfHealsWithoutRetry(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		switch hits.Add(1) {
		case 1:
			io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"thinking..."}}]}`+"\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
				``,
				`data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
		default:
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"recovered"}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
				``,
				`data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
		}
	}))
	defer srv.Close()

	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
	})
	res := drainAgent(ag.Prompt(context.Background(), "hello"))
	if len(res.errors) > 0 {
		t.Fatalf("reasoning-only empty must self-heal, not error: %v", res.errors)
	}
	// Exactly one request for the reasoning-only turn (no retry), then the
	// continuation turn: 2 total.
	if got := hits.Load(); got != 2 {
		t.Errorf("server hits = %d, want 2 — the reasoning-only turn must NOT be retried (1 + continuation)", got)
	}
	// The double-render guard, mechanised: the FIRST turn (the reasoning
	// one) opens exactly one assistant block. The recovery turn opens its
	// own, which is correct — what must never happen is a second block
	// carrying the same reasoning.
	firstTurn := res.events
	for i, ev := range res.events {
		if ev == "TurnEnd" {
			firstTurn = res.events[:i]
			break
		}
	}
	if n := strings.Count(strings.Join(firstTurn, ","), "MessageStart"); n != 1 {
		t.Errorf("first turn MessageStart count = %d, want 1 — a second block would double-render the reasoning: %v", n, res.events)
	}
	// History: the reasoning stays on the message (really billed, already
	// rendered) and the marker is the content, so the next request is legal.
	hist := ag.Messages()
	markerIdx := -1
	for i, m := range hist {
		if m.Role == deepseek.RoleAssistant && m.Content == emptyResponseMarker {
			markerIdx = i
			if m.ReasoningContent != "thinking..." {
				t.Errorf("salvaged message lost its reasoning content: %q", m.ReasoningContent)
			}
		}
	}
	if markerIdx < 0 {
		t.Fatalf("history holds no marker content: %+v", hist)
	}
	// Continuation request must be legal: a user turn follows the marker
	// (an assistant tail is a 400 upstream), and no contentless assistant
	// message survives anywhere.
	for _, m := range hist {
		if m.Role == deepseek.RoleAssistant && m.Content == "" && len(m.ToolCalls) == 0 && m.ReasoningContent == "" {
			t.Errorf("history holds a contentless assistant message: %+v", hist)
		}
	}
	assertNoOrphanToolCalls(t, hist)
	if n := len(hist); n == 0 || hist[n-1].Role != deepseek.RoleAssistant || hist[n-1].Content != "recovered" {
		t.Errorf("history tail = %+v, want the recovered assistant message", hist)
	}
}

// safetyRefusalSSE is the fake refusal response: DeepSeek documents the
// safety-check hit as finish_reason "refusal" with no content (the
// client is expected to replace whatever it showed with refusal text).
func safetyRefusalSSE(finish string) string {
	return strings.Join([]string{
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"` + finish + `"}]}`,
		``,
		`data: {"choices":[],"usage":{"prompt_tokens":5,"completion_tokens":0,"total_tokens":5}}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")
}

// TestAgent_SafetyRefusal_TurnEndsNormally is the SC1 acceptance path
// (docs/prd/archive/feature-deepseek-app-api.md §5): with safety_check enabled
// the API can end a response with finish_reason "refusal" and no
// content. That is a legitimate terminal outcome, not a stream failure —
// the agent records the in-band marker as the assistant content and the
// turn ends normally: no ErrorEvent, no retry, no AutoContinue.
func TestAgent_SafetyRefusal_TurnEndsNormally(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	var body atomic.Value // string — the request body as sent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, err := io.ReadAll(r.Body); err == nil {
			body.Store(string(b))
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, safetyRefusalSSE("refusal"))
	}))
	defer srv.Close()

	ag, err := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
		SafetyCheck:  deepseek.SafetyCheckHigh,
		AutoContinue: true,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	res := drainAgent(ag.Prompt(context.Background(), "hello"))

	if len(res.errors) > 0 {
		t.Fatalf("refusal must not surface an error (never-error philosophy), got: %v", res.errors)
	}
	if got := hits.Load(); got != 1 {
		t.Errorf("server hits = %d, want 1 — a refusal must never be retried or auto-continued", got)
	}
	if res.assistant.Content != safetyRefusalMarker {
		t.Errorf("assistant content = %q, want the safety marker %q", res.assistant.Content, safetyRefusalMarker)
	}
	if len(res.assistant.ToolCalls) != 0 {
		t.Errorf("refusal must not carry tool_calls, got %d", len(res.assistant.ToolCalls))
	}
	joined := strings.Join(res.events, ",")
	if strings.Contains(joined, "ErrorEvent") {
		t.Errorf("refusal must not emit an ErrorEvent, events: %v", res.events)
	}
	if !strings.Contains(joined, "TurnEnd") {
		t.Errorf("turn must end normally with TurnEnd, events: %v", res.events)
	}
	// The marker must reach the live stream too: the TUI commits deltas,
	// not MessageEnd's content, so a refusal without a delta would end
	// the turn silently on screen.
	if !strings.Contains(joined, "MessageDelta") {
		t.Errorf("refusal marker must stream as a delta, events: %v", res.events)
	}
	// Transcript: the marker is the last assistant message, so a resumed
	// session (and the next request's history) carries it verbatim.
	hist := ag.Messages()
	if n := len(hist); n == 0 || hist[n-1].Role != deepseek.RoleAssistant || hist[n-1].Content != safetyRefusalMarker {
		t.Errorf("history tail = %+v, want the safety marker as the last assistant message", hist)
	}
	// Wiring: safety_check rode the DeepSeek request.
	sent, _ := body.Load().(string)
	if !strings.Contains(sent, `"safety_check":{"level":"high"}`) {
		t.Errorf("request body missing safety_check: %s", sent)
	}
}

// TestAgent_SafetyRefusal_ContentFilterSamePath: "content_filter" is the
// adjacent-provider spelling of the same terminal outcome and must take
// the identical never-error path — the marker lands, the turn settles.
func TestAgent_SafetyRefusal_ContentFilterSamePath(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, safetyRefusalSSE("content_filter"))
	}))
	defer srv.Close()

	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
	})
	res := drainAgent(ag.Prompt(context.Background(), "hello"))
	if len(res.errors) > 0 {
		t.Fatalf("content_filter must not surface an error, got: %v", res.errors)
	}
	if res.assistant.Content != safetyRefusalMarker {
		t.Errorf("assistant content = %q, want the safety marker", res.assistant.Content)
	}
}

// TestAgent_SafetyCheckOff_AbsentFromRequest: the default (off) lane must
// not send the key at all. Text-only request bytes then stay identical to
// their pre-SC1 shape, which is what keeps existing prefix-cache hits
// hitting (feature-deepseek-app-api.md §5, PRD §7 字节等价 guard).
func TestAgent_SafetyCheckOff_AbsentFromRequest(t *testing.T) {
	t.Parallel()
	var body atomic.Value // string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, err := io.ReadAll(r.Body); err == nil {
			body.Store(string(b))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	ag, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
	})
	res := drainAgent(ag.Prompt(context.Background(), "hello"))
	if len(res.errors) > 0 {
		t.Fatalf("plain turn must not error: %v", res.errors)
	}
	sent, _ := body.Load().(string)
	if strings.Contains(sent, "safety_check") {
		t.Errorf("safety_check must be absent from the body when off: %s", sent)
	}
}

// TestAgent_MalformedToolArgs_RecordedAsToolError covers the
// not-the-orphan but adjacent case: the stream completes cleanly with
// finish=tool_calls, but the arguments string isn't valid JSON. The
// tool's Execute returns an unmarshal error; the agent must record it
// as a tool result message so the next turn carries it back to the
// model, which can then correct itself.
func TestAgent_MalformedToolArgs_RecordedAsToolError(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_bad","type":"function","function":{"name":"strict","arguments":"{not-json"}}]}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			``,
			`data: {"choices":[],"usage":{"prompt_tokens":5,"completion_tokens":5,"total_tokens":10}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	// A strict tool that fails json.Unmarshal on malformed input —
	// the realistic shape of any production tool.
	strict := &strictArgsTool{name: "strict"}
	reg := tools.New().Add(strict)

	ag, _ := New(Config{
		Client:   deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Tools:    reg,
		MaxTurns: 1,
	})
	res := drainAgent(ag.Prompt(context.Background(), "use the tool"))

	// No ErrorEvent at the agent level — tool errors aren't agent
	// errors. They flow back as tool result messages.
	if len(res.errors) > 0 {
		t.Errorf("agent-level error fired for tool error (should be a tool result instead): %v", res.errors)
	}
	if len(res.toolEnds) != 1 || res.toolEnds[0].Err == nil {
		t.Fatalf("expected one ToolExecEnd with a non-nil error, got %+v", res.toolEnds)
	}
	hist := ag.Messages()
	last := hist[len(hist)-1]
	if last.Role != deepseek.RoleTool {
		t.Fatalf("last message should be tool result, got role=%s", last.Role)
	}
	if !strings.Contains(last.Content, "tool error") {
		t.Errorf("tool result missing error marker: %q", last.Content)
	}
	// History shape MUST be API-valid: every tool_call_id matched.
	assertNoOrphanToolCalls(t, hist)
}

// strictArgsTool is a Tool that returns a JSON-unmarshal error on
// malformed input. Modelled on a typical production tool —
// internal/tools/listdir, read, etc. all do this.
type strictArgsTool struct {
	name string
}

func (t *strictArgsTool) Name() string            { return t.name }
func (t *strictArgsTool) Description() string     { return "strict" }
func (t *strictArgsTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (t *strictArgsTool) Execute(_ context.Context, raw json.RawMessage) (string, error) {
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", err
	}
	return "ok", nil
}

// TestAgent_MultiTurn_RoundTripsCleanHistory exercises the resume
// path the user actually relies on: run a turn that includes a tool
// call, take the resulting history, seed a fresh agent with it
// (mimicking --resume), and run another turn. The follow-up request
// must be API-valid (no orphan tool_calls).
//
// This is the load-bearing integration scenario: if any of the
// earlier tests in this file regress, this one catches the end-to-end
// effect for the user.
func TestAgent_MultiTurn_RoundTripsCleanHistory(t *testing.T) {
	t.Parallel()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"role":"assistant"`) &&
			strings.Contains(string(body), `"tool_calls"`) {
			// Body contains an assistant tool_calls message. Make
			// sure each tool_call_id is matched by a tool message
			// somewhere later in the JSON. The simplest sufficient
			// check is "if you see call_X in tool_calls, also see it
			// in tool_call_id". Crude but effective.
			for _, id := range []string{"call_1"} {
				if strings.Count(string(body), id) < 2 {
					t.Errorf("turn %d body has unbalanced tool_call_id %s: %s",
						calls, id, string(body))
				}
			}
		}

		w.Header().Set("Content-Type", "text/event-stream")
		switch calls {
		case 1:
			// First turn: emit a tool_call.
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"strict","arguments":"{}"}}]}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
				``,
				`data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":3,"total_tokens":6}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
		default:
			// Second turn (after tool result fed back): final answer.
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"all done"}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
				``,
				`data: {"choices":[],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
		}
	}))
	defer srv.Close()

	reg := tools.New().Add(&strictArgsTool{name: "strict"})

	// First agent runs the full tool-using turn.
	ag1, _ := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt: "sys",
		Tools:        reg,
	})
	res1 := drainAgent(ag1.Prompt(context.Background(), "use the tool"))
	if len(res1.errors) > 0 {
		t.Fatalf("first turn errored: %v", res1.errors)
	}
	hist := ag1.Messages()
	assertNoOrphanToolCalls(t, hist)

	// Second agent is constructed from the first's history — same
	// thing that --resume / --continue does in cmd/seek.
	ag2, _ := New(Config{
		Client:          deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		SystemPrompt:    "sys",
		Tools:           reg,
		InitialMessages: hist,
	})
	res2 := drainAgent(ag2.Prompt(context.Background(), "anything else?"))
	if len(res2.errors) > 0 {
		t.Fatalf("resumed turn errored: %v", res2.errors)
	}
	assertNoOrphanToolCalls(t, ag2.Messages())
}

func TestAgent_UnknownToolErrorsCleanly(t *testing.T) {
	t.Parallel()
	// LLM asks to call a tool we didn't register.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"c","type":"function","function":{"name":"nope","arguments":"{}"}}]}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			``,
			`data: {"choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	// Register a different tool so Tools != nil.
	reg := tools.New().Add(&stubTool{name: "other", schema: `{}`, reply: "x"})

	ag, _ := New(Config{
		Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Tools:  reg,
		// Bound the loop so the assistant doesn't keep getting hit.
		MaxTurns: 1,
	})

	var toolEnd ToolExecEnd
	for ev := range ag.Prompt(context.Background(), "x") {
		if e, ok := ev.(ToolExecEnd); ok {
			toolEnd = e
		}
	}
	if toolEnd.Err == nil {
		t.Fatal("expected unknown-tool error")
	}
	if !strings.Contains(toolEnd.Err.Error(), "unknown tool") {
		t.Errorf("err = %v, want unknown tool", toolEnd.Err)
	}
}

// TestAgent_ParallelReadOnlyDispatch proves that when the LLM returns
// multiple read-only tool calls in one turn the agent dispatches them
// concurrently. With toolCount tools each sleeping toolLatency the
// total elapsed time must be less than toolCount×toolLatency — a bound
// that would be violated if dispatch were sequential.
func TestAgent_ParallelReadOnlyDispatch(t *testing.T) {
	t.Parallel()
	const (
		toolCount   = 3
		toolLatency = 50 * time.Millisecond
	)

	// Backend turn 1: emit three slow_read tool calls.
	// Turn 2: final text answer.
	var backendCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		n := backendCalls.Add(1)
		switch n {
		case 1:
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_p1","type":"function","function":{"name":"slow_read","arguments":"{}"}}]}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_p2","type":"function","function":{"name":"slow_read","arguments":"{}"}}]}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":2,"id":"call_p3","type":"function","function":{"name":"slow_read","arguments":"{}"}}]}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
				``,
				`data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
		default:
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"done"}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
				``,
				`data: {"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":1,"total_tokens":21}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
		}
	}))
	defer srv.Close()

	tool := &slowReadTool{latency: toolLatency}
	reg := tools.New().Add(tool)

	ag, err := New(Config{
		Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Tools:  reg,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	start := time.Now()
	res := drainAgent(ag.Prompt(context.Background(), "read three files"))
	elapsed := time.Since(start)

	if len(res.errors) > 0 {
		t.Fatalf("unexpected errors: %v", res.errors)
	}

	// All three tools must have been called.
	if got := tool.called.Load(); got != toolCount {
		t.Errorf("tool called %d times, want %d", got, toolCount)
	}

	// Parallel: elapsed must be less than sequential lower bound.
	sequential := time.Duration(toolCount) * toolLatency
	if elapsed >= sequential {
		t.Errorf("dispatch appears sequential: elapsed=%v >= sequential_bound=%v", elapsed, sequential)
	}

	// Tool results must appear in the original call order (call_p1, p2, p3).
	hist := ag.Messages()
	assertNoOrphanToolCalls(t, hist)
	var toolIDs []string
	for _, m := range hist {
		if m.Role == deepseek.RoleTool {
			toolIDs = append(toolIDs, m.ToolCallID)
		}
	}
	want := []string{"call_p1", "call_p2", "call_p3"}
	if len(toolIDs) != len(want) {
		t.Fatalf("tool result count = %d, want %d", len(toolIDs), len(want))
	}
	for i, id := range toolIDs {
		if id != want[i] {
			t.Errorf("tool result[%d] = %q, want %q", i, id, want[i])
		}
	}
}

func TestModeReminder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		label string
		want  string
	}{
		{"", ""},
		{"ask", ""},
		{"unknown", ""},
		{"yolo", "\n\n[Mode: yolo — write, edit, and bash are unrestricted.]"},
		{"plan", "\n\n[Mode: plan — read-only. Do not call write, edit, or bash; produce a plan instead.]"},
		{"plan-analyze", "\n\n[Mode: plan-analyze — read context to define the problem and design a solution. Call propose(problem, steps) when you have enough context; use ask_user to clarify ambiguity. No writes until the user approves a plan.]"},
		{"plan-execute", "\n\n[Mode: plan-execute — the user approved your plan. Execute it step by step, narrating progress in chat. If the user signals disagreement, first summarize what's already done in chat, then call propose() again to re-plan. Stay within the approved scope; if you need to do something the plan didn't cover, re-propose before doing it.]"},
	}
	for _, tt := range tests {
		got := modeReminder(tt.label)
		if got != tt.want {
			t.Errorf("modeReminder(%q) = %q, want %q", tt.label, got, tt.want)
		}
	}
}

// TestModeReminderFor_HeadlessLaneSpeaksProse pins the c_agq2v4 split of
// the plan reminders: on a registry WITHOUT the picker tools (askTools
// false) neither plan substate may name propose()/ask_user — the model
// would call a tool the registry cannot resolve. The semantics (read-only,
// define the problem, design the solution, narrate progress) survive; only
// the deliverable turns from a tool call into prose.
func TestModeReminderFor_HeadlessLaneSpeaksProse(t *testing.T) {
	t.Parallel()
	analyze := modeReminderFor("plan-analyze", false)
	if strings.Contains(analyze, "propose(") || strings.Contains(analyze, "ask_user") {
		t.Errorf("headless plan-analyze reminder names an unmounted tool: %s", analyze)
	}
	for _, kw := range []string{"prose answer", "No writes"} {
		if !strings.Contains(analyze, kw) {
			t.Errorf("headless plan-analyze reminder must keep %q: %s", kw, analyze)
		}
	}

	execute := modeReminderFor("plan-execute", false)
	if strings.Contains(execute, "propose(") || strings.Contains(execute, "re-propose") {
		t.Errorf("headless plan-execute reminder names propose(): %s", execute)
	}
	for _, kw := range []string{"Execute it step by step", "as prose", "scope"} {
		if !strings.Contains(execute, kw) {
			t.Errorf("headless plan-execute reminder must keep %q: %s", kw, execute)
		}
	}

	// The picker lanes (TUI / ACP-with-form) are unchanged: the same call
	// with askTools=true IS the historical wording, byte for byte.
	for _, label := range []string{"plan-analyze", "plan-execute", "plan", "yolo", "ask", ""} {
		if got, want := modeReminderFor(label, true), modeReminder(label); got != want {
			t.Errorf("modeReminderFor(%q, true) diverged from modeReminder: %q vs %q", label, got, want)
		}
	}
}

// TestModeReminder_PlanSubstateMentionsLoadBearingKeywords pins the
// load-bearing semantic content of the plan substate reminders without
// over-coupling to exact wording. If the wording changes, these checks
// surface drift on the bits that drive model behaviour (tool names,
// "no writes", "summarize what's already done").
func TestModeReminder_PlanSubstateMentionsLoadBearingKeywords(t *testing.T) {
	t.Parallel()
	analyze := modeReminder("plan-analyze")
	for _, kw := range []string{"propose", "ask_user", "No writes"} {
		if !strings.Contains(analyze, kw) {
			t.Errorf("plan-analyze reminder must mention %q (it tells the model what to do)\nreminder: %s", kw, analyze)
		}
	}

	execute := modeReminder("plan-execute")
	for _, kw := range []string{"approved", "summarize what's already done", "re-propose", "scope"} {
		if !strings.Contains(execute, kw) {
			t.Errorf("plan-execute reminder must mention %q (it tells the model how to behave when interrupted)\nreminder: %s", kw, execute)
		}
	}
}

// TestAgent_SetModeLabelVisibleNextPrompt pins that flipping the mode label
// between turns takes effect immediately — the reminder appears in the next
// user message sent to the API. This is the per-message equivalent of
// TestAgent_SetEffortVisibleNextPrompt.
func TestAgent_SetModeLabelVisibleNextPrompt(t *testing.T) {
	t.Parallel()
	var lastUserContent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		// Grab the content of the last user message.
		for _, v := range slices.Backward(body.Messages) {
			if v.Role == "user" {
				lastUserContent = v.Content
				break
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	ag, err := New(Config{
		Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:  deepseek.ModelV41Flash,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// Turn 1: no mode label set → no reminder.
	for range ag.Prompt(context.Background(), "hi") {
	}
	if strings.Contains(lastUserContent, "[Mode:") {
		t.Errorf("turn 1: unexpected mode reminder in user content: %q", lastUserContent)
	}

	// Set mode to yolo — reminder should appear in turn 2.
	ag.SetModeLabel("yolo")
	for range ag.Prompt(context.Background(), "again") {
	}
	if !strings.Contains(lastUserContent, "[Mode: yolo — write, edit, and bash are unrestricted.]") {
		t.Errorf("turn 2: expected yolo reminder in user content, got: %q", lastUserContent)
	}

	// Switch to plan — reminder should change.
	ag.SetModeLabel("plan")
	for range ag.Prompt(context.Background(), "once more") {
	}
	if !strings.Contains(lastUserContent, "[Mode: plan — read-only.") {
		t.Errorf("turn 3: expected plan reminder in user content, got: %q", lastUserContent)
	}

	// Clear the label — reminder should disappear.
	ag.SetModeLabel("")
	for range ag.Prompt(context.Background(), "final") {
	}
	if strings.Contains(lastUserContent, "[Mode:") {
		t.Errorf("turn 4: unexpected mode reminder after clear: %q", lastUserContent)
	}
}

// slowMutTool is a NON-read-only tool that sleeps for latency before
// returning, recording each execution's wall-clock window. Tests use
// the windows to assert ordering within the sequential stream (and,
// via total wall-clock, overlap with the concurrent read-only side).
// Executions never run concurrently with each other — every non-RO
// call shares one sequential goroutine — but the mutex keeps -race
// honest about that claim rather than assuming it.
type slowMutTool struct {
	latency time.Duration
	called  atomic.Int32
	mu      sync.Mutex
	starts  []time.Time
	ends    []time.Time
}

func (t *slowMutTool) Name() string            { return "slow_mut" }
func (t *slowMutTool) Description() string     { return "slow mutating tool" }
func (t *slowMutTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (t *slowMutTool) Execute(ctx context.Context, _ json.RawMessage) (string, error) {
	t.called.Add(1)
	start := time.Now()
	t.mu.Lock()
	t.starts = append(t.starts, start)
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		t.ends = append(t.ends, time.Now())
		t.mu.Unlock()
	}()
	select {
	case <-time.After(t.latency):
		return "mutated", nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// failTool is a read-only tool that always errors — for failure-
// isolation tests inside a mixed batch.
type failTool struct{ called atomic.Int32 }

func (t *failTool) Name() string            { return "fail_read" }
func (t *failTool) Description() string     { return "always fails" }
func (t *failTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (t *failTool) ReadOnly() bool          { return true }
func (t *failTool) Execute(_ context.Context, _ json.RawMessage) (string, error) {
	t.called.Add(1)
	return "", errors.New("boom")
}

// mixedBatchBackend serves turn 1 with the named tool_calls (in order)
// and every later request with a final text answer.
func mixedBatchBackend(t *testing.T, calls []struct{ name, id string }) *httptest.Server {
	t.Helper()
	var backendCalls atomic.Int32
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if n := backendCalls.Add(1); n == 1 {
			for i, c := range calls {
				fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":%d,\"id\":\"%s\",\"type\":\"function\",\"function\":{\"name\":\"%s\",\"arguments\":\"{}\"}}]}}]}\n\n", i, c.id, c.name)
			}
			io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n")
			io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15}}\n\n")
			io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"done"}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			``,
			`data: {"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":1,"total_tokens":21}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
}

// toolResultIDs extracts the RoleTool message call IDs, in order.
func toolResultIDs(hist []deepseek.Message) []string {
	var ids []string
	for _, m := range hist {
		if m.Role == deepseek.RoleTool {
			ids = append(ids, m.ToolCallID)
		}
	}
	return ids
}

// TestAgent_MixedBatchParallel: a mixed [mut, read, mut, read] batch
// must NOT serialize wholesale. Partitioned dispatch runs the two
// reads concurrently alongside the sequential mutating stream, so
// wall-clock approaches max(seq stream, reads) ≈ 2×latency, far below
// the sequential bound of 4×latency.
func TestAgent_MixedBatchParallel(t *testing.T) {
	t.Parallel()
	const latency = 80 * time.Millisecond
	calls := []struct{ name, id string }{
		{"slow_mut", "call_m1"}, {"slow_read", "call_r1"},
		{"slow_mut", "call_m2"}, {"slow_read", "call_r2"},
	}
	srv := mixedBatchBackend(t, calls)
	defer srv.Close()

	mut := &slowMutTool{latency: latency}
	read := &slowReadTool{latency: latency}
	reg := tools.New().Add(mut).Add(read)

	ag, err := New(Config{
		Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Tools:  reg,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	start := time.Now()
	res := drainAgent(ag.Prompt(context.Background(), "mixed batch"))
	elapsed := time.Since(start)

	if len(res.errors) > 0 {
		t.Fatalf("unexpected errors: %v", res.errors)
	}
	if got := mut.called.Load(); got != 2 {
		t.Errorf("mut tool called %d times, want 2", got)
	}
	if got := read.called.Load(); got != 2 {
		t.Errorf("read tool called %d times, want 2", got)
	}

	// Partitioned: reads (latency, concurrent) overlap the sequential
	// mut stream (2×latency) → ~2×latency total. Full-serial would be
	// ≥ 4×latency. The 15% slack absorbs CI scheduling noise while
	// still failing on wholesale serialization.
	sequential := 4 * latency
	if elapsed >= sequential-time.Duration(float64(sequential)*0.15) {
		t.Errorf("mixed batch appears serialized: elapsed=%v, serial bound=%v", elapsed, sequential)
	}

	// Results append in ORIGINAL call order regardless of completion
	// order (prefix-cache determinism).
	want := []string{"call_m1", "call_r1", "call_m2", "call_r2"}
	got := toolResultIDs(ag.Messages())
	if len(got) != len(want) {
		t.Fatalf("tool result count = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("tool result[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	assertNoOrphanToolCalls(t, ag.Messages())
}

// TestAgent_MixedBatchCancel: cancelling mid-flight must not hang on
// the WaitGroup — both streams' ctx-aware tools return, results are
// appended (as tool errors), and the loop terminates via AgentEnd.
func TestAgent_MixedBatchCancel(t *testing.T) {
	t.Parallel()
	const latency = 300 * time.Millisecond
	calls := []struct{ name, id string }{
		{"slow_read", "call_r1"}, {"slow_mut", "call_m1"},
	}
	srv := mixedBatchBackend(t, calls)
	defer srv.Close()

	mut := &slowMutTool{latency: latency}
	read := &slowReadTool{latency: latency}
	reg := tools.New().Add(mut).Add(read)

	ag, err := New(Config{
		Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Tools:  reg,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream := ag.Prompt(ctx, "cancel me")

	// Let both streams start, then cancel while both tools are in
	// flight. Guard the whole drain with a deadline so a WaitGroup
	// leak fails the test instead of hanging it.
	go func() {
		time.Sleep(80 * time.Millisecond)
		cancel()
	}()

	done := make(chan agentTurnResult, 1)
	go func() { done <- drainAgent(stream) }()

	select {
	case res := <-done:
		if got := read.called.Load(); got != 1 {
			t.Errorf("read tool called %d times, want 1", got)
		}
		if got := mut.called.Load(); got != 1 {
			t.Errorf("mut tool called %d times, want 1", got)
		}
		sawEnd := false
		for _, e := range res.events {
			if e == "AgentEnd" {
				sawEnd = true
			}
		}
		if !sawEnd {
			t.Error("AgentEnd not received after mid-batch cancel")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("drain did not finish after cancel — dispatch leaked a goroutine?")
	}
}

// TestAgent_MixedBatchFailureIsolation: one read-only tool failing must
// not take down its batch siblings — every call still gets a result
// appended and the loop reaches the final answer.
func TestAgent_MixedBatchFailureIsolation(t *testing.T) {
	t.Parallel()
	calls := []struct{ name, id string }{
		{"fail_read", "call_f1"}, {"slow_mut", "call_m1"}, {"slow_read", "call_r1"},
	}
	srv := mixedBatchBackend(t, calls)
	defer srv.Close()

	fail := &failTool{}
	mut := &slowMutTool{latency: 20 * time.Millisecond}
	read := &slowReadTool{latency: 20 * time.Millisecond}
	reg := tools.New().Add(fail).Add(mut).Add(read)

	ag, err := New(Config{
		Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Tools:  reg,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	res := drainAgent(ag.Prompt(context.Background(), "isolate failures"))
	if len(res.errors) > 0 {
		t.Fatalf("unexpected loop errors: %v", res.errors)
	}
	if res.assistant.Content != "done" {
		t.Errorf("final answer = %q, want \"done\"", res.assistant.Content)
	}
	if got := fail.called.Load(); got != 1 {
		t.Errorf("fail tool called %d times, want 1", got)
	}
	if got := mut.called.Load(); got != 1 {
		t.Errorf("mut tool called %d times, want 1", got)
	}
	if got := read.called.Load(); got != 1 {
		t.Errorf("read tool called %d times, want 1", got)
	}

	// Every call got a result, in original order; the failing one is a
	// "tool error" message.
	hist := ag.Messages()
	want := []string{"call_f1", "call_m1", "call_r1"}
	got := toolResultIDs(hist)
	if len(got) != len(want) {
		t.Fatalf("tool result count = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("tool result[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	for _, m := range hist {
		if m.Role == deepseek.RoleTool && m.ToolCallID == "call_f1" && !strings.Contains(m.Content, "tool error") {
			t.Errorf("failing call result = %q, want a \"tool error\" message", m.Content)
		}
	}
	assertNoOrphanToolCalls(t, hist)
}

// TestAgent_SequentialToolsKeepRelativeOrder: non-read-only calls share
// ONE sequential goroutine in original order — mutating tool 2 must not
// start before mutating tool 1 finished, even while the read-only side
// runs alongside them.
func TestAgent_SequentialToolsKeepRelativeOrder(t *testing.T) {
	t.Parallel()
	const latency = 60 * time.Millisecond
	calls := []struct{ name, id string }{
		{"slow_mut", "call_m1"}, {"slow_read", "call_r1"}, {"slow_mut", "call_m2"},
	}
	srv := mixedBatchBackend(t, calls)
	defer srv.Close()

	mut := &slowMutTool{latency: latency}
	reg := tools.New().Add(mut).Add(&slowReadTool{latency: latency})

	ag, err := New(Config{
		Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Tools:  reg,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	res := drainAgent(ag.Prompt(context.Background(), "order check"))
	if len(res.errors) > 0 {
		t.Fatalf("unexpected errors: %v", res.errors)
	}
	if got := mut.called.Load(); got != 2 {
		t.Fatalf("mut tool called %d times, want 2", got)
	}
	mut.mu.Lock()
	defer mut.mu.Unlock()
	if len(mut.starts) != 2 || len(mut.ends) != 2 {
		t.Fatalf("recorded %d/%d windows, want 2/2", len(mut.starts), len(mut.ends))
	}
	// mut1 must finish before mut2 starts (the sequential stream
	// preserves original order among non-read-only calls, with the
	// read interleaved at index 1 running concurrently).
	if mut.ends[0].After(mut.starts[1]) {
		t.Errorf("sequential stream reordered: mut1 ended %v, mut2 started %v", mut.ends[0], mut.starts[1])
	}
}

// ----------------------------------------------------------------------
// turnMaxTokens — effort-linked completion cap.
//
// Under the default (--max-tokens 0), /effort max must raise the
// per-call cap to DeepSeek's own implicit thinking budget (64K) while
// every other effort state keeps the historical 16K; an explicit
// --max-tokens wins over the linkage in all cases. Verified at the
// wire: the max_tokens actually sent on the ChatRequest.
// ----------------------------------------------------------------------

func TestTurnMaxTokens_EffortLinkage(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		effort      string
		explicitCap int // 0 = leave MaxTokens unset
		want        int
	}{
		{"no effort keeps 16k", "", 0, 16384},
		{"high keeps 16k", "high", 0, 16384},
		{"max raises to 64k", "max", 0, 65536},
		{"explicit cap beats effort max", "max", 8192, 8192},
		{"explicit cap without effort", "", 4096, 4096},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var captured struct {
				MaxTokens int `json:"max_tokens"`
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewDecoder(r.Body).Decode(&captured)
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, strings.Join([]string{
					`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
					``,
					`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
					``,
					`data: [DONE]`,
					``,
				}, "\n"))
			}))
			defer srv.Close()

			cfg := Config{
				Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
				Model:  "deepseek-v4-flash",
				Effort: c.effort,
			}
			if c.explicitCap > 0 {
				cfg.MaxTokens = c.explicitCap
			}
			ag, _ := New(cfg)
			for range ag.Prompt(context.Background(), "hi") {
			}

			if captured.MaxTokens != c.want {
				t.Errorf("effort=%q explicit=%d: max_tokens sent = %d, want %d",
					c.effort, c.explicitCap, captured.MaxTokens, c.want)
			}
		})
	}
}

// TestTurnMaxTokens_EffortLinkage_SecondTier is the c_rnhce7 half of the
// cap contract: runTurnLLM used to read cfg.MaxTokens directly, so
// /effort max never reached the wire on any second-tier lane and the
// value was never clamped to the model's real ceiling either. Both
// halves are asserted here, at the wire (the ChatRequest actually built):
//
//   - the effort linkage now applies to this lane too;
//   - the derived base is clamped to internal/budget's OutputLimit, so a
//     model that caps output at 8K/16K never receives 64K (a hard 400);
//   - an explicit --max-tokens still wins verbatim, because it is the
//     user's deliberate choice and overriding it would be a surprise.
func TestTurnMaxTokens_EffortLinkage_SecondTier(t *testing.T) {
	t.Parallel()
	// A script that closes cleanly so Prompt returns after one turn.
	clean := []llm.Event{
		llm.TextDelta{Delta: "ok"},
		llm.TurnDone{FinishReason: "stop", InputTokens: 1, OutputTokens: 1},
	}
	cases := []struct {
		name        string
		model       string
		effort      string
		explicitCap int // 0 = leave MaxTokens unset
		want        int
	}{
		// Unlocked model: the effort linkage is what it always was.
		{"unlocked model, no effort", "glm-5.3", "", 0, 16384},
		{"unlocked model, effort max", "glm-5.3", "max", 0, 65536},
		// Clamped models: raising the base must not exceed the ceiling.
		{"gpt-4o caps at 16k", "gpt-4o", "max", 0, 16384},
		{"gemini caps at 8k", "gemini-2.0-flash", "max", 0, 8192},
		{"claude-3.5 caps at 8k", "claude-3-5-sonnet-20241022", "max", 0, 8192},
		// A ceiling above the base changes nothing.
		{"deepseek v4.1 flash 384k ceiling", "deepseek-v4.1-flash", "max", 0, 65536},
		// Explicit --max-tokens keeps winning (documented contract) —
		// including when it EXCEEDS the ceiling: our table may be stale,
		// so the vendor's own rejection beats a silent shave.
		{"explicit cap untouched", "gpt-4o", "max", 4096, 4096},
		{"explicit cap above ceiling not shaved", "gpt-4o", "max", 100_000, 100_000},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			prov := &fakeUsageProvider{events: clean}
			cfg := Config{Provider: prov, Model: c.model, Effort: c.effort}
			if c.explicitCap > 0 {
				cfg.MaxTokens = c.explicitCap
			}
			ag, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			for range ag.Prompt(context.Background(), "hi") {
			}
			req := prov.lastReq.Load()
			if req == nil {
				t.Fatal("provider was never called")
			}
			if req.MaxTokens != c.want {
				t.Errorf("model=%q effort=%q explicit=%d: max_tokens sent = %d, want %d",
					c.model, c.effort, c.explicitCap, req.MaxTokens, c.want)
			}
		})
	}
}

// TestTurnMaxTokens_UnknownModelNotClamped pins the absence rule: a model
// with NO known ceiling must keep the derived base. Reporting "0" for
// unknown would zero every request on a lane the table hasn't heard of.
func TestTurnMaxTokens_UnknownModelNotClamped(t *testing.T) {
	t.Parallel()
	prov := &fakeUsageProvider{events: []llm.Event{
		llm.TextDelta{Delta: "ok"},
		llm.TurnDone{FinishReason: "stop", InputTokens: 1, OutputTokens: 1},
	}}
	ag, err := New(Config{Provider: prov, Model: "totally-unknown-model", Effort: "max"})
	if err != nil {
		t.Fatal(err)
	}
	for range ag.Prompt(context.Background(), "hi") {
	}
	if req := prov.lastReq.Load(); req == nil || req.MaxTokens != 65536 {
		t.Errorf("unknown model must keep the effort base (65536), got %+v", req)
	}
}

// TestSetEffort_CapTakesEffectNextPrompt pins the mid-session
// semantics: switching to /effort max between turns raises the cap on
// the NEXT request (SetEffort's documented between-turns contract).
func TestSetEffort_CapTakesEffectNextPrompt(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var caps []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens int `json:"max_tokens"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		caps = append(caps, body.MaxTokens)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	ag, _ := New(Config{
		Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:  "deepseek-v4-flash",
	})
	for range ag.Prompt(context.Background(), "hi") {
	}
	ag.SetEffort("max")
	for range ag.Prompt(context.Background(), "again") {
	}

	mu.Lock()
	defer mu.Unlock()
	if len(caps) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(caps))
	}
	if caps[0] != 16384 {
		t.Errorf("first request (no effort) max_tokens = %d, want 16384", caps[0])
	}
	if caps[1] != 65536 {
		t.Errorf("second request (after SetEffort max) max_tokens = %d, want 65536", caps[1])
	}
}

// fakeUsageProvider is a second-tier llm.Provider that replays one
// fixed event script — the minimum surface to drive runTurnLLM and
// inspect the Usage it synthesises.
type fakeUsageProvider struct {
	events []llm.Event
	// calls counts ChatStream invocations, so tests can assert the
	// "refusals / budget-exhausted empties are never retried" contract.
	calls atomic.Int32
	// lastReq records the most recent ChatRequest, so tests can assert
	// on the wire-level knobs (max_tokens above all) this path sets.
	lastReq atomic.Pointer[llm.ChatRequest]
}

func (f *fakeUsageProvider) ChatStream(ctx context.Context, req llm.ChatRequest) (<-chan llm.Event, error) {
	f.calls.Add(1)
	f.lastReq.Store(&req)
	ch := make(chan llm.Event, len(f.events))
	for _, e := range f.events {
		ch <- e
	}
	close(ch)
	return ch, nil
}
func (f *fakeUsageProvider) Name() string { return "fake" }

// TestRunTurnLLM_UsageCacheMapping pins the GLM-lane accounting fix:
// TurnDone.CachedInputTokens must land in deepseek.Usage's
// PromptCacheHitTokens bucket with the remainder in
// PromptCacheMissTokens. Before this mapping both buckets stayed 0 and
// pricing.Cost — which bills input ONLY via those buckets — reported
// input cost $0 on every second-tier turn.
func TestRunTurnLLM_UsageCacheMapping(t *testing.T) {
	prov := &fakeUsageProvider{events: []llm.Event{
		llm.TextDelta{Delta: "hi"},
		llm.TurnDone{FinishReason: "stop", InputTokens: 1000, OutputTokens: 40, CachedInputTokens: 600},
	}}
	a, err := New(Config{Provider: prov, Model: "glm-5.3"})
	if err != nil {
		t.Fatal(err)
	}
	var got deepseek.Usage
	for ev := range a.Prompt(context.Background(), "hello") {
		if end, ok := ev.(AgentEnd); ok {
			got = end.Usage
		}
	}
	if got.PromptCacheHitTokens != 600 || got.PromptCacheMissTokens != 400 {
		t.Errorf("cache split = hit %d / miss %d, want 600/400 (input 1000, cached 600)",
			got.PromptCacheHitTokens, got.PromptCacheMissTokens)
	}
	if got.PromptTokens != 1000 || got.CompletionTokens != 40 || got.TotalTokens != 1040 {
		t.Errorf("token totals = %+v", got)
	}
}

// TestRunTurnLLM_StartedEmpty_SelfHeals: the second-tier twin of the
// reasoning-only case. A provider that opened the assistant block (any
// TextDelta, even an empty one) and then ended with no content used to
// return a hand-built hard error — a session death sentence on the
// reasoning-heavy lanes. Since card c_7kco3z both paths return the same
// sentinel and Prompt's self-heal gate books the marker, so the loop
// keeps going until the consecutive-placeholder gate fires.
func TestRunTurnLLM_StartedEmpty_SelfHeals(t *testing.T) {
	t.Parallel()
	prov := &fakeUsageProvider{events: []llm.Event{
		llm.TextDelta{Delta: ""}, // opens the block, contributes nothing
		llm.TurnDone{FinishReason: "stop", InputTokens: 10, OutputTokens: 3},
	}}
	a, err := New(Config{Provider: prov, Model: "glm-5.3"})
	if err != nil {
		t.Fatal(err)
	}
	res := drainAgent(a.Prompt(context.Background(), "hello"))
	// The gate that fires is the consecutive-placeholder one — NOT an
	// immediate hard error from runTurnLLM.
	if len(res.errors) == 0 {
		t.Fatalf("the consecutive-placeholder gate must fire, events: %v", res.events)
	}
	if msg := res.errors[0].Error(); !strings.Contains(msg, "连续空补全占位") {
		t.Errorf("first error should be the placeholder hard-stop, got: %v", res.errors)
	}
	// One block per salvage: two placeholders → two MessageStarts, never
	// a second block for the same turn (double-render regression guard).
	if n := strings.Count(strings.Join(res.events, ","), "MessageStart"); n != emptyPlaceholderHardStop {
		t.Errorf("MessageStart count = %d, want %d: %v", n, emptyPlaceholderHardStop, res.events)
	}
	hist := a.Messages()
	markers := 0
	for _, m := range hist {
		if m.Role == deepseek.RoleAssistant && m.Content == emptyResponseMarker {
			markers++
		}
		if m.Role == deepseek.RoleAssistant && m.Content == "" && len(m.ToolCalls) == 0 {
			t.Errorf("history holds a contentless assistant message: %+v", hist)
		}
	}
	if markers != emptyPlaceholderHardStop {
		t.Errorf("history holds %d markers, want %d", markers, emptyPlaceholderHardStop)
	}
}

// TestRunTurnLLM_BudgetExhaustedEmpty_SelfHeals is the card c_lh6tlq
// regression: when a second-tier gateway hides its reasoning (no
// llm.ReasoningDelta reaches the agent), a turn whose whole
// completion budget goes into hidden thinking arrives as "zero deltas +
// finish_reason=length". That means `started` is false, the
// reasoning-only salvage cannot match, and the guard used to return a
// hand-built errors.New — an identity no errors.Is could match. Prompt's
// self-heal gate missed it and the session died with
// `internal_error: agent: model returned an empty response`.
//
// Post-fix: the dedicated sentinel is booked with budgetExhaustedMarker
// (NOT emptyResponseMarker — this shape is never retried, so the
// "已重试1次" claim would be a lie) and the loop keeps going until the
// consecutive-placeholder gate fires.
func TestRunTurnLLM_BudgetExhaustedEmpty_SelfHeals(t *testing.T) {
	t.Parallel()
	prov := &fakeUsageProvider{events: []llm.Event{
		// Nothing streams: the budget went to reasoning the client
		// cannot see. Usage is still reported (the tokens were billed).
		llm.TurnDone{FinishReason: "length", InputTokens: 900, OutputTokens: 16384},
	}}
	a, err := New(Config{Provider: prov, Model: "opencode:deepseek-v4.1-flash"})
	if err != nil {
		t.Fatal(err)
	}
	res := drainAgent(a.Prompt(context.Background(), "hello"))
	if len(res.errors) == 0 {
		t.Fatalf("the consecutive-placeholder gate must fire, events: %v", res.events)
	}
	if msg := res.errors[0].Error(); !strings.Contains(msg, "连续空补全占位") {
		t.Errorf("first error should be the placeholder hard-stop, not an immediate turn death, got: %v", res.errors)
	}
	joined := strings.Join(res.events, ",")
	// One MessageStart per salvage — the marker goes through the loop's
	// normal booking path (nothing was open, unlike the reasoning-only
	// shape).
	if n := strings.Count(joined, "MessageStart"); n != emptyPlaceholderHardStop {
		t.Errorf("MessageStart count = %d, want %d: %v", n, emptyPlaceholderHardStop, res.events)
	}
	hist := a.Messages()
	budgetMarkers, cleanMarkers := 0, 0
	for _, m := range hist {
		if m.Role != deepseek.RoleAssistant {
			continue
		}
		switch m.Content {
		case budgetExhaustedMarker:
			budgetMarkers++
		case emptyResponseMarker:
			cleanMarkers++
		}
		if m.Content == "" && len(m.ToolCalls) == 0 {
			t.Errorf("history holds a contentless assistant message: %+v", hist)
		}
	}
	if budgetMarkers != emptyPlaceholderHardStop {
		t.Errorf("history holds %d budget-exhausted markers, want %d: %+v", budgetMarkers, emptyPlaceholderHardStop, hist)
	}
	if cleanMarkers != 0 {
		t.Errorf("a never-retried shape must not be booked as %q (it claims a retry): %+v", emptyResponseMarker, hist)
	}
}

// TestRunTurnLLM_CleanEmpty_RetriesThenBooks is the !started + stop
// shape on the second-tier path: the provider streams nothing at all and
// closes with finish_reason=stop. That is the RETRYABLE sentinel, so the
// turn is re-issued once (nothing was rendered, a retry cannot duplicate
// anything on screen) and only then booked with emptyResponseMarker —
// which is the one marker that honestly claims a retry happened.
func TestRunTurnLLM_CleanEmpty_RetriesThenBooks(t *testing.T) {
	t.Parallel()
	prov := &fakeUsageProvider{events: []llm.Event{
		llm.TurnDone{FinishReason: "stop", InputTokens: 30, OutputTokens: 0},
	}}
	a, err := New(Config{Provider: prov, Model: "glm-5.3"})
	if err != nil {
		t.Fatal(err)
	}
	res := drainAgent(a.Prompt(context.Background(), "hello"))
	if len(res.errors) == 0 {
		t.Fatalf("the consecutive-placeholder gate must fire, events: %v", res.events)
	}
	if msg := res.errors[0].Error(); !strings.Contains(msg, "连续空补全占位") {
		t.Errorf("first error should be the placeholder hard-stop, got: %v", res.errors)
	}
	// 2 turns × 2 attempts: the retry budget is spent per turn.
	if got := prov.calls.Load(); got != 2*emptyPlaceholderHardStop {
		t.Errorf("provider calls = %d, want %d (one retry per turn, two placeholder turns)",
			got, 2*emptyPlaceholderHardStop)
	}
	hist := a.Messages()
	budgetMarkers, cleanMarkers := 0, 0
	for _, m := range hist {
		if m.Role != deepseek.RoleAssistant {
			continue
		}
		switch m.Content {
		case budgetExhaustedMarker:
			budgetMarkers++
		case emptyResponseMarker:
			cleanMarkers++
		}
	}
	if cleanMarkers != emptyPlaceholderHardStop {
		t.Errorf("history holds %d clean-empty markers, want %d: %+v", cleanMarkers, emptyPlaceholderHardStop, hist)
	}
	if budgetMarkers != 0 {
		t.Errorf("the retryable shape must not be booked as the never-retried marker: %+v", hist)
	}
}

// TestRunTurnLLM_Refusal_IsTerminalNotEmpty pins the second half of card
// c_lh6tlq: the second-tier path never called isSafetyRefusal, so a
// deliberate refusal (Anthropic's stop_reason="refusal", an
// OpenAI-compatible "content_filter") fell through to the empty guard and
// killed the session. A refusal is a documented terminal outcome — book
// the marker, no retry, no error.
func TestRunTurnLLM_Refusal_IsTerminalNotEmpty(t *testing.T) {
	t.Parallel()
	for _, finish := range []string{"refusal", "content_filter"} {
		finish := finish
		t.Run(finish, func(t *testing.T) {
			t.Parallel()
			prov := &fakeUsageProvider{events: []llm.Event{
				llm.TurnDone{FinishReason: finish, InputTokens: 20, OutputTokens: 0},
			}}
			a, err := New(Config{Provider: prov, Model: "claude-x"})
			if err != nil {
				t.Fatal(err)
			}
			res := drainAgent(a.Prompt(context.Background(), "hello"))
			if len(res.errors) > 0 {
				t.Fatalf("a refusal is terminal, not an error: %v", res.errors)
			}
			// No retry: the refusal is the answer, re-sending just
			// re-triggers the filter.
			if got := prov.calls.Load(); got != 1 {
				t.Errorf("provider called %d time(s), want 1 — refusals are never retried", got)
			}
			hist := a.Messages()
			if n := len(hist); n == 0 || hist[n-1].Role != deepseek.RoleAssistant ||
				hist[n-1].Content != safetyRefusalMarker {
				t.Fatalf("history tail = %+v, want the refusal marker", hist)
			}
			if len(hist[len(hist)-1].ToolCalls) != 0 {
				t.Errorf("a refusal must carry no tool_calls")
			}
		})
	}
}

// TestRunTurnLLM_UsageNoCacheDetail: providers that report no cache
// detail (CachedInputTokens=0, e.g. anthropic/gemini today) price the
// FULL input at the miss rate — miss=input, hit=0. Conservative, and
// it is what makes their input billable at all now.
func TestRunTurnLLM_UsageNoCacheDetail(t *testing.T) {
	prov := &fakeUsageProvider{events: []llm.Event{
		llm.TextDelta{Delta: "hi"},
		llm.TurnDone{FinishReason: "stop", InputTokens: 500, OutputTokens: 10},
	}}
	a, err := New(Config{Provider: prov, Model: "glm-5.3"})
	if err != nil {
		t.Fatal(err)
	}
	var got deepseek.Usage
	for ev := range a.Prompt(context.Background(), "hello") {
		if end, ok := ev.(AgentEnd); ok {
			got = end.Usage
		}
	}
	if got.PromptCacheMissTokens != 500 || got.PromptCacheHitTokens != 0 {
		t.Errorf("no-detail split = hit %d / miss %d, want 0/500 (all input at miss rate)",
			got.PromptCacheHitTokens, got.PromptCacheMissTokens)
	}
}

// TestAttachPredictedNextWritesThroughIndex pins the write-through-index
// contract: a modernize slices.Backward rewrite once assigned
// PredictedNext to the loop COPY (silently no-opping the prediction
// round-trip through session save/resume) and sailed through a green
// suite because this path had zero coverage.
func TestAttachPredictedNextWritesThroughIndex(t *testing.T) {
	ag, err := New(Config{Client: deepseek.New(deepseek.WithAPIKey("t"))})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ag.messages = []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "hi"},
		{Role: deepseek.RoleAssistant, Content: "has tool calls", ToolCalls: []deepseek.ToolCall{{ID: "c1"}}},
		{Role: deepseek.RoleTool, Name: "echo", Content: "ok"},
		{Role: deepseek.RoleAssistant, Content: "final answer"},
	}
	ag.AttachPredictedNext("predicted next")

	msgs := ag.Messages()
	if msgs[3].PredictedNext != "predicted next" {
		t.Errorf("PredictedNext = %q, want %q on the last tool-call-free assistant message",
			msgs[3].PredictedNext, "predicted next")
	}
	if msgs[1].PredictedNext != "" {
		t.Errorf("PredictedNext leaked onto the tool-call assistant message: %q", msgs[1].PredictedNext)
	}
}

// scriptedProvider is a second-tier llm.Provider that replays ONE
// canned event script per ChatStream call (the last script repeats), so a
// test can model "attempt 1 broke, attempt 2 was fine".
type scriptedProvider struct {
	mu      sync.Mutex
	scripts [][]llm.Event
	calls   int
}

func (s *scriptedProvider) Name() string { return "scripted" }

func (s *scriptedProvider) ChatStream(_ context.Context, _ llm.ChatRequest) (<-chan llm.Event, error) {
	s.mu.Lock()
	i := s.calls
	s.calls++
	s.mu.Unlock()
	if i >= len(s.scripts) {
		i = len(s.scripts) - 1
	}
	ch := make(chan llm.Event, len(s.scripts[i]))
	for _, e := range s.scripts[i] {
		ch <- e
	}
	close(ch)
	return ch, nil
}

func (s *scriptedProvider) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// TestRunTurnLLM_StreamBreakBeforeAnyEvent_SelfHeals is the second-tier
// half of card c_koutux's fix: the openai client now reports an eventless
// transport break as TurnDone{FinishReason:"stream_error:…"} (the DeepSeek
// lane's vocabulary). runTurnLLM must fold that into
// errBudgetExhaustedEmpty so Prompt books the in-band placeholder and
// nudges the model to continue — NOT surface an ErrorEvent, which is what
// used to kill an entire unattended round on one HTTP/2 reset.
func TestRunTurnLLM_StreamBreakBeforeAnyEvent_SelfHeals(t *testing.T) {
	t.Parallel()
	prov := &scriptedProvider{scripts: [][]llm.Event{
		{llm.TurnDone{FinishReason: "stream_error: http: stream error (after 2 attempts)"}},
		{llm.TextDelta{Delta: "recovered"}, llm.TurnDone{FinishReason: "stop"}},
	}}
	a, err := New(Config{Provider: prov, Model: "opencode:deepseek-v4.1-flash"})
	if err != nil {
		t.Fatal(err)
	}
	res := drainAgent(a.Prompt(context.Background(), "hello"))

	if len(res.errors) != 0 {
		t.Errorf("a recoverable stream break must not surface an ErrorEvent, got %v", res.errors)
	}
	if got := prov.count(); got != 2 {
		t.Errorf("provider calls = %d, want 2 (placeholder nudge continues the round)", got)
	}
	joined := strings.Join(res.events, ",")
	if !strings.Contains(joined, "TurnEnd") {
		t.Errorf("the round must settle with a TurnEnd, events: %v", res.events)
	}
	if !strings.Contains(joined, "MessageDelta") {
		t.Errorf("the recovery turn's text must reach the UI, events: %v", res.events)
	}

	// History must carry the budget-exhausted marker (the break was
	// never retried inside the client budget, so it is NOT
	// emptyResponseMarker's "已重试1次" claim) — and no contentless
	// assistant message, which the API would reject on the next request.
	var sawMarker bool
	for _, m := range a.Messages() {
		if m.Role == deepseek.RoleAssistant && m.Content == budgetExhaustedMarker {
			sawMarker = true
		}
		if m.Role == deepseek.RoleAssistant && m.Content == "" && len(m.ToolCalls) == 0 {
			t.Errorf("history holds a contentless assistant message: %+v", a.Messages())
		}
	}
	if !sawMarker {
		t.Errorf("history must book the budget-exhausted marker, history: %+v", a.Messages())
	}
	// The self-heal's user turn is the marked auto-continue, not a bare
	// "continue" a reader would count as the human (c_eegyfs).
	var nudges []string
	for _, m := range a.Messages() {
		if m.Role == deepseek.RoleUser && !strings.HasPrefix(m.Content, "hello") {
			nudges = append(nudges, m.Content)
		}
	}
	if len(nudges) != 1 || nudges[0] != autoContinueText {
		t.Errorf("self-heal user turns = %q, want exactly [%q]", nudges, autoContinueText)
	}
}

// TestRunTurnLLM_StreamBreakMidToolCalls_AgentRetries pins the other
// half: a break AFTER tool-call fragments streamed arrives as
// ToolCallDone events plus a "stream_error:" finish (and never
// finish_reason="tool_calls"). agent.go's canRetry must recognise that
// shape and re-issue the turn — otherwise the retry ability added to the
// client is pointless, because the unverified calls would kill the turn.
func TestRunTurnLLM_StreamBreakMidToolCalls_AgentRetries(t *testing.T) {
	t.Parallel()
	prov := &scriptedProvider{scripts: [][]llm.Event{
		{
			llm.ToolCallDone{ID: "c1", Name: "read", Arguments: `{"path":"a"}`},
			llm.TurnDone{FinishReason: "stream_error: stream read: unexpected EOF"},
		},
		{
			llm.ToolCallDone{ID: "c2", Name: "read", Arguments: `{"path":"a"}`},
			llm.TurnDone{FinishReason: "tool_calls"},
		},
		{
			llm.TextDelta{Delta: "done"},
			llm.TurnDone{FinishReason: "stop"},
		},
	}}
	a, err := New(Config{
		Provider: prov,
		Model:    "glm-5.3",
		Tools:    tools.New().Add(&stubTool{name: "read", schema: `{"type":"object"}`, reply: "ok"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	res := drainAgent(a.Prompt(context.Background(), "go"))

	// Turn 1 (break) → retried; turn 2 (complete tool_calls) → tool runs;
	// turn 3 (plain answer) → round settles. Never more, and never an
	// ErrorEvent: the whole point is that the half-streamed turn is
	// re-issued instead of refused.
	if got := prov.count(); got != 3 {
		t.Fatalf("provider calls = %d, want 3 (break → retry → tool turn → answer)", got)
	}
	assertNoOrphanToolCalls(t, a.Messages())
	if len(res.errors) != 0 {
		t.Errorf("a retried turn must not surface an ErrorEvent, got %v", res.errors)
	}
}
