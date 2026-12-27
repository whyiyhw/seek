package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/acp"
)

// last message is a tool result → wrap up with "seen=<n>:<last user>"
// otherwise (fresh turn)       → one bash tool call
type steerE2EBackend struct {
	srv *httptest.Server

	mu     sync.Mutex
	bodies []string
}

func newSteerE2EBackend(t *testing.T) *steerE2EBackend {
	t.Helper()
	b := &steerE2EBackend{}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		b.mu.Lock()
		b.bodies = append(b.bodies, string(raw))
		b.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if endsInToolResult(raw) {
			users, last := 0, ""
			var req struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.Unmarshal(raw, &req)
			for _, m := range req.Messages {
				if m.Role == "user" {
					users++
					last = m.Content
				}
			}
			chunk, _ := json.Marshal(map[string]any{
				"choices": []any{map[string]any{
					"delta":         map[string]any{"content": "seen=" + itoa(users) + ":" + last},
					"finish_reason": nil,
				}},
			})
			_, _ = io.WriteString(w, "data: "+string(chunk)+"\n\n")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":30,"completion_tokens":3}}`+"\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		cmd := "sleep 2"
		if strings.Contains(lastUserContent(raw), "long work") {
			cmd = "sleep 30"
		}
		call := map[string]any{"choices": []any{map[string]any{
			"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": "b1", "type": "function",
				"function": map[string]any{"name": "bash", "arguments": `{"command":"` + cmd + `","timeout_ms":120000}`},
			}}},
			"finish_reason": nil,
		}}}
		chunk, _ := json.Marshal(call)
		_, _ = io.WriteString(w, "data: "+string(chunk)+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(b.srv.Close)
	return b
}

// bodiesSnapshot copies the recorded request bodies.
func (b *steerE2EBackend) bodiesSnapshot() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]string, len(b.bodies))
	copy(out, b.bodies)
	return out
}

// injectedUserAfterTool reports whether some request body carries a user
// message containing marker positioned AFTER its last tool message — which is
// the only legal injection boundary (assistant(tool_calls) must stay adjacent
// to its tool results).
func injectedUserAfterTool(bodies []string, marker string) bool {
	for _, body := range bodies {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if json.Unmarshal([]byte(body), &req) != nil {
			continue
		}
		lastTool, injected := -1, -1
		for i, m := range req.Messages {
			switch {
			case m.Role == "tool":
				lastTool = i
			case m.Role == "user" && injected < 0 && strings.Contains(m.Content, marker):
				injected = i
			}
		}
		if lastTool >= 0 && injected > lastTool {
			return true
		}
	}
	return false
}

// anyBodyContains reports whether any request body carries marker.
func anyBodyContains(bodies []string, marker string) bool {
	for _, body := range bodies {
		if strings.Contains(body, marker) {
			return true
		}
	}
	return false
}

func turnStopReasons(t *testing.T, l *frameLog, sid string) []string {
	t.Helper()
	var out []string
	for _, m := range l.snapshot() {
		if !isUpdateFor(m, sid) || !strings.Contains(string(m["params"]), "_seek_turn_stop") {
			continue
		}
		var p struct {
			Update struct {
				StopReason string `json:"stopReason"`
			} `json:"update"`
		}
		if err := json.Unmarshal(m["params"], &p); err != nil {
			t.Fatalf("turn_stop params: %v (%s)", err, m["params"])
		}
		out = append(out, p.Update.StopReason)
	}
	return out
}

func frameIndex(l *frameLog, pred func(map[string]json.RawMessage) bool) int {
	for i, m := range l.snapshot() {
		if pred(m) {
			return i
		}
	}
	return -1
}

// promptResponseID matches the response frame for one session/prompt id.
func promptResponseID(id string) func(map[string]json.RawMessage) bool {
	return func(m map[string]json.RawMessage) bool {
		return rawEq(m["id"], id) && (len(m["result"]) > 0 || len(m["error"]) > 0)
	}
}

func TestACPInjectE2E_SteerJoinsRunningTurn(t *testing.T) {
	if acp.FrameStopInjected != frameStopInjected {
		t.Fatalf("acp.FrameStopInjected = %q, but the pinned wire literal is %q — a client reading the old spelling would lose the steered-vs-ended distinction", acp.FrameStopInjected, frameStopInjected)
	}
	backend := newSteerE2EBackend(t)
	c := startACPChild(t, backend.srv.URL, t.TempDir(), "SEEK_ACP_YOLO=1")
	dir := multiDir(t)

	c.rpc(t, 1, "initialize", map[string]any{"protocolVersion": 1})
	c.waitWhere(t, "initialize response", 60*time.Second, func(m map[string]json.RawMessage) bool {
		return rawEq(m["id"], "1")
	})
	sid := newSessionOn(t, c, 2, dir)

	log := &frameLog{}
	go func() {
		for m := range c.frames {
			log.add(m)
		}
	}()

	const injectText = "ALSO-CHECK-Y"
	c.rpc(t, 10, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []map[string]string{{"type": "text", "text": "run the echo"}},
	})
	// Wait until the bash call is actually running: that is the state a
	// follow-up joins (Paseo's steerPendingPrompt keeps a running tool
	// alive across it).
	log.wait(t, "bash in progress", 60*time.Second, func(m map[string]json.RawMessage) bool {
		return isUpdateFor(m, sid) && strings.Contains(string(m["params"]), `"toolCallId":"b1"`) &&
			strings.Contains(string(m["params"]), `"status":"in_progress"`)
	})
	c.rpc(t, 11, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []map[string]string{{"type": "text", "text": injectText}},
	})

	// The follow-up must be answered FIRST (the original prompt's
	// request is still open) — that is the overlap Paseo's
	// steerPendingPrompt needs.
	resp11 := log.wait(t, "follow-up response (id 11)", 60*time.Second, promptResponseID("11"))
	if len(resp11["error"]) > 0 {
		t.Fatalf("follow-up was rejected, not injected: %s", resp11["error"])
	}
	if !strings.Contains(string(resp11["result"]), `"end_turn"`) {
		t.Fatalf("follow-up result = %s, want the spec's end_turn (it produced no turn of its own)", resp11["result"])
	}
	if idx11, idx10 := frameIndex(log, promptResponseID("11")), frameIndex(log, promptResponseID("10")); idx10 >= 0 && idx11 > idx10 {
		t.Fatalf("follow-up answered after the original turn ended (11 at frame %d, 10 at %d) — that is replacement, not steering", idx11, idx10)
	}

	log.awaitPromptResponse(t, "10")
	if got := log.lastAgentChunk(t, sid); !strings.Contains(got, "seen=2:"+injectText) {
		t.Fatalf("first turn's final answer = %q, want seen=2:%s (the follow-up joined THIS turn's history)", got, injectText)
	}

	// ① the frame distinguishes "steered" from "ended", and the first
	// turn still ends normally — its own termination frame included.
	if got, want := turnStopReasons(t, log, sid), []string{frameStopInjected, "end_turn"}; !equalStrings(got, want) {
		t.Fatalf("turn_stop frames = %v, want %v (one injected for the follow-up, one end_turn for the original)", got, want)
	}
	// The injected frame precedes its own response (spec: response is the
	// last word of the request).
	injIdx, respIdx := frameIndex(log, func(m map[string]json.RawMessage) bool {
		return isUpdateFor(m, sid) && strings.Contains(string(m["params"]), `"stopReason":"`+frameStopInjected+`"`)
	}), frameIndex(log, promptResponseID("11"))
	if injIdx < 0 || injIdx > respIdx {
		t.Fatalf("injected frame at %d, follow-up response at %d — frame must come first", injIdx, respIdx)
	}

	// What the MODEL saw: the text landed after the tool result, in the
	// same conversation.
	if !injectedUserAfterTool(backend.bodiesSnapshot(), injectText) {
		t.Fatalf("no model request carried %q after a tool result — the injection never reached the running turn\nbodies:\n%s",
			injectText, backend.bodiesSnapshot())
	}
}

// TestACPInjectE2E_CancelStillReachesTheOriginalTurn is acceptance ②:
// after a steer was accepted into a turn whose bash is running, Stop
// cancels that turn and the undelivered text dies with it.
func TestACPInjectE2E_CancelStillReachesTheOriginalTurn(t *testing.T) {
	backend := newSteerE2EBackend(t)
	c := startACPChild(t, backend.srv.URL, t.TempDir(), "SEEK_ACP_YOLO=1")
	dir := multiDir(t)

	c.rpc(t, 1, "initialize", map[string]any{"protocolVersion": 1})
	c.waitWhere(t, "initialize response", 60*time.Second, func(m map[string]json.RawMessage) bool {
		return rawEq(m["id"], "1")
	})
	sid := newSessionOn(t, c, 2, dir)

	log := &frameLog{}
	go func() {
		for m := range c.frames {
			log.add(m)
		}
	}()

	const steerText = "STEER-DISCARDED-BY-STOP"
	c.rpc(t, 20, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []map[string]string{{"type": "text", "text": "long work, then I hit stop"}},
	})
	// Wait for the sleep to actually be running — the steer must join a
	// tool, not a settled answer.
	log.wait(t, "bash in progress", 60*time.Second, func(m map[string]json.RawMessage) bool {
		return isUpdateFor(m, sid) && strings.Contains(string(m["params"]), `"toolCallId":"b1"`) &&
			strings.Contains(string(m["params"]), `"status":"in_progress"`)
	})
	c.rpc(t, 21, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []map[string]string{{"type": "text", "text": steerText}},
	})
	resp21 := log.wait(t, "steer response (id 21)", 60*time.Second, promptResponseID("21"))
	if len(resp21["error"]) > 0 {
		t.Fatalf("steer was rejected: %s", resp21["error"])
	}

	// The human hits Stop. It must reach the ORIGINAL turn: the
	// registration the injection never touched.
	c.notify(t, "session/cancel", map[string]any{"sessionId": sid})
	resp20 := log.wait(t, "cancelled original response (id 20)", 90*time.Second, promptResponseID("20"))
	if !strings.Contains(string(resp20["result"]), `"cancelled"`) {
		t.Fatalf("original prompt result = %s, want cancelled (Stop must reach the running turn, not be swallowed by the steer)", resp20["result"])
	}

	// The queued text never reached the model: beginTurnSession's clear
	// is what keeps "Esc stops everything" honest.
	if anyBodyContains(backend.bodiesSnapshot(), steerText) {
		t.Fatalf("the injected text %q appears in a model request — cancel must discard undelivered text\nbodies:\n%s",
			steerText, backend.bodiesSnapshot())
	}
}

// frameStopInjected is acp.FrameStopInjected spelled out for these
// wire-literal assertions; the pin in test ① fails if the constant moves
// without the wire moving with it.
const frameStopInjected = "injected"

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
