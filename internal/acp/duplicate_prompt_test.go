package acp

// Card c_n3hdal + c_c26s26 — the transport half of "a second
// session/prompt arrived while this session was already running a turn".
// These tests are the ones that were missing entirely: no function in
// server_test.go ever sent two session/prompt frames, which is why the
// first bug (map keyed by sessionId + unconditional delete) shipped.

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

// injectingBackend is fakeBackend + the optional TurnInjector sibling.
// The decision it returns is scripted per test, so both transport arms
// (accept → answer, decline → reject) are exercised.
type injectingBackend struct {
	fakeBackend
	inject func(ctx context.Context, p PromptParams, send func(SessionUpdate)) (PromptResult, error)
}

func (b injectingBackend) PromptDuringTurn(ctx context.Context, p PromptParams, send func(SessionUpdate)) (PromptResult, error) {
	if b.inject == nil {
		return PromptResult{}, errTestDecline
	}
	return b.inject(ctx, p, send)
}

var errTestDecline = &testDeclineError{}

type testDeclineError struct{}

func (*testDeclineError) Error() string { return "injection declined (test)" }

// blockingPrompt is the fixture every test here needs: a prompt whose
// turn does not finish until the test cancels it, so the second frame
// reliably arrives "in flight".
func blockingPrompt(started chan<- struct{}) func(ctx context.Context, p PromptParams, send func(SessionUpdate)) (PromptResult, error) {
	return func(ctx context.Context, p PromptParams, send func(SessionUpdate)) (PromptResult, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return PromptResult{StopReason: StopCancelled}, nil
	}
}

// TestServer_DuplicatePromptSameSession_Rejected_NoInjector: without a
// TurnInjector the second prompt is rejected between-turns (-32000,
// naming the in-flight turn) instead of being queued into oblivion — the
// "silently swallowed" half of card c_n3hdal.
func TestServer_DuplicatePromptSameSession_Rejected_NoInjector(t *testing.T) {
	started := make(chan struct{}, 1)
	enc, dec := startServer(t, fakeBackend{prompt: blockingPrompt(started)})
	send(t, enc, 70, "session/prompt", PromptParams{SessionID: "s"})
	<-started
	send(t, enc, 71, "session/prompt", PromptParams{SessionID: "s"})

	var e rpcError
	if err := json.Unmarshal(readMsg(t, dec)["error"], &e); err != nil {
		t.Fatalf("second prompt must be rejected, got %v", err)
	}
	if e.Code != -32000 {
		t.Fatalf("code = %d, want -32000 (between-turns rejection)", e.Code)
	}
	if !strings.Contains(e.Message, "in flight") {
		t.Fatalf("message = %q, want it to name the in-flight turn", e.Message)
	}

	// The first turn must still be cancellable — the rejection must not
	// have touched its registration.
	send(t, enc, -1, "session/cancel", map[string]string{"sessionId": "s"})
	var res PromptResult
	json.Unmarshal(readMsg(t, dec)["result"], &res)
	if res.StopReason != StopCancelled {
		t.Fatalf("first turn stopReason = %q, want cancelled", res.StopReason)
	}
}

// TestServer_DuplicatePrompt_InjectedAnswersWithoutASecondTurn is the
// accept arm: with a TurnInjector the second prompt is answered by the
// backend directly (no goroutine, no registration), its response is the
// spec's end_turn and the injected termination frame precedes it.
func TestServer_DuplicatePrompt_InjectedAnswersWithoutASecondTurn(t *testing.T) {
	started := make(chan struct{}, 1)
	var calls int
	var mu sync.Mutex
	b := injectingBackend{
		fakeBackend: fakeBackend{prompt: blockingPrompt(started)},
		inject: func(_ context.Context, p PromptParams, send func(SessionUpdate)) (PromptResult, error) {
			mu.Lock()
			calls++
			mu.Unlock()
			send(SessionUpdate{SessionID: p.SessionID, Update: NewTurnStop(FrameStopInjected, "queued into the running turn", "")})
			return PromptResult{StopReason: StopEndTurn}, nil
		},
	}
	enc, dec := startServer(t, b)
	send(t, enc, 72, "session/prompt", PromptParams{SessionID: "s"})
	<-started
	send(t, enc, 73, "session/prompt", PromptParams{SessionID: "s", Prompt: []ContentBlock{{Type: "text", Text: "steer"}}})

	// frame then response, in that order.
	var frame TaggedStop
	for {
		msg := readMsg(t, dec)
		var method string
		_ = json.Unmarshal(msg["method"], &method)
		if method == "session/update" {
			var params struct {
				Update json.RawMessage `json:"update"`
			}
			_ = json.Unmarshal(msg["params"], &params)
			var u struct {
				SessionUpdate string `json:"sessionUpdate"`
				StopReason    string `json:"stopReason"`
			}
			_ = json.Unmarshal(params.Update, &u)
			if u.SessionUpdate == TurnStopSessionUpdate {
				frame.Reason = u.StopReason
				continue
			}
			continue
		}
		var res PromptResult
		if err := json.Unmarshal(msg["result"], &res); err != nil {
			t.Fatalf("expected the injected prompt's result, got %v", msg)
		}
		if res.StopReason != StopEndTurn {
			t.Fatalf("injected response stopReason = %q, want end_turn", res.StopReason)
		}
		break
	}
	if frame.Reason != FrameStopInjected {
		t.Fatalf("frame stopReason = %q, want %q", frame.Reason, FrameStopInjected)
	}
	mu.Lock()
	n := calls
	mu.Unlock()
	if n != 1 {
		t.Fatalf("PromptDuringTurn calls = %d, want 1", n)
	}

	// The first turn keeps its registration: cancel must reach IT, not
	// the injection (which never registered).
	send(t, enc, -1, "session/cancel", map[string]string{"sessionId": "s"})
	var res PromptResult
	json.Unmarshal(readMsg(t, dec)["result"], &res)
	if res.StopReason != StopCancelled {
		t.Fatalf("first turn stopReason = %q, want cancelled", res.StopReason)
	}
}

// TaggedStop is the two fields these tests read back off the wire.
type TaggedStop struct{ Reason string }

// TestServer_DuplicatePrompt_DecliningInjectorStillRejects: an injector
// that says no must not leave the prompt hanging — the transport falls
// through to the between-turns rejection.
func TestServer_DuplicatePrompt_DecliningInjectorStillRejects(t *testing.T) {
	started := make(chan struct{}, 1)
	enc, dec := startServer(t, injectingBackend{fakeBackend: fakeBackend{prompt: blockingPrompt(started)}})
	send(t, enc, 74, "session/prompt", PromptParams{SessionID: "s"})
	<-started
	send(t, enc, 75, "session/prompt", PromptParams{SessionID: "s"})

	var e rpcError
	if err := json.Unmarshal(readMsg(t, dec)["error"], &e); err != nil {
		t.Fatalf("a declining injector must yield the rejection, got %v", err)
	}
	if e.Code != -32000 || !strings.Contains(e.Message, "in flight") {
		t.Fatalf("error = %d %q, want -32000 naming the in-flight turn", e.Code, e.Message)
	}
	send(t, enc, -1, "session/cancel", map[string]string{"sessionId": "s"})
	var res PromptResult
	json.Unmarshal(readMsg(t, dec)["result"], &res)
	if res.StopReason != StopCancelled {
		t.Fatalf("stopReason = %q", res.StopReason)
	}
}

// TestServer_DuplicatePrompt_DifferentSessionUnaffected: the guard is
// PER SESSION. A second prompt for a DIFFERENT session must still queue
// behind the turn gate exactly as before (that is the cross-session
// story, and it is not this card's business).
func TestServer_DuplicatePrompt_DifferentSessionUnaffected(t *testing.T) {
	started := make(chan struct{}, 1)
	var mu sync.Mutex
	var runB bool
	b := fakeBackend{prompt: func(ctx context.Context, p PromptParams, send func(SessionUpdate)) (PromptResult, error) {
		if p.SessionID == "a" {
			select {
			case started <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return PromptResult{StopReason: StopCancelled}, nil
		}
		mu.Lock()
		runB = true
		mu.Unlock()
		return PromptResult{StopReason: StopEndTurn}, nil
	}}
	enc, dec := startServer(t, b)
	send(t, enc, 76, "session/prompt", PromptParams{SessionID: "a"})
	<-started
	send(t, enc, 77, "session/prompt", PromptParams{SessionID: "b"})

	// B's turn completes normally; then A's cancel lands last.
	var res PromptResult
	json.Unmarshal(readMsg(t, dec)["result"], &res)
	if res.StopReason != StopEndTurn {
		t.Fatalf("B stopReason = %q, want end_turn (a different session must not be blocked)", res.StopReason)
	}
	mu.Lock()
	ran := runB
	mu.Unlock()
	if !ran {
		t.Fatal("backend never ran session b's prompt")
	}
	send(t, enc, -1, "session/cancel", map[string]string{"sessionId": "a"})
	var resA PromptResult
	json.Unmarshal(readMsg(t, dec)["result"], &resA)
	if resA.StopReason != StopCancelled {
		t.Fatalf("A stopReason = %q", resA.StopReason)
	}
}
