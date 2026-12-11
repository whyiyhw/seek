package openai

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whyiyhw/seek/pkg/llm"
)

// Failure-mode coverage for llm.ReasoningDelta (card c_7caqcj). The
// happy path and the reasoning-only/not-empty case live in
// client_test.go next to the other stream-shape tests.

func reasoningOf(events []llm.Event) string {
	var b strings.Builder
	for _, e := range events {
		if d, ok := e.(llm.ReasoningDelta); ok {
			b.WriteString(d.Delta)
		}
	}
	return b.String()
}

// A server that sends BOTH spellings with the same text (a gateway mid-
// rename) must not double the thinking: the spellings are alternatives.
func TestChatStream_ReasoningBothSpellingsInOneChunk_NotDoubled(t *testing.T) {
	srv := sseServer(t, []string{
		`{"choices":[{"delta":{"reasoning_content":"step one","reasoning":"step one"},"finish_reason":null}]}`,
		`{"choices":[{"delta":{"reasoning":"only-alias"},"finish_reason":null}]}`,
		`{"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`,
		`[DONE]`,
	})
	defer srv.Close()
	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	events := drain(ch)
	if got := reasoningOf(events); got != "step oneonly-alias" {
		t.Fatalf("reasoning = %q, want each chunk once (reasoning_content preferred)", got)
	}
	if got := textOf(events); got != "ok" {
		t.Fatalf("text = %q", got)
	}
}

// Interleaved reasoning / content keeps stream order and never leaks one
// channel into the other — including a chunk that carries both fields.
func TestChatStream_ReasoningInterleavedOrder(t *testing.T) {
	srv := sseServer(t, []string{
		`{"choices":[{"delta":{"reasoning_content":"r1"},"finish_reason":null}]}`,
		`{"choices":[{"delta":{"content":"t1"},"finish_reason":null}]}`,
		`{"choices":[{"delta":{"reasoning_content":"r2","content":"t2"},"finish_reason":null}]}`,
		`{"choices":[{"delta":{"content":"t3"},"finish_reason":"stop"}]}`,
		`[DONE]`,
	})
	defer srv.Close()
	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var seq []string
	for _, e := range drain(ch) {
		switch v := e.(type) {
		case llm.ReasoningDelta:
			seq = append(seq, "R:"+v.Delta)
		case llm.TextDelta:
			seq = append(seq, "T:"+v.Delta)
		}
	}
	want := "R:r1,T:t1,R:r2,T:t2,T:t3"
	if got := strings.Join(seq, ","); got != want {
		t.Fatalf("event order = %s, want %s", got, want)
	}
}

// Reasoning with a clean finish=stop and no content: one pass, no reopen
// (the thinking already reached the caller), finish passed through so the
// agent's reasoning-only salvage owns it.
func TestChatStream_ReasoningOnly_StopNotReopened(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(sseBody([]string{
			`{"choices":[{"delta":{"reasoning":"thinking only"},"finish_reason":null}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`[DONE]`,
		})))
	}))
	defer srv.Close()
	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	events := drain(ch)
	if hits.Load() != 1 {
		t.Fatalf("attempts = %d, want 1", hits.Load())
	}
	if reasoningOf(events) != "thinking only" || textOf(events) != "" {
		t.Fatalf("reasoning=%q text=%q", reasoningOf(events), textOf(events))
	}
	if d := findTurnDone(t, events); d.FinishReason != "stop" {
		t.Fatalf("finish = %q", d.FinishReason)
	}
}

// A malformed chunk AFTER reasoning reached the caller: no reopen (it
// would duplicate the thinking), and the break is visible as the
// decode_error: sentinel rather than a silent clean finish.
func TestChatStream_MalformedChunkAfterReasoning(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"half\"}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"tru\n\n"))
	}))
	defer srv.Close()
	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	events := drain(ch)
	if hits.Load() != 1 {
		t.Fatalf("attempts = %d, want 1 (reasoning already emitted)", hits.Load())
	}
	if got := reasoningOf(events); got != "half" {
		t.Fatalf("reasoning = %q, want the pre-break part exactly once", got)
	}
	if d := findTurnDone(t, events); !strings.HasPrefix(d.FinishReason, "decode_error:") {
		t.Fatalf("finish = %q, want decode_error: sentinel", d.FinishReason)
	}
}

// A reasoning key of an unexpected JSON type must not fail the chunk:
// before this card such keys were ignored, and the answer in the same
// chunk must still arrive.
func TestChatStream_ReasoningWrongTypeIgnored(t *testing.T) {
	srv := sseServer(t, []string{
		`{"choices":[{"delta":{"reasoning":{"summary":"x"},"reasoning_content":null,"content":"answer"},"finish_reason":null}]}`,
		`{"choices":[{"delta":{"reasoning":42},"finish_reason":"stop"}]}`,
		`[DONE]`,
	})
	defer srv.Close()
	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	events := drain(ch)
	if textOf(events) != "answer" || reasoningOf(events) != "" {
		t.Fatalf("text=%q reasoning=%q", textOf(events), reasoningOf(events))
	}
	if d := findTurnDone(t, events); d.FinishReason != "stop" {
		t.Fatalf("finish = %q, want stop (no decode failure)", d.FinishReason)
	}
}

// Connection dies mid-reasoning (partial SSE, no finish, no [DONE]): not
// re-opened, stream_error: sentinel.
func TestChatStream_BreakMidReasoning_NotReopened(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		abortAfter(t, w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"partial\"},\"finish_reason\":null}]}\n\n")
	}))
	defer srv.Close()
	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	events := drain(ch)
	if hits.Load() != 1 {
		t.Fatalf("attempts = %d, want 1", hits.Load())
	}
	if reasoningOf(events) != "partial" {
		t.Fatalf("reasoning = %q", reasoningOf(events))
	}
	if d := findTurnDone(t, events); !strings.HasPrefix(d.FinishReason, "stream_error:") {
		t.Fatalf("finish = %q, want stream_error: sentinel", d.FinishReason)
	}
}

// Cancellation while the model is still thinking: the channel closes with
// the context error and no text was invented.
func TestChatStream_CancelMidReasoning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"hmm\"}}]}\n\n"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := NewCompatible("k", srv.URL).ChatStream(ctx, llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	first := <-ch
	if d, ok := first.(llm.ReasoningDelta); !ok || d.Delta != "hmm" {
		t.Fatalf("first event = %#v, want ReasoningDelta{hmm}", first)
	}
	cancel()
	done := make(chan []llm.Event)
	go func() { done <- drain(ch) }()
	select {
	case rest := <-done:
		if textOf(rest) != "" {
			t.Fatalf("text after cancel = %q", textOf(rest))
		}
		errs := countErrors(rest)
		if len(errs) != 1 || !errors.Is(errs[0], context.Canceled) {
			t.Fatalf("terminal errors = %v, want exactly context.Canceled", errs)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("channel did not close after cancel")
	}
}
