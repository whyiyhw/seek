package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/cache"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// The `-p --json` stream is what programs read, so these tests run the real
// runJSON against a fake backend. (Until 2026-12-27 this file checked a copy
// of runJSON's loop kept in the test itself; it could not fail.)

func typeSeq(lines []jsonLine) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l.Type
	}
	return out
}

// jsonStubTool answers with a fixed reply or error.
type jsonStubTool struct {
	name, reply string
	err         error
}

func (s jsonStubTool) Name() string            { return s.name }
func (s jsonStubTool) Description() string     { return "test tool" }
func (s jsonStubTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (s jsonStubTool) Execute(context.Context, json.RawMessage) (string, error) {
	return s.reply, s.err
}

func runJSONAgainst(t *testing.T, ctx context.Context, h http.HandlerFunc) ([]jsonLine, error) {
	t.Helper()
	srv := httptest.NewServer(h)
	defer srv.Close()
	ag, err := agent.New(agent.Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: "sys",
		Tools: tools.New().
			Add(jsonStubTool{name: "good", reply: "file body"}).
			Add(jsonStubTool{name: "bad", err: errors.New("no such file")}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return captureRunJSON(t, func() error {
		return runJSON(ctx, ag, cache.New(), deepseek.ModelV41Flash,
			false, false, "hi", nil, nil, nil, nil, nil, endCompact{})
	})
}

func sse(w io.Writer, chunks ...string) {
	for _, c := range chunks {
		_, _ = io.WriteString(w, "data: "+c+"\n\n")
	}
}

func TestRunJSON_ToolRun(t *testing.T) {
	var hits atomic.Int32
	lines, err := runJSONAgainst(t, context.Background(), func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if hits.Add(1) == 1 {
			sse(w,
				`{"choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"look first"}}]}`,
				`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"good","arguments":"{\"path\":\"a\"}"}},{"index":1,"id":"c2","type":"function","function":{"name":"bad","arguments":"{}"}}]}}]}`,
				`{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
				`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":3,"prompt_cache_hit_tokens":4,"prompt_cache_miss_tokens":6,"total_tokens":13}}`,
				`[DONE]`)
			return
		}
		sse(w,
			`{"choices":[{"index":0,"delta":{"role":"assistant","content":"done"}}]}`,
			`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":2,"prompt_cache_hit_tokens":10,"prompt_cache_miss_tokens":10,"total_tokens":22}}`,
			`[DONE]`)
	})
	if err != nil {
		t.Fatalf("runJSON: %v", err)
	}
	if lines[0].Type != "agent_start" || lines[0].Model != deepseek.ModelV41Flash {
		t.Errorf("first line = %+v, want agent_start with the model", lines[0])
	}
	// Consumers read the model off the first line only; the field stays additive.
	for _, l := range lines[1:] {
		if l.Model != "" {
			t.Errorf("%s line carries model %q, want it on agent_start only", l.Type, l.Model)
		}
	}
	if raw, _ := json.Marshal(jsonLine{Type: "text_delta"}); strings.Contains(string(raw), "model") {
		t.Errorf("a line without a model = %s, want no model key", raw)
	}
	byKey := map[string]jsonLine{}
	for _, l := range lines {
		byKey[l.Type+l.ID] = l // one line per type here, except the tool lines
	}
	if l := byKey["reasoning_delta"]; l.Delta != "look first" {
		t.Errorf("reasoning_delta = %+v", l)
	}
	if l := byKey["text_delta"]; l.Delta != "done" {
		t.Errorf("text_delta = %+v", l)
	}
	if l := byKey["tool_startc1"]; l.Name != "good" || l.Args != `{"path":"a"}` {
		t.Errorf("tool_start c1 = %+v, want the name and arguments", l)
	}
	if l := byKey["tool_endc1"]; l.Name != "good" || l.Result != "file body" || l.Bytes != len("file body") || l.Error != "" {
		t.Errorf("tool_end c1 = %+v, want the result and its size", l)
	}
	if l := byKey["tool_endc2"]; l.Name != "bad" || l.Error != "no such file" || l.Result != "" {
		t.Errorf("tool_end c2 = %+v, want the error and no result", l)
	}
	end := lines[len(lines)-1]
	if end.Type != "agent_end" || end.Turns != 2 || end.ToolCalls != 2 ||
		end.PromptTokens != 30 || end.CompletionTokens != 5 || end.CacheHitTokens != 14 || end.FinishReason != "stop" {
		t.Errorf("last line = %+v, want agent_end with the totals of both turns", end)
	}
	got := typeSeq(lines)
	if i, j := slices.Index(got, "tool_start"), slices.Index(got, "tool_end"); i < 0 || j < i {
		t.Errorf("order = %v, want tool_start before tool_end", got)
	}
}

func TestRunJSON_FailedRequestEndsWithErrorLine(t *testing.T) {
	lines, err := runJSONAgainst(t, context.Background(), func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"message":"bad schema"}}`, http.StatusBadRequest)
	})
	last := lines[len(lines)-1]
	if err == nil || last.Type != "error" || !strings.Contains(last.Error, "bad schema") {
		t.Errorf("err = %v, last line = %+v; want both to carry the upstream message", err, last)
	}
}

// A cancelled run still closes its stream: the text so far, then an agent_end
// that says the run was cut short.
func TestRunJSON_CancelMidStreamClosesTheStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	start := time.Now()
	lines, err := runJSONAgainst(t, ctx, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, `{"choices":[{"index":0,"delta":{"role":"assistant","content":"beginni"}}]}`)
		w.(http.Flusher).Flush()
		time.AfterFunc(100*time.Millisecond, cancel) // after the client has read the text
		<-r.Context().Done()
	})
	if took := time.Since(start); took > 15*time.Second {
		t.Errorf("a cancelled run took %v to end", took)
	}
	if last := lines[len(lines)-1]; last.Type != "agent_end" || !slices.Contains(typeSeq(lines), "text_delta") {
		t.Errorf("lines = %v, want the text so far and then agent_end", typeSeq(lines))
	} else if last.FinishReason != "canceled" {
		t.Errorf("finish_reason = %q, want canceled", last.FinishReason)
	}
	if !errors.Is(err, errInterrupted) {
		t.Errorf("err = %v, want errInterrupted", err)
	}
}
