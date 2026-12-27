package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/cache"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// halfAnswer streams the start of an answer, calls sent, then hangs until the
// client goes away.
func halfAnswer(sent func()) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // or the server misses the client leaving
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, `{"choices":[{"index":0,"delta":{"role":"assistant","content":"beginni"}}]}`)
		w.(http.Flusher).Flush()
		sent()
		<-r.Context().Done()
	}
}

func TestRunPrint_CancelMidStreamIsNotSuccess(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	srv := httptest.NewServer(halfAnswer(func() { time.AfterFunc(100*time.Millisecond, cancel) }))
	defer srv.Close()
	ag, err := agent.New(agent.Config{
		Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:  deepseek.ModelV41Flash,
	})
	if err != nil {
		t.Fatal(err)
	}
	var runErr error
	stdout := captureStdoutString(t, func() {
		_ = captureStderr(t, func() {
			runErr = runPrint(ctx, ag, cache.New(), deepseek.ModelV41Flash, false, false, "hi", nil, nil, nil, nil, endCompact{})
		})
	})
	if !errors.Is(runErr, errInterrupted) {
		t.Errorf("err = %v, want errInterrupted", runErr)
	}
	if !strings.Contains(stdout, "beginni") {
		t.Errorf("stdout = %q, want the text so far", stdout)
	}
}

func TestCutShort(t *testing.T) {
	live, gone := context.Background(), canceledCtx()
	for _, tc := range []struct {
		name   string
		ctx    context.Context
		finish string
		want   bool
	}{
		{"signal mid-run", gone, "", true},
		{"signal after the answer was complete", gone, "stop", false},
		{"signal after a limit stopped the run", gone, agent.FinishMaxTurns, false},
		{"provider sent no finish_reason", live, "", false},
	} {
		if got := cutShort(tc.ctx, agent.AgentEnd{Finish: tc.finish}); got != tc.want {
			t.Errorf("%s: cutShort = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func canceledCtx() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}
