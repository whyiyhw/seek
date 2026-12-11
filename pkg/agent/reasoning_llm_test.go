package agent

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/deepseek"
	"github.com/whyiyhw/seek/pkg/llm"
	"github.com/whyiyhw/seek/pkg/llm/provider/openai"
)

// Second-tier chain-of-thought (llm.ReasoningDelta, card c_7caqcj) as
// seen by the agent loop.

// Reasoning streams flagged Reasoning=true, text unflagged, and both
// accumulate on the committed assistant message in their own fields.
func TestRunTurnLLM_ReasoningDelta_StreamsAndAccumulates(t *testing.T) {
	t.Parallel()
	prov := &fakeUsageProvider{events: []llm.Event{
		llm.ReasoningDelta{Delta: "let me "},
		llm.ReasoningDelta{Delta: "think"},
		llm.TextDelta{Delta: "42"},
		llm.TurnDone{FinishReason: "stop", InputTokens: 10, OutputTokens: 5},
	}}
	a, err := New(Config{Provider: prov, Model: "glm-5.3"})
	if err != nil {
		t.Fatal(err)
	}
	var reasoning, text strings.Builder
	starts := 0
	for ev := range a.Prompt(context.Background(), "q") {
		switch e := ev.(type) {
		case MessageStart:
			starts++
		case MessageDelta:
			if e.Reasoning {
				reasoning.WriteString(e.Delta)
			} else {
				text.WriteString(e.Delta)
			}
		case ErrorEvent:
			t.Fatalf("unexpected error: %v", e.Err)
		}
	}
	if starts != 1 {
		t.Errorf("MessageStart count = %d, want 1 (reasoning opens the block once)", starts)
	}
	if reasoning.String() != "let me think" || text.String() != "42" {
		t.Errorf("streamed reasoning=%q text=%q", reasoning.String(), text.String())
	}
	hist := a.Messages()
	last := hist[len(hist)-1]
	if last.Role != deepseek.RoleAssistant || last.ReasoningContent != "let me think" || last.Content != "42" {
		t.Errorf("committed assistant = %+v", last)
	}
}

// Reasoning then silence: the block is already open, so it is the
// reasoning-only salvage (emptyResponseMarker), never the budget-exhausted
// marker, and the thinking stays on the booked message.
func TestRunTurnLLM_ReasoningOnly_Salvage(t *testing.T) {
	t.Parallel()
	prov := &fakeUsageProvider{events: []llm.Event{
		llm.ReasoningDelta{Delta: "thinking"},
		llm.TurnDone{FinishReason: "length", InputTokens: 10, OutputTokens: 3},
	}}
	a, err := New(Config{Provider: prov, Model: "opencode:deepseek-v4.1-flash"})
	if err != nil {
		t.Fatal(err)
	}
	res := drainAgent(a.Prompt(context.Background(), "q"))
	if len(res.errors) == 0 || !strings.Contains(res.errors[0].Error(), "连续空补全占位") {
		t.Fatalf("want the consecutive-placeholder gate, got %v", res.errors)
	}
	if n := strings.Count(strings.Join(res.events, ","), "MessageStart"); n != emptyPlaceholderHardStop {
		t.Errorf("MessageStart count = %d, want %d (one block per salvage)", n, emptyPlaceholderHardStop)
	}
	salvaged := 0
	for _, m := range a.Messages() {
		if m.Role != deepseek.RoleAssistant {
			continue
		}
		if m.Content == budgetExhaustedMarker {
			t.Errorf("visible reasoning must not book the budget-exhausted marker: %+v", m)
		}
		if m.Content == emptyResponseMarker && m.ReasoningContent == "thinking" {
			salvaged++
		}
	}
	if salvaged != emptyPlaceholderHardStop {
		t.Errorf("salvaged messages with reasoning = %d, want %d: %+v", salvaged, emptyPlaceholderHardStop, a.Messages())
	}
}

// blockingReasoner emits one reasoning delta, then holds the stream open
// until the turn's context is cancelled.
type blockingReasoner struct{ sent chan struct{} }

func (b *blockingReasoner) Name() string { return "blocking" }
func (b *blockingReasoner) ChatStream(ctx context.Context, _ llm.ChatRequest) (<-chan llm.Event, error) {
	ch := make(chan llm.Event, 2)
	go func() {
		defer close(ch)
		ch <- llm.ReasoningDelta{Delta: "half a thought"}
		close(b.sent)
		<-ctx.Done()
		ch <- llm.ErrorEvent{Err: ctx.Err()}
	}()
	return ch, nil
}

// Cancel while the model is still thinking: the stream closes, and the
// partial turn (reasoning only, no content) never lands in history as a
// contentless assistant message.
func TestRunTurnLLM_CancelMidReasoning(t *testing.T) {
	t.Parallel()
	prov := &blockingReasoner{sent: make(chan struct{})}
	a, err := New(Config{Provider: prov, Model: "glm-5.3"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream := a.Prompt(ctx, "q")
	go func() {
		<-prov.sent
		cancel()
	}()
	done := make(chan struct{})
	go func() {
		for range stream {
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Prompt did not finish after cancel")
	}
	for _, m := range a.Messages() {
		if m.Role == deepseek.RoleAssistant && m.Content == "" && len(m.ToolCalls) == 0 {
			t.Fatalf("cancelled reasoning-only turn leaked into history: %+v", a.Messages())
		}
	}
}

// reasoningWireServer scripts three compatible-gateway responses and
// records every request body:
//
//	req 1: (reasoning) + text answer               — text-only turn
//	req 2: (reasoning) + tool call                 — the V4 "tool turn"
//	req 3: text answer                             — body under test
func reasoningWireServer(t *testing.T, withReasoning bool) (*httptest.Server, func() [][]byte) {
	t.Helper()
	var mu sync.Mutex
	var bodies [][]byte
	think := func(s string) string {
		if !withReasoning {
			return ""
		}
		return `data: {"choices":[{"delta":{"reasoning_content":"` + s + `"},"finish_reason":null}]}` + "\n\n"
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, b)
		n := len(bodies)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		var sb strings.Builder
		switch n {
		case 1:
			sb.WriteString(think("plan the answer"))
			sb.WriteString(`data: {"choices":[{"delta":{"content":"a1"},"finish_reason":"stop"}]}` + "\n\n")
		case 2:
			sb.WriteString(think("need to read a"))
			sb.WriteString(`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"read","arguments":"{\"path\":\"a\"}"}}]},"finish_reason":null}]}` + "\n\n")
			sb.WriteString(`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}` + "\n\n")
		default:
			sb.WriteString(`data: {"choices":[{"delta":{"content":"done"},"finish_reason":"stop"}]}` + "\n\n")
		}
		sb.WriteString("data: [DONE]\n\n")
		_, _ = w.Write([]byte(sb.String()))
	}))
	return srv, func() [][]byte {
		mu.Lock()
		defer mu.Unlock()
		return append([][]byte(nil), bodies...)
	}
}

// TestRunTurnLLM_ReasoningNeverOnWire is the prefix-cache guard: filling
// ReasoningContent on second-tier assistant messages must not change a
// single request byte on that lane — for a text-only turn AND for a
// tool-call turn (the one the DeepSeek lane keeps reasoning on). The
// compatible wire has no reasoning field, so the follow-up request must
// be byte-identical to a run whose gateway streamed no reasoning at all.
func TestRunTurnLLM_ReasoningNeverOnWire(t *testing.T) {
	t.Parallel()
	run := func(withReasoning bool) [][]byte {
		srv, bodies := reasoningWireServer(t, withReasoning)
		defer srv.Close()
		a, err := New(Config{
			Provider: openai.NewCompatible("k", srv.URL),
			Model:    "glm-5.3",
			Tools:    tools.New().Add(&stubTool{name: "read", schema: `{"type":"object"}`, reply: "file a"}),
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{"q1", "q2"} {
			if res := drainAgent(a.Prompt(context.Background(), q)); len(res.errors) != 0 {
				t.Fatalf("prompt %s: %v", q, res.errors)
			}
		}
		// The reasoning really was captured (otherwise this test proves
		// nothing about the send path).
		if withReasoning {
			var got []string
			for _, m := range a.Messages() {
				if m.ReasoningContent != "" {
					got = append(got, m.ReasoningContent)
				}
			}
			if strings.Join(got, "|") != "plan the answer|need to read a" {
				t.Fatalf("captured reasoning = %v", got)
			}
		}
		return bodies()
	}
	with, without := run(true), run(false)
	if len(with) != 3 || len(without) != 3 {
		t.Fatalf("requests = %d / %d, want 3 each", len(with), len(without))
	}
	for i := range with {
		if !bytes.Equal(with[i], without[i]) {
			t.Errorf("request %d bytes drifted when the gateway streamed reasoning\n with   %s\n without %s", i+1, with[i], without[i])
		}
		if bytes.Contains(with[i], []byte("reasoning")) {
			t.Errorf("request %d carries reasoning back on the second-tier wire: %s", i+1, with[i])
		}
	}
}
