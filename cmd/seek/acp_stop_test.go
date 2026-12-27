package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
	"github.com/whyiyhw/seek/pkg/retry"
)

// acp_stop_test.go — the fixture states for structured turn termination
// (c_vfgeam ③): normal / truncated / cancelled are the card's required
// three, timeout and internal-error pin the remaining enum values. Each
// fixture drives the REAL acpBackend.Prompt (agent + deepseek client)
// against a canned SSE upstream and asserts exactly one _seek_turn_stop
// frame, its classification, and the spec-side session/prompt response.

// stopTestBackend wires an acpBackend to an agent whose upstream is the
// given SSE server. store/sess stay nil (saveTurn no-ops — persistence
// is not what these fixtures assert).
func stopTestBackend(t *testing.T, srvURL string) *acpBackend {
	t.Helper()
	return stopTestBackendCfg(t, srvURL, nil)
}

// stopTestBackendCfg is stopTestBackend with an optional Config tweak —
// the round-level bound fixtures (MaxTotalTokens / MaxWallClock) set
// their bound here without changing the shared helper's signature.
func stopTestBackendCfg(t *testing.T, srvURL string, tweak func(*agent.Config)) *acpBackend {
	t.Helper()
	quick := retry.Default // production's attempt ceiling, without its waits
	quick.Base, quick.Max, quick.Budget = time.Millisecond, 4*time.Millisecond, 0
	cfg := agent.Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srvURL), deepseek.WithRetryPolicy(quick)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: "sys",
	}
	if tweak != nil {
		tweak(&cfg)
	}
	ag, err := agent.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return &acpBackend{ag: ag}
}

// stopFixture is one fixture's expectation: the frame classification,
// the response stopReason, and whether Prompt returns an error.
type stopFixture struct {
	name string
	// serve scripts the upstream SSE body.
	serve func(w http.ResponseWriter, r *http.Request)
	// ctx builds the turn's context (nil → background + cancel hook).
	ctx func(t *testing.T, cancelled *bool) context.Context
	// cfg optionally tweaks the agent.Config (round-level bound fixtures).
	cfg func(*agent.Config)

	wantFrame    acp.TurnStopUpdate // StopReason + FinishReason (+ Detail substring)
	wantDetailIn string
	wantResp     string
	wantErr      bool
}

// lastStopFrame finds the _seek_turn_stop frames among the recorded
// updates and returns the single one (nil-terminated slice otherwise).
func lastStopFrame(t *testing.T, ups []acp.SessionUpdate) acp.TurnStopUpdate {
	t.Helper()
	var frames []acp.TurnStopUpdate
	for _, u := range ups {
		if ts, ok := u.Update.(acp.TurnStopUpdate); ok {
			frames = append(frames, ts)
		}
	}
	if len(frames) != 1 {
		t.Fatalf("turn-stop frames = %d, want exactly 1 per session/prompt", len(frames))
	}
	if frames[0].SessionUpdate != acp.TurnStopSessionUpdate {
		t.Fatalf("frame tag = %q, want %q (an untagged update is dropped by every client)", frames[0].SessionUpdate, acp.TurnStopSessionUpdate)
	}
	// The frame must be the LAST update — it is emitted immediately
	// before the response, so anything after it would mean a stream
	// event slipped past the termination.
	if _, ok := ups[len(ups)-1].Update.(acp.TurnStopUpdate); !ok {
		t.Fatalf("termination frame is not the final update: %+v", ups[len(ups)-1])
	}
	return frames[0]
}

func TestACPBackend_Prompt_TerminationFixtures(t *testing.T) {
	fixtures := []stopFixture{
		{
			name: "normal completion",
			serve: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, strings.Join([]string{
					`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"hello there"}}]}`,
					``,
					`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
					``,
					`data: {"choices":[],"usage":{"prompt_tokens":5,"completion_tokens":3,"total_tokens":8}}`,
					``,
					`data: [DONE]`,
					``,
				}, "\n"))
			},
			wantFrame: acp.TurnStopUpdate{StopReason: acp.FrameStopEndTurn, FinishReason: "stop"},
			wantResp:  acp.StopEndTurn,
		},
		{
			// The c_4ap2ra killer: upstream ends the stream with
			// finish_reason=length (opencode lane's truncation family).
			// The turn COMPLETED — partial answer delivered — so the
			// client must see max_tokens, not a generic failure.
			name: "length truncation",
			serve: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, strings.Join([]string{
					`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"partial answ"}}]}`,
					``,
					`data: {"choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`,
					``,
					`data: {"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":5,"total_tokens":14}}`,
					``,
					`data: [DONE]`,
					``,
				}, "\n"))
			},
			wantFrame:    acp.TurnStopUpdate{StopReason: acp.FrameStopMaxTokens, FinishReason: "length"},
			wantDetailIn: "finish_reason=length",
			wantResp:     acp.StopMaxTokens,
		},
		{
			// Client hit stop mid-stream: the upstream stalls after one
			// delta; the test cancels when the delta lands.
			name: "client cancel",
			serve: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"beginni"}}]}`+"\n\n")
				w.(http.Flusher).Flush()
				<-r.Context().Done() // stall until the cancel aborts the request
			},
			ctx: func(t *testing.T, cancelled *bool) context.Context {
				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)
				return context.WithValue(ctx, cancelKey{}, hook{func() { *cancelled = true; cancel() }})
			},
			wantFrame: acp.TurnStopUpdate{StopReason: acp.FrameStopCancelled},
			wantResp:  acp.StopCancelled,
		},
		{
			// A driver-imposed deadline runs out while the upstream
			// stalls — the in-process analogue of the silent death
			// (the 5-minute provider HTTP Timeout lands the same
			// shape). Response answers cancelled (the spec enum has no
			// timeout value); the frame names silent_timeout.
			name: "deadline timeout",
			serve: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"beginni"}}]}`+"\n\n")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			},
			ctx: func(t *testing.T, _ *bool) context.Context {
				ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
				t.Cleanup(cancel)
				return ctx
			},
			wantFrame: acp.TurnStopUpdate{StopReason: acp.FrameStopSilentTimeout},
			wantResp:  acp.StopCancelled,
		},
		{
			// Round-level cumulative token bound: turn 1 spends 13 tokens
			// against a 10-token budget → the loop stops at the turn
			// boundary. The frame carries the lexical truth (token_budget);
			// the spec response enum answers max_tokens.
			name: "token budget",
			serve: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, strings.Join([]string{
					`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"tb1","type":"function","function":{"name":"read","arguments":"{\"path\":\"x\"}"}}]}}]}`,
					``,
					`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
					``,
					`data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`,
					``,
					`data: [DONE]`,
					``,
				}, "\n"))
			},
			cfg:          func(c *agent.Config) { c.MaxTotalTokens = 10 },
			wantFrame:    acp.TurnStopUpdate{StopReason: acp.FrameStopTokenBudget, FinishReason: agent.FinishTokenBudget},
			wantDetailIn: "finish_reason=token_budget",
			wantResp:     acp.StopMaxTokens,
		},
		{
			// Round-level wall-clock bound cuts the in-flight call: the
			// caller's ctx is live, so this is the planned wall_clock stop,
			// not the client-cancel or silent-timeout path.
			name: "wall clock",
			serve: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"slow"}}]}`+"\n\n")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			},
			cfg:          func(c *agent.Config) { c.MaxWallClock = 80 * time.Millisecond },
			wantFrame:    acp.TurnStopUpdate{StopReason: acp.FrameStopWallClock, FinishReason: agent.FinishWallClock},
			wantDetailIn: "finish_reason=wall_clock",
			wantResp:     acp.StopCancelled,
		},
		{
			// Round-level turn bound exhausted: every iteration ends in a
			// tool round, so the loop falls off MaxTurns without a final
			// answer. The frame names the bound (max_turns), the spec
			// response answers max_turn_requests, and a visible notice
			// chunk precedes the frame so a client that folds every
			// non-cancelled stopReason into "turn completed" still shows
			// the human why it stopped.
			name: "max turns",
			serve: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, strings.Join([]string{
					`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"mt1","type":"function","function":{"name":"read","arguments":"{\"path\":\"x\"}"}}]}}]}`,
					``,
					`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
					``,
					`data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`,
					``,
					`data: [DONE]`,
					``,
				}, "\n"))
			},
			cfg:          func(c *agent.Config) { c.MaxTurns = 2 },
			wantFrame:    acp.TurnStopUpdate{StopReason: acp.FrameStopMaxTurns, FinishReason: agent.FinishMaxTurns},
			wantDetailIn: "turn limit reached",
			wantResp:     acp.StopMaxTurnRequests,
		},
		{
			name: "internal error",
			serve: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "upstream exploded", http.StatusInternalServerError)
			},
			wantFrame: acp.TurnStopUpdate{StopReason: acp.FrameStopInternalError},
			wantErr:   true,
		},
	}

	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(fx.serve))
			defer srv.Close()
			b := stopTestBackendCfg(t, srv.URL, fx.cfg)

			ctx := context.Background()
			cancelled := false
			if fx.ctx != nil {
				ctx = fx.ctx(t, &cancelled)
			}
			var ups []acp.SessionUpdate
			sendU := func(u acp.SessionUpdate) {
				if m, ok := u.Update.(map[string]any); ok && m["sessionUpdate"] == "agent_message_chunk" {
					if h, ok2 := ctx.Value(cancelKey{}).(hook); ok2 && !cancelled {
						h.fire()
					}
				}
				ups = append(ups, u)
			}
			res, err := b.Prompt(ctx, acp.PromptParams{SessionID: "stop-test", Prompt: []acp.ContentBlock{{Type: "text", Text: "hi"}}}, sendU)

			if fx.wantErr != (err != nil) {
				t.Fatalf("err = %v, wantErr %v", err, fx.wantErr)
			}
			frame := lastStopFrame(t, ups)
			if frame.StopReason != fx.wantFrame.StopReason {
				t.Errorf("frame stopReason = %q, want %q", frame.StopReason, fx.wantFrame.StopReason)
			}
			if frame.FinishReason != fx.wantFrame.FinishReason {
				t.Errorf("frame finishReason = %q, want %q", frame.FinishReason, fx.wantFrame.FinishReason)
			}
			if fx.wantDetailIn != "" && !strings.Contains(frame.Detail, fx.wantDetailIn) {
				t.Errorf("frame detail = %q, want it to contain %q", frame.Detail, fx.wantDetailIn)
			}
			if err == nil && res.StopReason != fx.wantResp {
				t.Errorf("response stopReason = %q, want %q", res.StopReason, fx.wantResp)
			}
			if fx.wantErr && !strings.Contains(err.Error(), "upstream exploded") {
				t.Errorf("err = %v, want the upstream detail", err)
			}
		})
	}
}

// cancelKey / hook — a tiny vehicle so the cancel fixture can fire from
// inside sendU when the first streamed chunk lands.
type cancelKey struct{}
type hook struct{ fire func() }

// TestACPBackend_Prompt_EmptyPromptTerminates: the degenerate prompt
// (no text after routing) is also a termination — the frame invariant
// ("exactly one per session/prompt, on EVERY exit path") must hold.
func TestACPBackend_Prompt_EmptyPromptTerminates(t *testing.T) {
	b := stopTestBackend(t, "http://unused")
	var ups []acp.SessionUpdate
	res, err := b.Prompt(context.Background(), acp.PromptParams{
		SessionID: "empty",
		Prompt:    []acp.ContentBlock{{Type: "text", Text: ""}},
	}, func(u acp.SessionUpdate) { ups = append(ups, u) })
	if err != nil {
		t.Fatal(err)
	}
	if res.StopReason != acp.StopEndTurn {
		t.Fatalf("response = %q, want end_turn", res.StopReason)
	}
	frame := lastStopFrame(t, ups)
	if frame.StopReason != acp.FrameStopEndTurn {
		t.Fatalf("frame = %+v, want end_turn", frame)
	}
}

// TestACPBackend_Prompt_MaxTurnsNoticePrecedesFrame: the max_turns stop
// carries one visible notice (agent_message_chunk with its own messageId,
// rendered as a separate assistant message by clients that ignore the
// _seek_turn_stop extension) placed after the last tool update and BEFORE
// the termination frame — the frame stays the final update ahead of the
// response. The notice says which bound was hit and that the next prompt
// continues.
func TestACPBackend_Prompt_MaxTurnsNoticePrecedesFrame(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"mt1","type":"function","function":{"name":"read","arguments":"{\"path\":\"x\"}"}}]}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			``,
			`data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()
	b := stopTestBackendCfg(t, srv.URL, func(c *agent.Config) { c.MaxTurns = 3 })

	var ups []acp.SessionUpdate
	res, err := b.Prompt(context.Background(), acp.PromptParams{
		SessionID: "maxturns-notice",
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "go"}},
	}, func(u acp.SessionUpdate) { ups = append(ups, u) })
	if err != nil {
		t.Fatal(err)
	}
	if res.StopReason != acp.StopMaxTurnRequests {
		t.Fatalf("response stopReason = %q, want %q", res.StopReason, acp.StopMaxTurnRequests)
	}
	// Find the notice chunk and its position: must be the last
	// non-termination update.
	noticeIdx := -1
	var text, msgID string
	for i, u := range ups {
		m, ok := u.Update.(map[string]any)
		if !ok || m["sessionUpdate"] != "agent_message_chunk" {
			continue
		}
		// the model streamed no text (tool calls only), so the only
		// agent_message_chunk is the notice.
		noticeIdx = i
		msgID, _ = m["messageId"].(string)
		if c, ok := m["content"].(map[string]any); ok {
			text, _ = c["text"].(string)
		}
	}
	if noticeIdx == -1 {
		t.Fatalf("no visible max_turns notice chunk in updates: %+v", ups)
	}
	if msgID == "" {
		t.Errorf("notice chunk must carry its own messageId (a separate assistant message, not glued onto the answer)")
	}
	if !strings.Contains(text, "max_turns=3") || !strings.Contains(text, "continues") {
		t.Errorf("notice text = %q, want it to name the bound (max_turns=3) and say the next message continues", text)
	}
	frame := lastStopFrame(t, ups) // also asserts the frame is the last update
	if noticeIdx != len(ups)-2 {
		t.Errorf("notice at index %d, want %d (immediately before the termination frame at the end)", noticeIdx, len(ups)-2)
	}
	if frame.StopReason != acp.FrameStopMaxTurns {
		t.Errorf("frame stopReason = %q, want %q", frame.StopReason, acp.FrameStopMaxTurns)
	}
	if !strings.Contains(frame.Detail, "max_turns=3") {
		t.Errorf("frame detail = %q, want it to name max_turns=3", frame.Detail)
	}
}

// TestACPBackend_Prompt_MaxTurnsNoticeUniqueMessageIDs: two consecutive
// max-turns stops in one backend mint distinct messageIds, so the second
// notice renders as its own message instead of appending to the first.
func TestACPBackend_Prompt_MaxTurnsNoticeUniqueMessageIDs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"mt1","type":"function","function":{"name":"read","arguments":"{\"path\":\"x\"}"}}]}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			``,
			`data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()
	b := stopTestBackendCfg(t, srv.URL, func(c *agent.Config) { c.MaxTurns = 1 })
	run := func() string {
		var id string
		if _, err := b.Prompt(context.Background(), acp.PromptParams{
			SessionID: "maxturns-ids",
			Prompt:    []acp.ContentBlock{{Type: "text", Text: "go"}},
		}, func(u acp.SessionUpdate) {
			if m, ok := u.Update.(map[string]any); ok && m["sessionUpdate"] == "agent_message_chunk" {
				id, _ = m["messageId"].(string)
			}
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	first, second := run(), run()
	if first == "" || second == "" || first == second {
		t.Errorf("notice messageIds = %q, %q — want two distinct non-empty ids", first, second)
	}
}
