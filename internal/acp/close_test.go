package acp

// Card c_qi3l36 — the transport half of session/close: dispatch serves
// it (never -32601 when the backend supports it), the capability is
// advertised in the schema's object shape, an in-flight prompt rejects
// the close with the between-turns -32000, and a backend without the
// optional sibling keeps the pre-existing unknown-method answer.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// closingBackend is fakeBackend + the optional SessionCloser sibling.
type closingBackend struct {
	fakeBackend
	closeErr error
	closed   chan string
}

func (b closingBackend) Initialize(p InitializeParams) InitializeResult {
	res := b.fakeBackend.Initialize(p)
	res.AgentCapabilities.SessionCapabilities = &SessionCapabilities{
		List:  &SessionListCapabilities{},
		Close: &SessionCloseCapabilities{},
	}
	return res
}

func (b closingBackend) CloseSession(p CloseSessionParams) error {
	if b.closeErr != nil {
		return b.closeErr
	}
	if b.closed != nil {
		b.closed <- p.SessionID
	}
	return nil
}

// TestServer_Initialize_CloseCapabilityWireShape pins the advertisement:
// `close` is an OBJECT on the wire (presence = supported), never a
// boolean, and it rides beside `list` without changing its bytes.
func TestServer_Initialize_CloseCapabilityWireShape(t *testing.T) {
	enc, dec := startServer(t, closingBackend{})
	send(t, enc, 1, "initialize", InitializeParams{ProtocolVersion: 1})
	msg := readMsg(t, dec)
	var raw struct {
		AgentCapabilities struct {
			SessionCapabilities *struct {
				List  *struct{} `json:"list"`
				Close *struct{} `json:"close"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	if err := json.Unmarshal(msg["result"], &raw); err != nil {
		t.Fatal(err)
	}
	sc := raw.AgentCapabilities.SessionCapabilities
	if sc == nil || sc.Close == nil {
		t.Fatalf("sessionCapabilities.close absent from the wire: %s", msg["result"])
	}
	if sc.List == nil {
		t.Fatalf("sessionCapabilities.list regressed: %s", msg["result"])
	}
}

// TestServer_SessionClose_AnswersResult: a close request for a known
// session reaches the backend and gets the schema's empty-object result
// — the frame shape Paseo's closeLoadedSession waits for (1s timeout).
func TestServer_SessionClose_AnswersResult(t *testing.T) {
	closed := make(chan string, 1)
	enc, dec := startServer(t, closingBackend{closed: closed})
	send(t, enc, 1, "session/close", CloseSessionParams{SessionID: "sess-1"})
	msg := readMsg(t, dec)
	if msg["error"] != nil {
		t.Fatalf("close must not error: %v", msg["error"])
	}
	if string(msg["result"]) != "{}" {
		t.Fatalf("result = %s, want {} (CloseSessionResponse carries _meta only)", msg["result"])
	}
	if id := <-closed; id != "sess-1" {
		t.Fatalf("backend closed %q, want sess-1", id)
	}
}

// TestServer_SessionClose_NoCloserIsUnknownMethod: a backend that does
// not implement SessionCloser keeps the standard -32601 (the same arm
// set_mode takes) — the capability is the backend's to advertise.
func TestServer_SessionClose_NoCloserIsUnknownMethod(t *testing.T) {
	enc, dec := startServer(t, fakeBackend{})
	send(t, enc, 1, "session/close", CloseSessionParams{SessionID: "sess-1"})
	var e rpcError
	if err := json.Unmarshal(readMsg(t, dec)["error"], &e); err != nil {
		t.Fatalf("want the unknown-method answer, got %v", err)
	}
	if e.Code != -32601 {
		t.Fatalf("code = %d, want -32601", e.Code)
	}
}

// TestServer_SessionClose_RejectedWhilePromptInFlight: close is a
// between-turns method — a prompt in flight (ANY session, the machine is
// shared) answers -32000 and the backend is never called.
func TestServer_SessionClose_RejectedWhilePromptInFlight(t *testing.T) {
	started := make(chan struct{}, 1)
	closed := make(chan string, 1)
	b := closingBackend{
		fakeBackend: fakeBackend{prompt: blockingPrompt(started)},
		closed:      closed,
	}
	enc, dec := startServer(t, b)
	send(t, enc, 70, "session/prompt", PromptParams{SessionID: "s"})
	<-started
	send(t, enc, 71, "session/close", CloseSessionParams{SessionID: "s"})

	var e rpcError
	if err := json.Unmarshal(readMsg(t, dec)["error"], &e); err != nil {
		t.Fatalf("close during a turn must be refused, got %v", err)
	}
	if e.Code != -32000 {
		t.Fatalf("code = %d, want -32000 (between-turns rejection)", e.Code)
	}
	if !strings.Contains(e.Message, "in flight") {
		t.Fatalf("message = %q, want it to name the in-flight turn", e.Message)
	}
	select {
	case id := <-closed:
		t.Fatalf("backend closed %q while a prompt was running", id)
	default:
	}

	// The turn must still finish cleanly (cancelled by the client), i.e.
	// the refusal did not touch its registration.
	send(t, enc, -1, "session/cancel", map[string]string{"sessionId": "s"})
	var res PromptResult
	json.Unmarshal(readMsg(t, dec)["result"], &res)
	if res.StopReason != StopCancelled {
		t.Fatalf("turn stopReason = %q, want cancelled", res.StopReason)
	}
}

// TestServer_SessionClose_UnknownSessionIsServerError: the backend
// refusing an id is -32000 (the method IS served, that session failed),
// the same distinction session/load draws.
func TestServer_SessionClose_UnknownSessionIsServerError(t *testing.T) {
	enc, dec := startServer(t, closingBackend{closeErr: errString("unknown session \"nope\"")})
	send(t, enc, 1, "session/close", CloseSessionParams{SessionID: "nope"})
	var e rpcError
	if err := json.Unmarshal(readMsg(t, dec)["error"], &e); err != nil {
		t.Fatalf("want a JSON-RPC error, got %v", err)
	}
	if e.Code != -32000 {
		t.Fatalf("code = %d, want -32000", e.Code)
	}
	if !strings.Contains(e.Message, "unknown session") {
		t.Fatalf("message = %q, want the backend's reason", e.Message)
	}
}

// TestServer_SessionClose_BadParams: a non-object params payload is
// -32602, like every other mutating method.
func TestServer_SessionClose_BadParams(t *testing.T) {
	closed := make(chan string, 1)
	b := closingBackend{closed: closed}
	enc, dec := startServer(t, b)
	raw := json.RawMessage(`"not-an-object"`)
	m := map[string]any{"jsonrpc": "2.0", "method": "session/close", "params": raw}
	idRaw := json.RawMessage("9")
	m["id"] = &idRaw
	if err := enc.Encode(m); err != nil {
		t.Fatal(err)
	}
	var e rpcError
	if err := json.Unmarshal(readMsg(t, dec)["error"], &e); err != nil {
		t.Fatalf("want a decode error, got %v", err)
	}
	if e.Code != -32602 {
		t.Fatalf("code = %d, want -32602", e.Code)
	}
}

// TestServer_SessionCloseAfterPrompt_NotBusy: the gate is per-call, not
// sticky — once the turn's registration is gone, a close goes through.
//
// The retry is honest, not defensive padding: handlePrompt writes the
// response frame and THEN runs its deferred deregistration (the order
// that keeps a second prompt from interleaving its frames ahead of this
// response), so the client can observe the response a few instructions
// before the cancel registration disappears. A production close that
// lands in that window gets -32000 and Paseo swallows it; the retry
// pins the intended behaviour ("close works once idle") without
// pretending the window does not exist.
func TestServer_SessionCloseAfterPrompt_NotBusy(t *testing.T) {
	closed := make(chan string, 1)
	b := closingBackend{
		fakeBackend: fakeBackend{prompt: func(_ context.Context, _ PromptParams, _ func(SessionUpdate)) (PromptResult, error) {
			return PromptResult{StopReason: StopEndTurn}, nil
		}},
		closed: closed,
	}
	enc, dec := startServer(t, b)
	send(t, enc, 70, "session/prompt", PromptParams{SessionID: "s"})
	if m := readMsg(t, dec); m["error"] != nil {
		t.Fatalf("prompt failed: %v", m["error"])
	}
	var lastErr rpcError
	for attempt := 0; attempt < 20; attempt++ {
		send(t, enc, 71, "session/close", CloseSessionParams{SessionID: "s"})
		msg := readMsg(t, dec)
		if msg["error"] == nil {
			if id := <-closed; id != "s" {
				t.Fatalf("backend closed %q, want s", id)
			}
			return
		}
		if err := json.Unmarshal(msg["error"], &lastErr); err != nil {
			t.Fatalf("decode error frame: %v", err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("close never went through after the turn ended: %d/%s", lastErr.Code, lastErr.Message)
}
