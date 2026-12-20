package main

// acp_maxturns.go — unit + real-binary tests:
//
//   - acpMaxTurnsFromEnv parses positive integers, ignores garbage;
//   - one `seek acp` child with SEEK_ACP_MAX_TURNS=2 against a backend that
//     answers every request with a tool call: the round stops after 2
//     model turns with response stopReason max_turn_requests, the
//     _seek_turn_stop frame says max_turns (right before the response),
//     and a visible agent_message_chunk notice with its own messageId
//     precedes the frame so a UI that folds max_turn_requests into
//     "turn completed" still shows the human why it stopped.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestACPMaxTurnsFromEnv(t *testing.T) {
	cases := []struct {
		in     string
		want   int
		wantOK bool
	}{
		{"", 0, false},
		{"  ", 0, false},
		{"50", 50, true},
		{" 400 ", 400, true},
		{"0", 0, false},
		{"-5", 0, false},
		{"abc", 0, false},
		{"1.5", 0, false},
	}
	for _, c := range cases {
		got, ok := acpMaxTurnsFromEnv(func(string) string { return c.in })
		if got != c.want || ok != c.wantOK {
			t.Errorf("acpMaxTurnsFromEnv(%q) = %d,%v want %d,%v", c.in, got, ok, c.want, c.wantOK)
		}
	}
}

func TestACPPaseoE2E_MaxTurnsNoticeAndStopReason(t *testing.T) {
	workDir := t.TempDir()
	var (
		mu   sync.Mutex
		reqs int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		mu.Lock()
		reqs++
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: "+`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"mt1","type":"function","function":{"name":"read","arguments":"{\"path\":\"missing.txt\"}"}}]},"finish_reason":null}]}`+"\n\n")
		_, _ = fmt.Fprint(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":3}}`+"\n\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)

	c := startACPChild(t, srv.URL, workDir,
		"SEEK_ACP_PROVIDER=deepseek", "SEEK_ACP_MODEL=",
		"DEEPSEEK_API_KEY=e2e-key", "DEEPSEEK_BASE_URL="+srv.URL,
		"GLM_API_KEY=", "SEEK_ACP_YOLO=1",
		"SEEK_ACP_MAX_TURNS=2", "SEEK_AUTO_COMPACT=0")
	sid := c.handshake(t, workDir)

	c.rpc(t, 3, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []map[string]string{{"type": "text", "text": "loop forever"}},
	})

	// 1. Visible notice: an agent_message_chunk with its own messageId.
	notice := c.waitWhere(t, "max_turns notice chunk", 60*time.Second, func(m map[string]json.RawMessage) bool {
		return rawEq(m["method"], "session/update") && strings.Contains(string(m["params"]), `"sessionUpdate":"agent_message_chunk"`)
	})
	var noticeFrame struct {
		Update struct {
			MessageID string `json:"messageId"`
			Content   struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	}
	if err := json.Unmarshal(notice["params"], &noticeFrame); err != nil {
		t.Fatalf("notice params = %s (%v)", notice["params"], err)
	}
	if !strings.Contains(noticeFrame.Update.MessageID, "max_turns") {
		t.Errorf("notice messageId = %q, want a dedicated max_turns id (separate assistant message)", noticeFrame.Update.MessageID)
	}
	if !strings.Contains(noticeFrame.Update.Content.Text, "max_turns=2") || !strings.Contains(noticeFrame.Update.Content.Text, "continues") {
		t.Errorf("notice text = %q, want it to name max_turns=2 and say the next message continues", noticeFrame.Update.Content.Text)
	}

	// 2. Termination frame after the notice, before the response.
	frame := c.waitWhere(t, "_seek_turn_stop frame", 60*time.Second, func(m map[string]json.RawMessage) bool {
		return rawEq(m["method"], "session/update") && strings.Contains(string(m["params"]), `"_seek_turn_stop"`)
	})
	if !strings.Contains(string(frame["params"]), `"stopReason":"max_turns"`) {
		t.Errorf("frame = %s, want stopReason max_turns", frame["params"])
	}
	if !strings.Contains(string(frame["params"]), `"finishReason":"max_turns"`) {
		t.Errorf("frame = %s, want finishReason max_turns", frame["params"])
	}

	// 3. Response answers the spec's own max_turn_requests.
	if reason := c.awaitTurnEndID(t, 3); reason != "max_turn_requests" {
		t.Fatalf("response stopReason = %q, want max_turn_requests", reason)
	}
	mu.Lock()
	got := reqs
	mu.Unlock()
	if got != 2 {
		t.Errorf("backend requests = %d, want 2 (SEEK_ACP_MAX_TURNS=2)", got)
	}
}
