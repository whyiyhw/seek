package acp

// Terminal channel wire tests (card c_jvz5cu ①): the capability gate
// (including the _meta kill switch) and the five request wrappers over a
// REAL Server + pipe-backed client. The lane wiring itself
// (acpTerminals / release ordering) is tested in cmd/seek's
// acp_terminal_test.go.

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"
)

// TestClientCapabilities_SupportsTerminal pins the gate table. Advertising
// `terminal` is the client's promise that terminal/create has a handler;
// the _meta switch is the escape hatch for a client that declares the
// schema boolean for compatibility but wants no terminals driven.
func TestClientCapabilities_SupportsTerminal(t *testing.T) {
	cases := []struct {
		name string
		json string
		want bool
	}{
		{"absent", `{}`, false},
		{"false", `{"terminal":false}`, false},
		{"true", `{"terminal":true}`, true},
		{"meta switch off", `{"terminal":true,"_meta":{"terminal_output":false}}`, false},
		{"meta switch on", `{"terminal":true,"_meta":{"terminal_output":true}}`, true},
		{"meta unrelated key", `{"terminal":true,"_meta":{"other":1}}`, true},
		{"meta non-boolean", `{"terminal":true,"_meta":{"terminal_output":"nope"}}`, true},
		{"meta switch without capability", `{"terminal":false,"_meta":{"terminal_output":true}}`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var caps ClientCapabilities
			if err := json.Unmarshal([]byte(c.json), &caps); err != nil {
				t.Fatalf("decode %s: %v", c.json, err)
			}
			if got := caps.SupportsTerminal(); got != c.want {
				t.Fatalf("SupportsTerminal() = %v, want %v (%s)", got, c.want, c.json)
			}
			p := InitializeParams{ClientCapabilities: &caps}
			if got := p.SupportsTerminal(); got != c.want {
				t.Fatalf("InitializeParams.SupportsTerminal() = %v, want %v", got, c.want)
			}
		})
	}
	// Nil-safety: a client that declares no capabilities at all.
	if (InitializeParams{}).SupportsTerminal() {
		t.Fatal("nil capabilities must answer false")
	}
}

// TestIsMethodNotFound classifies the circuit breaker's trigger: only a
// client's -32601 reply counts; a transport ending or another error code
// does not.
func TestIsMethodNotFound(t *testing.T) {
	if !IsMethodNotFound(&ClientError{Code: -32601, Message: "nope"}) {
		t.Fatal("-32601 must classify as method-not-found")
	}
	if IsMethodNotFound(&ClientError{Code: -32000, Message: "boom"}) {
		t.Fatal("-32000 must NOT classify as method-not-found")
	}
	if IsMethodNotFound(ErrCallTimeout) || IsMethodNotFound(ErrDisconnected) {
		t.Fatal("transport endings are not client method errors")
	}
	if IsMethodNotFound(nil) {
		t.Fatal("nil is not a client error")
	}
}

// fakeTermClient answers the five terminal methods over pipes, so the
// wrappers' params/result decoding is exercised against the real Call
// lane (ids, deadlines, reply routing).
type fakeTermClient struct {
	srv *Server
	enc *json.Encoder

	// methods records the inbound method names in order.
	methods chan string
	// releaseAfterUpdate is set by the harness after it observes a
	// terminal-carrying update; the wrapper-side ordering is tested in
	// cmd/seek, so here only the wire order of calls matters.
}

func startTermClient(t *testing.T, answer func(method string, params json.RawMessage) (any, bool)) (*TerminalClient, *fakeTermClient) {
	t.Helper()
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	srv := NewServer(c2sR, s2cW, fakeBackend{})
	ctx, cancel := context.WithCancel(context.Background())
	go srv.Serve(ctx)
	t.Cleanup(func() { cancel(); c2sW.Close(); s2cW.Close() })

	fc := &fakeTermClient{srv: srv, enc: json.NewEncoder(c2sW), methods: make(chan string, 32)}
	go func() {
		dec := json.NewDecoder(s2cR)
		for {
			var m map[string]json.RawMessage
			if err := dec.Decode(&m); err != nil {
				return
			}
			var method string
			_ = json.Unmarshal(m["method"], &method)
			if method == "" {
				continue // a reply to something the client sent? none here
			}
			fc.methods <- method
			res, ok := answer(method, m["params"])
			if !ok {
				_ = fc.enc.Encode(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(m["id"]),
					"error": map[string]any{"code": -32601, "message": "method not found: " + method}})
				continue
			}
			_ = fc.enc.Encode(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(m["id"]), "result": res})
		}
	}()
	return NewTerminalClient(srv), fc
}

func TestTerminalClient_FiveMethods(t *testing.T) {
	var got []string
	tc, fc := startTermClient(t, func(method string, params json.RawMessage) (any, bool) {
		got = append(got, method)
		switch method {
		case MethodTerminalCreate:
			var p CreateTerminalParams
			_ = json.Unmarshal(params, &p)
			if p.SessionID != "sess-1" || p.Command != "/bin/sh" || len(p.Args) != 2 || p.Args[0] != "-c" || p.Cwd != "/proj" {
				t.Errorf("create params = %+v", p)
			}
			if p.OutputByteLimit == nil || *p.OutputByteLimit != 16<<10 {
				t.Errorf("outputByteLimit = %v, want 16384", p.OutputByteLimit)
			}
			return map[string]any{"terminalId": "term-1"}, true
		case MethodTerminalWait:
			var p WaitForTerminalExitParams
			_ = json.Unmarshal(params, &p)
			if p.SessionID != "sess-1" || p.TerminalID != "term-1" {
				t.Errorf("wait params = %+v", p)
			}
			return map[string]any{"exitCode": 3}, true
		case MethodTerminalOutput:
			return map[string]any{"output": "line1\nline2\n", "truncated": true,
				"exitStatus": map[string]any{"exitCode": 3}}, true
		case MethodTerminalKill:
			return map[string]any{}, true
		case MethodTerminalRelease:
			return map[string]any{}, true
		}
		return nil, false
	})

	ctx := context.Background()
	limit := 16 << 10
	created, err := tc.Create(ctx, CreateTerminalParams{
		SessionID: "sess-1", Command: "/bin/sh", Args: []string{"-c", "echo hi"},
		Cwd: "/proj", OutputByteLimit: &limit,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.TerminalID != "term-1" {
		t.Fatalf("terminalId = %q", created.TerminalID)
	}

	wait, err := tc.WaitForExit(ctx, WaitForTerminalExitParams{SessionID: "sess-1", TerminalID: "term-1"}, 5*time.Second)
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
	if wait.ExitCode == nil || *wait.ExitCode != 3 {
		t.Fatalf("exitCode = %v, want 3", wait.ExitCode)
	}

	out, err := tc.Output(ctx, TerminalOutputParams{SessionID: "sess-1", TerminalID: "term-1"})
	if err != nil {
		t.Fatalf("output: %v", err)
	}
	if out.Output != "line1\nline2\n" || !out.Truncated || out.ExitStatus == nil || *out.ExitStatus.ExitCode != 3 {
		t.Fatalf("output = %+v", out)
	}

	if err := tc.Kill(ctx, KillTerminalParams{SessionID: "sess-1", TerminalID: "term-1"}); err != nil {
		t.Fatalf("kill: %v", err)
	}
	if err := tc.Release(ctx, ReleaseTerminalParams{SessionID: "sess-1", TerminalID: "term-1"}); err != nil {
		t.Fatalf("release: %v", err)
	}

	want := []string{MethodTerminalCreate, MethodTerminalWait, MethodTerminalOutput, MethodTerminalKill, MethodTerminalRelease}
	if len(got) != len(want) {
		t.Fatalf("methods seen = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("methods seen = %v, want %v", got, want)
		}
	}
	// The methods channel saw the same five (it is the client-side
	// observer; the slices above are the answering side's view).
	for range want {
		<-fc.methods
	}
}

// TestTerminalClient_CreateErrorIsMethodNotFound pins the classification
// the circuit breaker depends on: a -32601 reply surfaces as a
// *ClientError that IsMethodNotFound recognises (not a generic string).
func TestTerminalClient_CreateErrorIsMethodNotFound(t *testing.T) {
	tc, _ := startTermClient(t, func(method string, params json.RawMessage) (any, bool) {
		return nil, false // every method is -32601
	})
	_, err := tc.Create(context.Background(), CreateTerminalParams{SessionID: "s", Command: "sh"})
	if err == nil {
		t.Fatal("expected an error from a -32601 client")
	}
	if !IsMethodNotFound(err) {
		t.Fatalf("err = %v, want IsMethodNotFound", err)
	}
}

// TestTerminalClient_EmptyTerminalIDRejected: a create reply without an id
// is an error — every later call keys on it.
func TestTerminalClient_EmptyTerminalIDRejected(t *testing.T) {
	if _, err := ParseCreateTerminalResult([]byte(`{}`)); err == nil {
		t.Fatal("empty terminalId must be rejected")
	}
	if _, err := ParseCreateTerminalResult([]byte(`not json`)); err == nil {
		t.Fatal("malformed body must be rejected")
	}
}

// TestTerminalClient_NilServerIsDisconnected: a lane that was never
// attached must not panic — it answers the transport's disconnected error.
func TestTerminalClient_NilServerIsDisconnected(t *testing.T) {
	tc := NewTerminalClient(nil)
	if _, err := tc.Create(context.Background(), CreateTerminalParams{SessionID: "s", Command: "sh"}); err != ErrDisconnected {
		t.Fatalf("err = %v, want ErrDisconnected", err)
	}
}
