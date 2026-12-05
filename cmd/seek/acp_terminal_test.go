package main

// Terminal-channel acceptance (card c_jvz5cu): an in-process fake ACP
// client that implements all five terminal/* methods against REAL child
// processes, wired to the production pieces (`acpTerminals`, `acpUpdate`,
// bash's Runner seam). Four assertions, in the card's own words:
//
//	① the closing bash card carries a `{type:"terminal", terminalId}`
//	   block whose id is the one terminal/create returned;
//	② the exit code survives to the model-visible result string;
//	③ terminal/release arrives AFTER that update frame (an early release
//	   blanks Paseo's card, because its extractTerminalContent resolves the
//	   block against its own live terminal table);
//	④ a client that answers create with -32601 trips the circuit breaker:
//	   the command runs locally and the result is byte-identical to a
//	   local-only tool.
//
// Sandbox-only: pipes + os/exec inside the test process, no network, no
// keys. The real-binary e2e stays in acp_approval_e2e_test.go's harness
// family; this pair exercises the lane wiring directly.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/permission"
	seektools "github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/internal/tools/bash"
	"github.com/whyiyhw/seek/pkg/agent"
)

// fakeTerminalClient is the client half: it reads agent→client frames and
// answers the five terminal methods by running real local processes (the
// same contract Paseo's acp-agent.js implements on the client side).
type fakeTerminalClient struct {
	t   *testing.T
	enc *json.Encoder

	mu       sync.Mutex
	creates  int
	releases int
	// releaseBeforeUpdate records the failure the card cares about: a
	// terminal/release seen before any tool_call_update referenced the id.
	releaseBeforeUpdate bool
	// sawTerminalUpdate notes that a tool_call_update with a terminal
	// block has landed (the frame that makes the card render).
	sawTerminalUpdate bool
	// createFails makes terminal/create answer -32601 (the capability
	// advertised with no handler).
	createFails bool
	// calls records every inbound method in order.
	calls []string

	term *fakeTerm
}

type fakeTerm struct {
	tid  string
	cmd  *exec.Cmd
	out  bytes.Buffer
	done chan struct{}
	code int
	mu   sync.Mutex
}

func newFakeTerminalClient(t *testing.T, dec *json.Decoder, enc *json.Encoder, createFails bool) *fakeTerminalClient {
	t.Helper()
	c := &fakeTerminalClient{t: t, enc: enc, createFails: createFails}
	go c.loop(dec)
	return c
}

func (c *fakeTerminalClient) loop(dec *json.Decoder) {
	for {
		var m map[string]json.RawMessage
		if err := dec.Decode(&m); err != nil {
			return
		}
		c.handle(m)
	}
}

func (c *fakeTerminalClient) reply(id json.RawMessage, result any) {
	_ = c.enc.Encode(map[string]any{
		"jsonrpc": "2.0", "id": json.RawMessage(id), "result": result,
	})
}

func (c *fakeTerminalClient) replyErr(id json.RawMessage, code int, msg string) {
	_ = c.enc.Encode(map[string]any{
		"jsonrpc": "2.0", "id": json.RawMessage(id),
		"error": map[string]any{"code": code, "message": msg},
	})
}

func (c *fakeTerminalClient) handle(m map[string]json.RawMessage) {
	var method string
	if raw, ok := m["method"]; ok {
		_ = json.Unmarshal(raw, &method)
	}
	if method == "" {
		return
	}

	c.mu.Lock()
	c.calls = append(c.calls, method)
	c.mu.Unlock()

	switch method {
	case "session/update":
		// Track the tool_call_update that carries the terminal block: its
		// arrival BEFORE release is assertion ③.
		if bytes.Contains(m["params"], []byte(`"sessionUpdate":"tool_call_update"`)) &&
			bytes.Contains(m["params"], []byte(`"terminalId"`)) {
			c.mu.Lock()
			c.sawTerminalUpdate = true
			c.mu.Unlock()
		}
	case acp.MethodTerminalCreate:
		c.mu.Lock()
		fails := c.createFails
		c.creates++
		c.mu.Unlock()
		if fails {
			c.replyErr(m["id"], -32601, "method not found: terminal/create")
			return
		}
		var p acp.CreateTerminalParams
		_ = json.Unmarshal(m["params"], &p)
		term, err := startFakeTerm(p.Command, p.Args, p.Cwd)
		if err != nil {
			c.replyErr(m["id"], -32000, err.Error())
			return
		}
		c.mu.Lock()
		c.term = term
		c.mu.Unlock()
		c.reply(m["id"], map[string]any{"terminalId": term.tid})
	case acp.MethodTerminalWait:
		c.mu.Lock()
		term := c.term
		c.mu.Unlock()
		if term == nil {
			c.replyErr(m["id"], -32000, "unknown terminal")
			return
		}
		<-term.done
		c.reply(m["id"], map[string]any{"exitCode": term.code})
	case acp.MethodTerminalOutput:
		c.mu.Lock()
		term := c.term
		c.mu.Unlock()
		if term == nil {
			c.replyErr(m["id"], -32000, "unknown terminal")
			return
		}
		term.mu.Lock()
		out := term.out.String()
		done := false
		select {
		case <-term.done:
			done = true
		default:
		}
		code := term.code
		term.mu.Unlock()
		res := map[string]any{"output": out, "truncated": false}
		if done {
			res["exitStatus"] = map[string]any{"exitCode": code}
		}
		c.reply(m["id"], res)
	case acp.MethodTerminalKill:
		c.mu.Lock()
		term := c.term
		c.mu.Unlock()
		if term != nil && term.cmd.Process != nil {
			_ = term.cmd.Process.Kill()
		}
		c.reply(m["id"], map[string]any{})
	case acp.MethodTerminalRelease:
		c.mu.Lock()
		c.releases++
		if !c.sawTerminalUpdate {
			c.releaseBeforeUpdate = true
		}
		c.mu.Unlock()
		c.reply(m["id"], map[string]any{})
	}
}

func startFakeTerm(command string, args []string, cwd string) (*fakeTerm, error) {
	var cmd *exec.Cmd
	if len(args) > 0 {
		cmd = exec.Command(command, args...)
	} else {
		cmd = exec.Command(command)
	}
	if cwd != "" {
		cmd.Dir = cwd
	}
	term := &fakeTerm{tid: "term-e2e", cmd: cmd, done: make(chan struct{})}
	cmd.Stdout = &term.out
	cmd.Stderr = &term.out
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		_ = cmd.Wait()
		term.mu.Lock()
		term.code = cmd.ProcessState.ExitCode()
		term.mu.Unlock()
		close(term.done)
	}()
	return term, nil
}

// terminalHarness is the in-process pair: server + fake client + the
// production ACP pieces under test.
type terminalHarness struct {
	srv       *acp.Server
	terminals *acpTerminals
	client    *fakeTerminalClient
	policy    *permission.Policy
	enc       *json.Encoder
	dec       *json.Decoder
	dir       string
	backend   *terminalBackend
}

func newTerminalHarness(t *testing.T, createFails bool) *terminalHarness {
	t.Helper()
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	terminals := newACPTerminals()
	dir := t.TempDir()
	b := &terminalBackend{terminals: terminals, dir: dir}
	srv := acp.NewServer(c2sR, s2cW, b)
	terminals.attach(srv)
	ctx, cancel := context.WithCancel(context.Background())
	go srv.Serve(ctx)
	t.Cleanup(func() { cancel(); c2sW.Close(); s2cW.Close() })

	enc := json.NewEncoder(c2sW)
	dec := json.NewDecoder(s2cR)
	h := &terminalHarness{srv: srv, terminals: terminals, enc: enc, dec: dec, dir: dir, backend: b}
	h.client = newFakeTerminalClient(t, dec, enc, createFails)
	return h
}

// initialize drives the handshake through the server so the capability
// gate is the one production reads (`p.SupportsTerminal()`).
func (h *terminalHarness) initialize(t *testing.T, terminal bool) {
	t.Helper()
	caps := map[string]any{}
	if terminal {
		caps["terminal"] = true
	}
	if err := h.enc.Encode(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": 1, "clientCapabilities": caps},
	}); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	// The client loop consumes the response; wait for the arm side-effect
	// to be visible instead of racing the response frame.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		h.terminals.mu.Lock()
		armed := h.terminals.armed
		h.terminals.mu.Unlock()
		if armed == terminal {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("initialize did not arm the terminal lane as expected")
}

// prompt drives one simulated turn: the backend executes the bash tool
// exactly the way acpBackend.Prompt does (ctx call-id, update frame, then
// release).
func (h *terminalHarness) prompt(t *testing.T, command string, callID string) (string, *acp.SessionUpdate) {
	t.Helper()
	// Backend.Prompt is invoked via session/prompt so beginTurn's scope is
	// installed by the production call path.
	if err := h.enc.Encode(map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "session/prompt",
		"params": map[string]any{
			"sessionId": "sess-term",
			"prompt":    []map[string]string{{"type": "text", "text": command}},
		},
	}); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		h.backend.lastMu.Lock()
		done := h.backend.lastDone
		res := h.backend.lastResult
		upd := h.backend.lastUpdate
		h.backend.lastMu.Unlock()
		if done {
			return res, upd
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("prompt did not finish within 10s")
	return "", nil
}

// terminalBackend reproduces acpBackend.Prompt's bash sequence without an
// LLM: one tool call, the closing update, then the release.
type terminalBackend struct {
	terminals  *acpTerminals
	dir        string
	lastMu     sync.Mutex
	lastDone   bool
	lastResult string
	lastUpdate *acp.SessionUpdate
}

func (b *terminalBackend) Initialize(p acp.InitializeParams) acp.InitializeResult {
	b.terminals.arm(p.SupportsTerminal())
	return acp.InitializeResult{ProtocolVersion: p.ProtocolVersion, AgentCapabilities: acp.AgentCapabilities{LoadSession: true}}
}
func (b *terminalBackend) NewSession(p acp.NewSessionParams) (acp.NewSessionResult, error) {
	return acp.NewSessionResult{SessionID: "sess-term"}, nil
}
func (b *terminalBackend) LoadSession(p acp.LoadSessionParams, send func(acp.SessionUpdate)) (acp.LoadSessionResult, error) {
	return acp.LoadSessionResult{}, nil
}
func (b *terminalBackend) ListSessions(p acp.ListSessionsParams) (acp.ListSessionsResult, error) {
	return acp.ListSessionsResult{Sessions: []acp.SessionSummary{}}, nil
}
func (b *terminalBackend) SetConfigOption(p acp.SetConfigOptionParams) (acp.SetConfigOptionResult, error) {
	return acp.SetConfigOptionResult{}, nil
}

func (b *terminalBackend) Prompt(ctx context.Context, p acp.PromptParams, send func(acp.SessionUpdate)) (acp.PromptResult, error) {
	pol, err := permission.New(b.dir, permission.PrefYolo)
	if err != nil {
		return acp.PromptResult{}, err
	}
	tool := bash.New(pol).WithRunner(b.terminals.runner)

	b.terminals.beginTurn(ctx, p.SessionID)
	defer b.terminals.endTurn()
	defer b.terminals.releaseAll()

	const callID = "call-term"
	args := `{"command":"` + p.PromptText() + `"}`
	if u, ok := acpUpdate(p.SessionID, b.dir, agent.ToolExecStart{CallID: callID, Name: "bash", Args: args}, nil); ok {
		send(u)
	}
	res, terr := tool.Execute(seektools.WithCallID(ctx, callID), json.RawMessage(args))
	endEv := agent.ToolExecEnd{CallID: callID, Name: "bash", Args: args, Result: res, Err: terr}
	var update *acp.SessionUpdate
	if u, ok := acpUpdate(p.SessionID, b.dir, endEv, b.terminals.terminalIDFor); ok {
		send(u)
		update = &u
	}
	// Release AFTER the update — the production ordering, and assertion ③.
	b.terminals.releaseAfterUpdate(callID)

	b.lastMu.Lock()
	b.lastDone = true
	b.lastResult = res
	b.lastUpdate = update
	b.lastMu.Unlock()
	return acp.PromptResult{StopReason: acp.StopEndTurn}, nil
}

var elapsedRE = regexp.MustCompile(`elapsed=[^,)]+`)

func normalizeElapsed(s string) string { return elapsedRE.ReplaceAllString(s, "elapsed=<time>") }

func TestACPTerminal_CardCarriesTerminalBlock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX argv (/bin/sh -c) asserted")
	}
	h := newTerminalHarness(t, false)
	h.initialize(t, true)
	res, upd := h.prompt(t, "echo terminal-e2e", "call-term")
	if !strings.Contains(res, "terminal-e2e") || !strings.Contains(res, "(exit=0") {
		t.Fatalf("result = %q, want the command's output and exit=0", res)
	}
	if upd == nil {
		t.Fatal("no tool_call_update produced")
	}
	content, ok := upd.Update.(map[string]any)["content"].([]map[string]any)
	if !ok || len(content) == 0 {
		t.Fatalf("update has no content blocks: %v", upd.Update)
	}
	found := false
	for _, block := range content {
		if block["type"] == "terminal" && block["terminalId"] == "term-e2e" {
			found = true
		}
	}
	if !found {
		t.Fatalf("update lacks {type:terminal, terminalId:term-e2e}: %v", content)
	}

	h.client.mu.Lock()
	defer h.client.mu.Unlock()
	if h.client.creates != 1 || h.client.releases != 1 {
		t.Fatalf("create/release counts = %d/%d, want 1/1", h.client.creates, h.client.releases)
	}
	if h.client.releaseBeforeUpdate {
		t.Fatal("terminal/release arrived before the tool_call_update that carries the terminal block — the client card would be blank")
	}
}

// lastDir is the harness's policy cwd, used to build the local reference.
func (h *terminalHarness) lastDir() string { return h.dir }

// TestACPTerminal_ExitCodeReachesResult pins assertion ②: the CLIENT's
// real exit code (not the local path's) reaches the model-visible header,
// so a failing command is reported as failing rather than as exit=0.
func TestACPTerminal_ExitCodeReachesResult(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX argv asserted")
	}
	h := newTerminalHarness(t, false)
	h.initialize(t, true)
	res, _ := h.prompt(t, "exit 7", "call-term")
	if !strings.Contains(res, "(exit=7") {
		// The client reports the real code via wait_for_exit; a fallback to
		// local execution would report 7 too, so also require that the
		// terminal really ran it (the create count below).
		t.Fatalf("exit code from the client terminal never reached the result: %q", res)
	}
	h.client.mu.Lock()
	defer h.client.mu.Unlock()
	if h.client.creates != 1 {
		t.Fatalf("terminal/create count = %d, want 1 (the command must have run in the client terminal)", h.client.creates)
	}
}

// TestACPTerminal_CreateMethodNotFoundFallsBackLocal is assertion ④: a
// client that advertises `terminal` but answers -32601 must never break
// the turn, and the result must be indistinguishable from local execution.
func TestACPTerminal_CreateMethodNotFoundFallsBackLocal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX argv (/bin/sh -c) asserted")
	}
	h := newTerminalHarness(t, true)
	h.initialize(t, true)
	res, upd := h.prompt(t, "echo fallback-e2e", "call-term")

	// Local reference: the same command through a runner-less tool in the
	// same policy cwd.
	pol, err := permission.New(h.lastDir(), permission.PrefYolo)
	if err != nil {
		t.Fatal(err)
	}
	local, err := bash.New(pol).Execute(context.Background(), json.RawMessage(`{"command":"echo fallback-e2e"}`))
	if err != nil {
		t.Fatalf("local reference: %v", err)
	}
	if normalizeElapsed(res) != normalizeElapsed(local) {
		t.Fatalf("fallback result differs from local execution:\n got: %q\nwant: %q", res, local)
	}
	// No terminal block can exist (create never returned an id).
	if upd != nil {
		if content, _ := upd.Update.(map[string]any)["content"].([]map[string]any); len(content) > 0 {
			for _, block := range content {
				if block["type"] == "terminal" {
					t.Fatalf("terminal block emitted without a created terminal: %v", block)
				}
			}
		}
	}

	h.client.mu.Lock()
	defer h.client.mu.Unlock()
	if h.client.creates != 1 {
		t.Fatalf("create attempts = %d, want exactly 1 (the circuit breaker forbids per-turn retries)", h.client.creates)
	}
	if h.terminals.broken != true {
		t.Fatal("circuit breaker did not trip after -32601")
	}
}

// TestACPTerminal_UnadvertisedCapabilityStaysLocal pins the lane gate: a
// client that does not declare `terminal` never sees a terminal/create.
func TestACPTerminal_UnadvertisedCapabilityStaysLocal(t *testing.T) {
	h := newTerminalHarness(t, false)
	h.initialize(t, false)
	_, upd := h.prompt(t, "echo local-only", "call-term")
	h.client.mu.Lock()
	defer h.client.mu.Unlock()
	if h.client.creates != 0 {
		t.Fatalf("terminal/create sent to a client that did not advertise terminal: %d", h.client.creates)
	}
	// No terminal block either.
	if upd != nil {
		if content, _ := upd.Update.(map[string]any)["content"].([]map[string]any); len(content) > 0 {
			for _, block := range content {
				if block["type"] == "terminal" {
					t.Fatalf("terminal block without capability: %v", block)
				}
			}
		}
	}
}
