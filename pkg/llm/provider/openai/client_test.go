package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whyiyhw/seek/pkg/llm"
	"github.com/whyiyhw/seek/pkg/retry"
)

// fastPolicy is retry.Default with millisecond waits and no jitter: the
// attempt CEILING is the one production uses, the wall clock is not. Tests
// that deliberately exhaust the ladder would otherwise spend ~8s asleep.
func fastPolicy() retry.Policy {
	p := retry.Default
	p.Base = time.Millisecond
	p.Max = 4 * time.Millisecond
	p.Budget = 0
	return p
}

// fastClient is a client over srvURL whose ladder is fastPolicy's.
func fastClient(srvURL string) *Client {
	return newWithPolicy("k", srvURL, llm.NewHTTPClient(), fastPolicy())
}

func sseBody(chunks []string) string {
	var b []byte
	for _, c := range chunks {
		b = append(b, []byte("data: "+c+"\n\n")...)
	}
	return string(b)
}

func sseServer(t *testing.T, chunks []string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(sseBody(chunks)))
	}))
}

func drain(ch <-chan llm.Event) []llm.Event {
	var out []llm.Event
	for e := range ch {
		out = append(out, e)
	}
	return out
}

func findTurnDone(t *testing.T, events []llm.Event) llm.TurnDone {
	t.Helper()
	for _, e := range events {
		if d, ok := e.(llm.TurnDone); ok {
			return d
		}
	}
	t.Fatal("no TurnDone event")
	return llm.TurnDone{}
}

func TestChatStream_ReasoningDelta(t *testing.T) {
	srv := sseServer(t, []string{
		`{"choices":[{"delta":{"reasoning_content":"Let me "},"finish_reason":null}]}`,
		`{"choices":[{"delta":{"reasoning":"think"},"finish_reason":null}]}`,
		`{"choices":[{"delta":{"content":"42"},"finish_reason":null}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`,
		`[DONE]`,
	})
	defer srv.Close()

	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var reasoning, text string
	for _, e := range drain(ch) {
		switch v := e.(type) {
		case llm.ReasoningDelta:
			reasoning += v.Delta
		case llm.TextDelta:
			text += v.Delta
		}
	}
	if reasoning != "Let me think" {
		t.Errorf("reasoning = %q, want %q (both spellings concatenated)", reasoning, "Let me think")
	}
	if text != "42" {
		t.Errorf("text = %q, want the answer only", text)
	}
}

// TestChatStream_ReasoningOnlyIsNotEmpty: a pass that produced ONLY
// reasoning must not be classified as an empty body — the retry policy
// would otherwise re-issue the request and duplicate the thinking.
func TestChatStream_ReasoningOnlyIsNotEmpty(t *testing.T) {
	srv := sseServer(t, []string{
		`{"choices":[{"delta":{"reasoning_content":"hmm"},"finish_reason":null}]}`,
		`{"choices":[{"delta":{},"finish_reason":"length"}]}`,
		`[DONE]`,
	})
	defer srv.Close()

	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	events := drain(ch)
	var reasonings int
	for _, e := range events {
		if _, ok := e.(llm.ReasoningDelta); ok {
			reasonings++
		}
	}
	if reasonings != 1 {
		t.Errorf("ReasoningDelta count = %d, want 1 (a retry would re-run the request)", reasonings)
	}
	if done := findTurnDone(t, events); done.FinishReason != "length" {
		t.Errorf("finish = %q, want the upstream's own length", done.FinishReason)
	}
}

// 1. Text-only stream, TurnDone has finish_reason=stop.
func TestChatStream_TextOnly(t *testing.T) {
	srv := sseServer(t, []string{
		`{"choices":[{"delta":{"content":"Hello"},"finish_reason":null}]}`,
		`{"choices":[{"delta":{"content":" world"},"finish_reason":null}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`,
		`[DONE]`,
	})
	defer srv.Close()

	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	events := drain(ch)

	var text string
	for _, e := range events {
		if d, ok := e.(llm.TextDelta); ok {
			text += d.Delta
		}
	}
	if text != "Hello world" {
		t.Errorf("text=%q want %q", text, "Hello world")
	}
	done := findTurnDone(t, events)
	if done.FinishReason != "stop" {
		t.Errorf("finish_reason=%q want stop", done.FinishReason)
	}
}

// 2. Single tool call assembled from streaming deltas.
func TestChatStream_ToolCall(t *testing.T) {
	srv := sseServer(t, []string{
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"get_weather","arguments":""}}]},"finish_reason":null}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"loc"}}]},"finish_reason":null}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"ation\":\"NYC\"}"}}]},"finish_reason":null}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`,
		`[DONE]`,
	})
	defer srv.Close()

	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	events := drain(ch)

	var tcd *llm.ToolCallDone
	for _, e := range events {
		if d, ok := e.(llm.ToolCallDone); ok {
			d2 := d
			tcd = &d2
		}
	}
	if tcd == nil {
		t.Fatal("no ToolCallDone")
	}
	if tcd.ID != "c1" || tcd.Name != "get_weather" || tcd.Arguments != `{"location":"NYC"}` {
		t.Errorf("unexpected tool call: %+v", tcd)
	}
	if r := findTurnDone(t, events).FinishReason; r != "tool_calls" {
		t.Errorf("finish_reason=%q want tool_calls", r)
	}
}

// 3. Two tool calls in one turn, emitted in index order.
func TestChatStream_MultipleToolCalls(t *testing.T) {
	srv := sseServer(t, []string{
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"a","arguments":""}},{"index":1,"id":"c2","type":"function","function":{"name":"b","arguments":""}}]},"finish_reason":null}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"x\":1}"}},{"index":1,"function":{"arguments":"{\"y\":2}"}}]},"finish_reason":null}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":30,"completion_tokens":10}}`,
		`[DONE]`,
	})
	defer srv.Close()

	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var tcds []llm.ToolCallDone
	for _, e := range drain(ch) {
		if d, ok := e.(llm.ToolCallDone); ok {
			tcds = append(tcds, d)
		}
	}
	if len(tcds) != 2 {
		t.Fatalf("got %d ToolCallDone, want 2", len(tcds))
	}
	if tcds[0].ID != "c1" || tcds[0].Name != "a" || tcds[0].Arguments != `{"x":1}` {
		t.Errorf("call[0]=%+v", tcds[0])
	}
	if tcds[1].ID != "c2" || tcds[1].Name != "b" || tcds[1].Arguments != `{"y":2}` {
		t.Errorf("call[1]=%+v", tcds[1])
	}
}

func TestChatStream_SparseToolCallIndices(t *testing.T) {
	srv := sseServer(t, []string{
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"a","arguments":"{}"}}]},"finish_reason":null}]}`,
		// index 1 never arrives — the hole.
		`{"choices":[{"delta":{"tool_calls":[{"index":2,"id":"c3","type":"function","function":{"name":"c","arguments":"{}"}}]},"finish_reason":null}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":4}}`,
		`[DONE]`,
	})
	defer srv.Close()

	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var tcds []llm.ToolCallDone
	for _, e := range drain(ch) {
		if d, ok := e.(llm.ToolCallDone); ok {
			tcds = append(tcds, d)
		}
	}
	if len(tcds) != 2 {
		t.Fatalf("got %d ToolCallDone, want 2 (a hole at index 1 must not drop index 2): %+v", len(tcds), tcds)
	}
	if tcds[0].ID != "c1" || tcds[1].ID != "c3" {
		t.Errorf("calls = %q,%q, want c1,c3 (ascending index order)", tcds[0].ID, tcds[1].ID)
	}
}

// 4. Cancelled context closes channel.
func TestChatStream_ContextCancelled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: " + `{"choices":[{"delta":{"content":"hi"},"finish_reason":null}]}` + "\n\n"))
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	ch, err := NewCompatible("k", srv.URL).ChatStream(ctx, llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	<-ch // consume the first event
	cancel()
	for range ch { // must eventually close
	}
}

// 5. Non-2xx status → error returned from ChatStream.
func TestChatStream_ErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	defer srv.Close()

	_, err := NewCompatible("bad", srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err == nil {
		t.Fatal("expected error for 401")
	}
}

// 6. NewCompatible still returns Name()=="OpenAI".
func TestNewCompatible_Name(t *testing.T) {
	if n := NewCompatible("k", "http://x").Name(); n != "OpenAI" {
		t.Errorf("Name()=%q want OpenAI", n)
	}
}

// 7. Usage from final chunk is reflected in TurnDone token counts.
func TestChatStream_UsageInFinalChunk(t *testing.T) {
	srv := sseServer(t, []string{
		`{"choices":[{"delta":{"content":"ok"},"finish_reason":null}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":42,"completion_tokens":7}}`,
		`[DONE]`,
	})
	defer srv.Close()

	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	done := findTurnDone(t, drain(ch))
	if done.InputTokens != 42 || done.OutputTokens != 7 {
		t.Errorf("tokens=%d/%d want 42/7", done.InputTokens, done.OutputTokens)
	}
}

func TestChatStream_UsageCachedTokens(t *testing.T) {
	srv := sseServer(t, []string{
		`{"choices":[{"delta":{"content":"hi"},"finish_reason":null}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":7,"prompt_tokens_details":{"cached_tokens":60}}}`,
		`[DONE]`,
	})
	defer srv.Close()
	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	events := drain(ch)
	d := findTurnDone(t, events)
	if d.InputTokens != 100 || d.OutputTokens != 7 {
		t.Fatalf("token counts = %d/%d, want 100/7", d.InputTokens, d.OutputTokens)
	}
	if d.CachedInputTokens != 60 {
		t.Errorf("CachedInputTokens = %d, want 60", d.CachedInputTokens)
	}

	// No prompt_tokens_details → 0, never a guess.
	srv2 := sseServer(t, []string{
		`{"choices":[{"delta":{"content":"hi"},"finish_reason":null}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":50,"completion_tokens":3}}`,
		`[DONE]`,
	})
	defer srv2.Close()
	ch2, err := NewCompatible("k", srv2.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	d2 := findTurnDone(t, drain(ch2))
	if d2.CachedInputTokens != 0 {
		t.Errorf("CachedInputTokens without detail object = %d, want 0", d2.CachedInputTokens)
	}
}

// recordingServer captures the headers of every request it serves, so
// the identification tests below can assert on the real wire shape.
func recordingServer(t *testing.T) (*httptest.Server, *[]*http.Request) {
	t.Helper()
	var got []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: " + `{"choices":[{"delta":{"content":"ok"},"finish_reason":null}]}` + "\n\n"))
		_, _ = w.Write([]byte("data: " + `{"choices":[{"delta":{},"finish_reason":"stop"}]}` + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func TestChatStream_IdentifiesAsSeek(t *testing.T) {
	srv, reqs := recordingServer(t)
	if _, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{}); err != nil {
		t.Fatal(err)
	}
	if len(*reqs) != 1 {
		t.Fatalf("server saw %d requests, want 1", len(*reqs))
	}
	ua := (*reqs)[0].Header.Get("User-Agent")
	if ua == "" {
		t.Error("User-Agent is empty — the OpenCode Go lane requires a self-identifying UA")
	}
	if !strings.Contains(ua, "seek") {
		t.Errorf("User-Agent = %q, want it to contain \"seek\"", ua)
	}
}

func TestChatStream_SessionHeaderStableWithinConversation(t *testing.T) {
	srv, reqs := recordingServer(t)
	c := NewCompatible("k", srv.URL)

	const convA1, convA2 = "20261117-100000-aaaa", "20261117-100000-aaaa" // two turns, one conversation
	const convB = "20261117-100001-bbbb"                                  // a second conversation
	for _, sid := range []string{convA1, convA2, convB, ""} {
		req := llm.ChatRequest{SessionID: sid}
		if _, err := c.ChatStream(context.Background(), req); err != nil {
			t.Fatal(err)
		}
	}
	if len(*reqs) != 4 {
		t.Fatalf("server saw %d requests, want 4", len(*reqs))
	}

	h := func(i int) string { return (*reqs)[i].Header.Get("x-opencode-session") }
	if h(0) == "" || h(0) != h(1) {
		t.Errorf("same conversation across turns: header %q vs %q, want equal non-empty", h(0), h(1))
	}
	if h(0) == h(2) {
		t.Errorf("different conversations must differ: both %q", h(0))
	}
	if h(2) != convB {
		t.Errorf("header = %q, want the caller's session id %q verbatim", h(2), convB)
	}
	if h(3) != "" {
		t.Errorf("empty SessionID must send no header, got %q", h(3))
	}
}

func TestChatStream_ImagesArrayForm(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()

	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{
		Messages: []llm.Message{
			{Role: "system", Content: "sys"},
			{
				Role:    "user",
				Content: "what is this",
				Images: []llm.Image{
					{URL: "data:image/png;base64,QUJD"},
					{URL: "https://example.com/x.jpg"},
				},
			},
			{Role: "user", Content: "plain"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	drain(ch)

	var req struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("decode request: %v (%s)", err, body)
	}
	if len(req.Messages) != 3 {
		t.Fatalf("messages = %d, want 3: %s", len(req.Messages), body)
	}
	// Text-only messages keep the string form.
	if string(req.Messages[0].Content) != `"sys"` {
		t.Errorf("system content = %s, want a plain string", req.Messages[0].Content)
	}
	if string(req.Messages[2].Content) != `"plain"` {
		t.Errorf("text-only user content = %s, want a plain string", req.Messages[2].Content)
	}
	// Image-bearing message: array form, text first.
	var parts []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		ImageURL struct {
			URL string `json:"url"`
		} `json:"image_url"`
	}
	if err := json.Unmarshal(req.Messages[1].Content, &parts); err != nil {
		t.Fatalf("image content is not an array: %v (%s)", err, req.Messages[1].Content)
	}
	if len(parts) != 3 {
		t.Fatalf("parts = %d, want 3: %s", len(parts), req.Messages[1].Content)
	}
	if parts[0].Type != "text" || parts[0].Text != "what is this" {
		t.Errorf("part 0 = %+v", parts[0])
	}
	if parts[1].Type != "image_url" || parts[1].ImageURL.URL != "data:image/png;base64,QUJD" {
		t.Errorf("part 1 = %+v", parts[1])
	}
	if parts[2].Type != "image_url" || parts[2].ImageURL.URL != "https://example.com/x.jpg" {
		t.Errorf("part 2 = %+v", parts[2])
	}
}

// TestChatStream_ImagesOnlyNoText: an image with empty text must not emit
// an empty text block (some gateways reject it) — just the image part.
func TestChatStream_ImagesOnlyNoText(t *testing.T) {
	msgs := convertMessages([]llm.Message{{
		Role:   "user",
		Images: []llm.Image{{URL: "data:image/png;base64,QQ"}},
	}})
	parts, ok := msgs[0].Content.([]openAIContentPart)
	if !ok || len(parts) != 1 || parts[0].Type != "image_url" {
		t.Fatalf("content = %#v", msgs[0].Content)
	}
	// An all-empty image list degrades to the plain string, never an
	// empty array (a 400 on strict gateways).
	msgs = convertMessages([]llm.Message{{Role: "user", Content: "hi", Images: []llm.Image{{URL: ""}}}})
	if s, ok := msgs[0].Content.(string); !ok || s != "hi" {
		t.Fatalf("empty-URL content = %#v, want the plain string", msgs[0].Content)
	}
}

func TestChatStream_FilesArrayForm(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()

	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{
		Messages: []llm.Message{
			{
				Role:    "user",
				Content: "summarize this",
				Images:  []llm.Image{{URL: "data:image/png;base64,QUJD"}},
				Files: []llm.File{
					{Filename: "report.pdf", URL: "data:application/pdf;base64,SUQ="},
					{Filename: "empty.pdf", URL: ""}, // skipped, never an empty part
				},
			},
			{Role: "user", Content: "plain"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	drain(ch)

	var req struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("decode request: %v (%s)", err, body)
	}
	// Text-only message keeps the string form (prefix-cache guard).
	if string(req.Messages[1].Content) != `"plain"` {
		t.Errorf("text-only content = %s, want a plain string", req.Messages[1].Content)
	}
	var parts []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		ImageURL struct {
			URL string `json:"url"`
		} `json:"image_url"`
		File struct {
			Filename string `json:"filename"`
			FileData string `json:"file_data"`
		} `json:"file"`
	}
	if err := json.Unmarshal(req.Messages[0].Content, &parts); err != nil {
		t.Fatalf("file content is not an array: %v (%s)", err, req.Messages[0].Content)
	}
	if len(parts) != 3 {
		t.Fatalf("parts = %d, want 3: %s", len(parts), req.Messages[0].Content)
	}
	if parts[0].Type != "text" || parts[0].Text != "summarize this" {
		t.Errorf("part 0 = %+v", parts[0])
	}
	if parts[1].Type != "image_url" || parts[1].ImageURL.URL != "data:image/png;base64,QUJD" {
		t.Errorf("part 1 = %+v", parts[1])
	}
	if parts[2].Type != "file" || parts[2].File.Filename != "report.pdf" ||
		parts[2].File.FileData != "data:application/pdf;base64,SUQ=" {
		t.Errorf("part 2 = %+v", parts[2])
	}
}

// TestChatStream_FilesOnlyNoText: a file with empty text emits just the
// file part; an all-unusable list degrades to the plain string (the
// shared never-empty-array rule).
func TestChatStream_FilesOnlyNoText(t *testing.T) {
	msgs := convertMessages([]llm.Message{{
		Role:  "user",
		Files: []llm.File{{Filename: "r.pdf", URL: "data:application/pdf;base64,SUQ="}},
	}})
	parts, ok := msgs[0].Content.([]openAIContentPart)
	if !ok || len(parts) != 1 || parts[0].Type != "file" || parts[0].File == nil {
		t.Fatalf("content = %#v", msgs[0].Content)
	}
	msgs = convertMessages([]llm.Message{{Role: "user", Content: "hi", Files: []llm.File{{Filename: "r.pdf"}}}})
	if s, ok := msgs[0].Content.(string); !ok || s != "hi" {
		t.Fatalf("empty-URL content = %#v, want the plain string", msgs[0].Content)
	}
}

func TestChatStream_TextOnlyWireBytes(t *testing.T) {
	cases := []struct {
		name string
		req  llm.ChatRequest
		want string
	}{
		{
			name: "plain two-message",
			req: llm.ChatRequest{
				Model:     "m",
				MaxTokens: 128,
				Messages: []llm.Message{
					{Role: "system", Content: "sys"},
					{Role: "user", Content: "hi"},
				},
			},
			want: `{"model":"m","messages":[{"role":"system","content":"sys"},` +
				`{"role":"user","content":"hi"}],"max_tokens":128,"stream":true,` +
				`"stream_options":{"include_usage":true}}`,
		},
		{
			name: "tool-call history",
			req: llm.ChatRequest{
				Model:     "m",
				MaxTokens: 128,
				Messages: []llm.Message{
					{Role: "system", Content: "sys"},
					{Role: "user", Content: "hi"},
					{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "c1", Name: "read", Arguments: `{"path":"a"}`}}},
					{Role: "tool", ToolCallID: "c1", ToolName: "read", Content: "ok"},
					{Role: "user", Content: "again"},
				},
				Tools: []llm.ToolDef{{Name: "read", Description: "r", Schema: []byte(`{"type":"object"}`)}},
			},
			want: `{"model":"m","messages":[{"role":"system","content":"sys"},` +
				`{"role":"user","content":"hi"},` +
				`{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function",` +
				`"function":{"name":"read","arguments":"{\"path\":\"a\"}"}}]},` +
				`{"role":"tool","content":"ok","tool_call_id":"c1","name":"read"},` +
				`{"role":"user","content":"again"}],"max_tokens":128,` +
				`"tools":[{"type":"function","function":{"name":"read","description":"r",` +
				`"parameters":{"type":"object"}}}],"stream":true,` +
				`"stream_options":{"include_usage":true}}`,
		},
	}
	for _, c := range cases {
		var body []byte
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ = io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
		}))
		ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), c.req)
		if err != nil {
			srv.Close()
			t.Fatalf("%s: %v", c.name, err)
		}
		drain(ch)
		srv.Close()
		if string(body) != c.want {
			t.Errorf("%s: wire bytes drifted\n got %s\nwant %s", c.name, body, c.want)
		}
	}
}

func TestChatStream_TemperatureWire(t *testing.T) {
	zero := 0.0
	half := 0.5
	for _, c := range []struct {
		name string
		req  llm.ChatRequest
		want string
	}{
		{
			name: "absent → no key",
			req:  llm.ChatRequest{Model: "m", Messages: []llm.Message{{Role: "user", Content: "hi"}}},
			want: `{"model":"m","messages":[{"role":"user","content":"hi"}],"stream":true,` +
				`"stream_options":{"include_usage":true}}`,
		},
		{
			name: "explicit zero → key present",
			req: llm.ChatRequest{Model: "m", Messages: []llm.Message{{Role: "user", Content: "hi"}},
				Temperature: &zero},
			// Temperature is the last field, so setting it only appends a key
			// (prefix cache).
			want: `{"model":"m","messages":[{"role":"user","content":"hi"}],"stream":true,` +
				`"stream_options":{"include_usage":true},"temperature":0}`,
		},
		{
			name: "0.5 → key present",
			req: llm.ChatRequest{Model: "m", Messages: []llm.Message{{Role: "user", Content: "hi"}},
				Temperature: &half},
			want: `{"model":"m","messages":[{"role":"user","content":"hi"}],"stream":true,` +
				`"stream_options":{"include_usage":true},"temperature":0.5}`,
		},
	} {
		var body []byte
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ = io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
		}))
		ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), c.req)
		if err != nil {
			srv.Close()
			t.Fatalf("%s: %v", c.name, err)
		}
		drain(ch)
		srv.Close()
		if string(body) != c.want {
			t.Errorf("%s: wire bytes drifted\n got %s\nwant %s", c.name, body, c.want)
		}
	}
}

func TestChatStream_ReasoningEffortWire(t *testing.T) {
	for _, c := range []struct {
		name   string
		optIn  bool
		effort string
		want   string
	}{
		{
			name:   "not opted in → no key",
			effort: "high",
			want: `{"model":"m","messages":[{"role":"user","content":"hi"}],"stream":true,` +
				`"stream_options":{"include_usage":true}}`,
		},
		{
			name:   "opted in, empty → no key",
			optIn:  true,
			effort: "",
			want: `{"model":"m","messages":[{"role":"user","content":"hi"}],"stream":true,` +
				`"stream_options":{"include_usage":true}}`,
		},
		{
			name:   "opted in, high → key appended",
			optIn:  true,
			effort: "high",
			want: `{"model":"m","messages":[{"role":"user","content":"hi"}],"stream":true,` +
				`"stream_options":{"include_usage":true},"reasoning_effort":"high"}`,
		},
	} {
		var body []byte
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ = io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
		}))
		client := NewCompatible("k", srv.URL)
		if c.optIn {
			client.SetReasoningEffort(true)
		}
		ch, err := client.ChatStream(context.Background(), llm.ChatRequest{
			Model: "m", Messages: []llm.Message{{Role: "user", Content: "hi"}}, ReasoningEffort: c.effort,
		})
		if err != nil {
			srv.Close()
			t.Fatalf("%s: %v", c.name, err)
		}
		drain(ch)
		srv.Close()
		if string(body) != c.want {
			t.Errorf("%s: wire bytes drifted\n got %s\nwant %s", c.name, body, c.want)
		}
	}
}

// Hijacking and closing the connection reproduces an HTTP/2 reset: before the
// status line it fails the open, after a partial body it fails the read.

// abortBeforeHeaders closes the connection without writing a status
// line, so the client's Do() fails with a transport error.
func abortBeforeHeaders(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	c, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		t.Fatalf("hijack: %v", err)
	}
	_ = c.Close()
}

// abortAfter writes body (SSE bytes) as a chunked 200 and then kills the
// connection — the mid-stream break shape.
func abortAfter(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	if body != "" {
		_, _ = w.Write([]byte(body))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	c, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		t.Fatalf("hijack: %v", err)
	}
	_ = c.Close()
}

func textOf(events []llm.Event) string {
	var b strings.Builder
	for _, e := range events {
		if d, ok := e.(llm.TextDelta); ok {
			b.WriteString(d.Delta)
		}
	}
	return b.String()
}

func countErrors(events []llm.Event) []error {
	var errs []error
	for _, e := range events {
		if ee, ok := e.(llm.ErrorEvent); ok {
			errs = append(errs, ee.Err)
		}
	}
	return errs
}

const stopThenDone = "data: {\"choices\":[{\"delta\":{\"content\":\"Hello\"},\"finish_reason\":null}]}\n\n" +
	"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
	"data: [DONE]\n\n"

func TestChatStream_OpenFailure_RetriedOnce(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			abortBeforeHeaders(t, w)
			return
		}
		_, _ = w.Write([]byte(stopThenDone))
	}))
	defer srv.Close()

	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{
		Messages: []llm.Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("ChatStream returned an error after a recoverable open failure: %v", err)
	}
	events := drain(ch)

	if got := hits.Load(); got != 2 {
		t.Errorf("server saw %d attempts, want 2 (one retry)", got)
	}
	if errs := countErrors(events); len(errs) != 0 {
		t.Errorf("recovered retry must not surface an error, got %v", errs)
	}
	if text := textOf(events); text != "Hello" {
		t.Errorf("text = %q, want %q", text, "Hello")
	}
	if done := findTurnDone(t, events); done.FinishReason != "stop" {
		t.Errorf("finish_reason = %q, want stop", done.FinishReason)
	}
}

func TestChatStream_OpenFailure_Exhausted(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		abortBeforeHeaders(t, w)
	}))
	defer srv.Close()

	_, err := fastClient(srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err == nil {
		t.Fatal("expected an error once the retry budget is spent")
	}
	if !strings.Contains(err.Error(), "after 5 attempts") {
		t.Errorf("error = %q, want it to carry \"after 5 attempts\"", err)
	}
	if got := hits.Load(); got != 5 {
		t.Errorf("server saw %d attempts, want 5 (the ladder's ceiling)", got)
	}
}

// TestChatStream_RetryStatus: 5xx and 429 are transient (they walk the
// whole ladder); any other 4xx is a configuration problem and must fail
// immediately — retrying a 401 just wastes a round.
func TestChatStream_RetryStatus(t *testing.T) {
	cases := []struct {
		name         string
		status       int
		wantTries    int32
		wantErrAnnot bool
	}{
		{"500", http.StatusInternalServerError, 5, true},
		{"429", http.StatusTooManyRequests, 5, true},
		{"401", http.StatusUnauthorized, 1, false},
		{"400", http.StatusBadRequest, 1, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(`{"error":{"message":"nope"}}`))
			}))
			defer srv.Close()

			_, err := fastClient(srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
			if err == nil {
				t.Fatal("expected an error")
			}
			if got := hits.Load(); got != c.wantTries {
				t.Errorf("server saw %d attempts, want %d", got, c.wantTries)
			}
			if c.wantErrAnnot && !strings.Contains(err.Error(), "after 5 attempts") {
				t.Errorf("error = %q, want it annotated with the attempt count", err)
			}
			if !c.wantErrAnnot && strings.Contains(err.Error(), "attempts") {
				t.Errorf("non-transient %d must not be retried, error = %q", c.status, err)
			}
			// The status stays readable through the attempt annotation
			// (mid-turn compaction keys its overflow retry on it).
			if got := llm.HTTPStatusOf(err); got != c.status {
				t.Errorf("llm.HTTPStatusOf = %d, want %d", got, c.status)
			}
		})
	}
}

func TestChatStream_BreakAfterFirstDelta_NotReopened(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		abortAfter(t, w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"},\"finish_reason\":null}]}\n\n")
	}))
	defer srv.Close()

	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{
		Messages: []llm.Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	events := drain(ch)

	if got := hits.Load(); got != 1 {
		t.Errorf("server saw %d attempts, want 1 (a partial stream must not be re-opened)", got)
	}
	if text := textOf(events); text != "Hi" {
		t.Errorf("text = %q, want %q exactly once (no duplication)", text, "Hi")
	}
	done := findTurnDone(t, events)
	if !strings.HasPrefix(done.FinishReason, "stream_error:") {
		t.Errorf("finish_reason = %q, want the stream_error: sentinel (the break must be visible)", done.FinishReason)
	}
	if errs := countErrors(events); len(errs) != 0 {
		t.Errorf("a committed partial turn reports via TurnDone, not ErrorEvent; got %v", errs)
	}
}

func TestChatStream_BreakMidToolCall_SentinelAndCalls(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		abortAfter(t, w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c1\",\"type\":\"function\",\"function\":{\"name\":\"read\",\"arguments\":\"{\\\"path\\\":\\\"a\\\"}\"}}]},\"finish_reason\":null}]}\n\n")
	}))
	defer srv.Close()

	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{
		Messages: []llm.Message{{Role: "user", Content: "go"}},
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	events := drain(ch)

	if got := hits.Load(); got != 1 {
		t.Errorf("server saw %d attempts, want 1 (call fragments were already buffered)", got)
	}
	var calls []llm.ToolCallDone
	for _, e := range events {
		if d, ok := e.(llm.ToolCallDone); ok {
			calls = append(calls, d)
		}
	}
	if len(calls) != 1 || calls[0].ID != "c1" {
		t.Fatalf("ToolCallDone = %+v, want the buffered c1 call (canRetry needs ToolCalls>0)", calls)
	}
	done := findTurnDone(t, events)
	if !strings.HasPrefix(done.FinishReason, "stream_error:") {
		t.Errorf("finish_reason = %q, want a stream_error: sentinel", done.FinishReason)
	}
	if done.FinishReason == "tool_calls" {
		t.Error("finish must not claim tool_calls — the ids are unverified")
	}
}

// TestChatStream_ReopenWhenBodyBreaksBeforeAnyEvent: headers arrived,
// the body died before a single delta — nothing is visible, so the
// client re-opens once and the turn completes as if it never happened.
func TestChatStream_ReopenWhenBodyBreaksBeforeAnyEvent(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			abortAfter(t, w, "")
			return
		}
		_, _ = w.Write([]byte(stopThenDone))
	}))
	defer srv.Close()

	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{
		Messages: []llm.Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	events := drain(ch)

	if got := hits.Load(); got != 2 {
		t.Errorf("server saw %d attempts, want 2 (an eventless break is safe to re-open)", got)
	}
	if errs := countErrors(events); len(errs) != 0 {
		t.Errorf("recovered re-open must not surface an error, got %v", errs)
	}
	if text := textOf(events); text != "Hello" {
		t.Errorf("text = %q, want Hello", text)
	}
}

func TestChatStream_ReopenExhausted_BreakBeforeAnyEvent(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		abortAfter(t, w, "")
	}))
	defer srv.Close()

	ch, err := fastClient(srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	events := drain(ch)

	if got := hits.Load(); got != 5 {
		t.Errorf("server saw %d attempts, want 5 (the ladder's ceiling)", got)
	}
	if errs := countErrors(events); len(errs) != 0 {
		t.Errorf("an eventless break must not surface an ErrorEvent (it kills the round); got %v", errs)
	}
	if got := textOf(events); got != "" {
		t.Errorf("text = %q, want nothing (no attempt produced an event)", got)
	}
	done := findTurnDone(t, events)
	if !strings.HasPrefix(done.FinishReason, "stream_error:") {
		t.Errorf("finish_reason = %q, want the stream_error: sentinel", done.FinishReason)
	}
	if !strings.Contains(done.FinishReason, "after 5 attempts") {
		t.Errorf("finish_reason = %q, want the attempt-count annotation", done.FinishReason)
	}
}

func TestChatStream_EmptyBody_CappedAtTwo(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK) // clean body, no delta at all
	}))
	defer srv.Close()

	ch, err := fastClient(srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	events := drain(ch)

	if got := hits.Load(); got != int32(retry.Default.EmptyAttempts) {
		t.Errorf("server saw %d attempts, want %d (the Empty class ceiling)", got, retry.Default.EmptyAttempts)
	}
	if text := textOf(events); text != "" {
		t.Errorf("text = %q, want nothing", text)
	}
	done := findTurnDone(t, events)
	if done.FinishReason != "" {
		t.Errorf("finish_reason = %q, want a clean empty finish (the agent's empty guard owns it)", done.FinishReason)
	}
}

func TestChatStream_SharedBudgetAcrossPhases(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			abortBeforeHeaders(t, w)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ch, err := fastClient(srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	events := drain(ch)

	if got := hits.Load(); got != 2 {
		t.Errorf("server saw %d POSTs, want 2 (one pool, not attempts per phase)", got)
	}
	done := findTurnDone(t, events)
	if done.FinishReason != "" {
		t.Errorf("finish_reason = %q, want a clean empty finish", done.FinishReason)
	}
}

func TestChatStream_RetryAfterHonoured(t *testing.T) {
	var (
		hits atomic.Int32
		mu   sync.Mutex
		at   []time.Time
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		at = append(at, time.Now())
		mu.Unlock()
		if hits.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"slow down"}}`))
			return
		}
		_, _ = w.Write([]byte(stopThenDone))
	}))
	defer srv.Close()

	// A policy that permits the named second (fastPolicy's Max is 4ms,
	// too tight to honour "Retry-After: 1"), but whose OWN waits are
	// still tiny — so the measured gap can only come from the header.
	p := retry.Default
	p.Base = time.Millisecond
	p.Max = 2 * time.Second
	p.Budget = 0
	ch, err := newWithPolicy("k", srv.URL, llm.NewHTTPClient(), p).ChatStream(context.Background(), llm.ChatRequest{})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	drain(ch)

	mu.Lock()
	defer mu.Unlock()
	if len(at) != 2 {
		t.Fatalf("server saw %d attempts, want 2", len(at))
	}
	if gap := at[1].Sub(at[0]); gap < time.Second {
		t.Errorf("retry gap = %v, want >= 1s (Retry-After must beat the ladder's guess)", gap)
	}
}

func TestChatStream_RetryAfterOverMax_GivesUp(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
	}))
	defer srv.Close()

	// Production ladder: Max is 8s, and the server asks for 60.
	_, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{})
	if err == nil {
		t.Fatal("expected the rate-limit error to surface")
	}
	if !strings.Contains(err.Error(), "429") {
		t.Errorf("error = %v, want the 429 status preserved", err)
	}
	if got := hits.Load(); got != 1 {
		t.Errorf("server saw %d attempts, want 1 (a Retry-After past Max is not slept out)", got)
	}
	if strings.Contains(err.Error(), "attempts") {
		t.Errorf("error = %q, must not claim a retry it never made", err)
	}
}

func TestChatStream_RetryBodyByteIdentical(t *testing.T) {
	var (
		hits   atomic.Int32
		mu     sync.Mutex
		bodies [][]byte
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, b)
		mu.Unlock()
		if hits.Add(1) == 1 {
			abortBeforeHeaders(t, w)
			return
		}
		_, _ = w.Write([]byte(stopThenDone))
	}))
	defer srv.Close()

	req := llm.ChatRequest{
		Model:     "m",
		MaxTokens: 64,
		Messages: []llm.Message{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: "hi"},
		},
		Tools: []llm.ToolDef{{Name: "read", Description: "r", Schema: []byte(`{"type":"object"}`)}},
	}
	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), req)
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	drain(ch)

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("recorded %d request bodies, want 2", len(bodies))
	}
	if !bytes.Equal(bodies[0], bodies[1]) {
		t.Errorf("retry body drifted from the first attempt:\n got %s\nwant %s", bodies[1], bodies[0])
	}
}

func TestChatStream_410_ModelDeprecated(t *testing.T) {
	const body = `{"type":"error","error":{"type":"ModelDeprecated",` +
		`"message":"Model longcat-2.5-free has been deprecated. Use longcat-2.5 instead."},` +
		`"metadata":{"model":"longcat-2.5-free","replacement":"longcat-2.5"}}`
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusGone)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	_, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{Model: "longcat-2.5-free"})
	if err == nil {
		t.Fatal("410 must be an error")
	}
	var dep *llm.ModelDeprecatedError
	if !errors.As(err, &dep) {
		t.Fatalf("error = %T %v, want *llm.ModelDeprecatedError", err, err)
	}
	if dep.Model != "longcat-2.5-free" || dep.Replacement != "longcat-2.5" {
		t.Errorf("parsed = {model:%q replacement:%q}, want the envelope's ids", dep.Model, dep.Replacement)
	}
	if !strings.Contains(dep.Detail, "has been deprecated") {
		t.Errorf("detail = %q, want the vendor's message", dep.Detail)
	}
	if got := hits.Load(); got != 1 {
		t.Errorf("410 was retried: %d attempts, want 1", got)
	}
	// The rendered line is human prose; the raw envelope must not leak.
	if msg := dep.Error(); strings.Contains(msg, "metadata") || !strings.Contains(msg, "longcat-2.5") {
		t.Errorf("Error() = %q, want a readable sentence naming the replacement", msg)
	}
}

// TestChatStream_410_UnparseableBody: a proxy (or a gateway having a bad
// day) can answer 410 with plain text. The typed error still results, just
// without a replacement — the caller then reports instead of migrating.
func TestChatStream_410_UnparseableBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
		_, _ = w.Write([]byte("gone\n"))
	}))
	defer srv.Close()

	_, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{Model: "x"})
	var dep *llm.ModelDeprecatedError
	if !errors.As(err, &dep) {
		t.Fatalf("error = %T %v, want *llm.ModelDeprecatedError", err, err)
	}
	if dep.Replacement != "" {
		t.Errorf("replacement = %q, want empty for a non-JSON body", dep.Replacement)
	}
	if !strings.Contains(dep.Error(), "no replacement") {
		t.Errorf("Error() = %q, want it to say no replacement was named", dep.Error())
	}
}

// Read-vision's history shape: the tool message stays a plain string and
// the image rides the following user message in array form.
func TestChatStream_ToolResultThenUserImage(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()
	ch, err := NewCompatible("k", srv.URL).ChatStream(context.Background(), llm.ChatRequest{
		Messages: []llm.Message{
			{Role: "user", Content: "look"},
			{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "t1", Name: "read", Arguments: `{"path":"a.png"}`}}},
			{Role: "tool", ToolCallID: "t1", Content: "a.png: PNG image", Images: []llm.Image{{URL: "data:image/png;base64,SEFDSw=="}}},
			{Role: "user", Content: "[image: a.png — from read t1, attached natively]", Images: []llm.Image{{URL: "data:image/png;base64,QUJD"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	drain(ch)
	var req struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatal(err)
	}
	if len(req.Messages) != 4 || string(req.Messages[2].Content) != `"a.png: PNG image"` {
		t.Fatalf("tool message must stay a plain string (Images ignored): %s", body)
	}
	if req.Messages[3].Role != "user" || !strings.Contains(string(req.Messages[3].Content), `"image_url"`) {
		t.Fatalf("image message = %s", req.Messages[3].Content)
	}
}
