package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/childenv"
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
	kills    int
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
	// replies counts agent→client responses (frames with no method) the
	// client's loop swallowed — initializeArmed's handshake probe.
	replies int
	// lastCreate is the most recent terminal/create request — what the
	// agent asked this client to spawn.
	lastCreate acp.CreateTerminalParams
	// clientEnv is what this client ADDS to its terminals on top of its
	// own process environment: variables that exist only on the client
	// side (paseo's launch-env overlay, a per-provider env block).
	clientEnv []string
	// onWait, when set, runs when wait_for_exit arrives — the moment the
	// command is running in the client's terminal.
	onWait      func()
	holdTail    int
	growOnRead  bool
	deltaReads  bool
	outputReads int

	term *fakeTerm
}

type fakeTerm struct {
	tid     string
	cmd     *exec.Cmd
	out     bytes.Buffer  // guarded by mu
	done    chan struct{} // closed once the PROCESS exited
	drained chan struct{} // closed once its output pipe reached EOF
	mu      sync.Mutex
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
		// A response to a request the server answered — not ours to act
		// on, but counted (see replies).
		c.mu.Lock()
		c.replies++
		c.mu.Unlock()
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
		term, err := startFakeTerm("term-e2e", p.Command, p.Args, p.Cwd, c.clientEnv)
		if err != nil {
			c.replyErr(m["id"], -32000, err.Error())
			return
		}
		c.mu.Lock()
		c.term = term
		c.lastCreate = p
		c.mu.Unlock()
		c.reply(m["id"], map[string]any{"terminalId": term.tid})
	case acp.MethodTerminalWait:
		c.mu.Lock()
		term := c.term
		onWait := c.onWait
		c.mu.Unlock()
		if term == nil {
			c.replyErr(m["id"], -32000, "unknown terminal")
			return
		}
		if onWait != nil {
			onWait()
		}
		// Answered from a goroutine, like a real client's async handler:
		// the agent gives up on this request at its deadline and sends
		// terminal/kill WHILE it is pending, so the read loop must stay
		// free to receive that (a loop blocked here never sees the kill).
		id := m["id"]
		go func() {
			<-term.done
			c.reply(id, term.status())
		}()
	case acp.MethodTerminalOutput:
		c.mu.Lock()
		term := c.term
		c.mu.Unlock()
		if term == nil {
			c.replyErr(m["id"], -32000, "unknown terminal")
			return
		}
		done := false
		select {
		case <-term.done:
			done = true
		default:
		}
		res := map[string]any{"output": term.output(), "truncated": false}
		if done {
			c.mu.Lock()
			c.outputReads++
			short, grow, delta := c.holdTail >= c.outputReads, c.growOnRead, c.deltaReads
			c.mu.Unlock()
			out := term.outputAfterExit()
			if short {
				out = dropLastLine(out)
			}
			if grow {
				out += strings.Repeat("still running\n", c.outputReads)
			}
			if delta && c.outputReads > 1 {
				out = ""
			}
			res["output"] = out
			res["exitStatus"] = term.status()
		}
		c.reply(m["id"], res)
	case acp.MethodTerminalKill:
		c.mu.Lock()
		c.kills++
		term := c.term
		c.mu.Unlock()
		if term != nil {
			if term.cmd.Process != nil {
				_ = term.cmd.Process.Kill()
			}
			// Like paseo's terminateProcess: kill answers once the
			// process is really gone, so the output pull that follows
			// sees the final exit status.
			select {
			case <-term.done:
			case <-time.After(5 * time.Second):
			}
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

// startFakeTerm spawns the argv the agent asked for the way a real client
// does: from the CLIENT'S OWN environment (this process's), plus whatever the
// client adds for its terminals — never from anything the agent sent.
func startFakeTerm(tid, command string, args []string, cwd string, clientEnv []string) (*fakeTerm, error) {
	cmd := exec.Command(command, args...)
	if cwd != "" {
		cmd.Dir = cwd
	}
	cmd.Env = append(os.Environ(), clientEnv...)
	term := &fakeTerm{tid: tid, cmd: cmd, done: make(chan struct{}), drained: make(chan struct{})}
	// stdout and stderr share ONE pipe handed to the child as a file
	// descriptor, and stdin is closed — paseo's `stdio: ["ignore", "pipe",
	// "pipe"]`. Deliberately not os/exec's copy goroutine: with one,
	// cmd.Wait cannot return until every holder of the pipe's write end is
	// gone — including a grandchild the kill never reached — and the
	// client would go on reporting a killed process as running.
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout, cmd.Stderr, cmd.Stdin = w, w, nil
	if err := cmd.Start(); err != nil {
		r.Close()
		w.Close()
		return nil, err
	}
	w.Close() // the parent's copy — the child holds its own
	go func() {
		defer r.Close()
		_, _ = io.Copy(lockedWriter{term}, r)
		close(term.drained)
	}()
	go func() {
		_ = cmd.Wait()
		// The PROCESS exited; `done` says so independent of whether its
		// output pipe has drained (a surviving grandchild may still hold
		// it open).
		close(term.done)
	}()
	return term, nil
}

// status is the wire shape of this terminal's exit — an exit code, or for
// a process killed by a signal a null code plus the signal, which is what
// paseo reports (`child.once("exit", (code, signal))`). Only after done.
func (t *fakeTerm) status() map[string]any {
	if code := t.cmd.ProcessState.ExitCode(); code >= 0 {
		return map[string]any{"exitCode": code}
	}
	return map[string]any{"exitCode": nil, "signal": "SIGKILL"}
}

// output is what the terminal has produced so far.
func (t *fakeTerm) output() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.out.String()
}

// A grandchild can hold the pipe open for good; the agent gives up on output at 5s.
const drainGrace = time.Second

// `done` says the process is gone, not that its output was read: answering
// with the buffer as it stands can cut off the tail.
func (t *fakeTerm) outputAfterExit() string {
	return t.outputAfterExitWithin(drainGrace)
}

func (t *fakeTerm) outputAfterExitWithin(grace time.Duration) string {
	select {
	case <-t.drained:
	case <-time.After(grace):
	}
	return t.output()
}

// lockedWriter funnels the pipe reader's writes into the terminal's buffer.
type lockedWriter struct{ term *fakeTerm }

func (w lockedWriter) Write(p []byte) (int, error) {
	w.term.mu.Lock()
	defer w.term.mu.Unlock()
	return w.term.out.Write(p)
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

	enc := json.NewEncoder(c2sW)
	dec := json.NewDecoder(s2cR)
	h := &terminalHarness{srv: srv, terminals: terminals, enc: enc, dec: dec, dir: dir, backend: b}
	h.client = newFakeTerminalClient(t, dec, enc, createFails)
	t.Cleanup(func() {
		cancel()
		c2sW.Close()
		s2cW.Close()
		// A terminal a failing test left running must not outlive it.
		if term := h.client.currentTerm(); term != nil && term.cmd.Process != nil {
			select {
			case <-term.done:
			default:
				_ = term.cmd.Process.Kill()
			}
		}
	})
	return h
}

// initialize drives the handshake through the server so the capability
// gate is the one production reads (`p.SupportsTerminal()`).
func (h *terminalHarness) initialize(t *testing.T, terminal bool) {
	t.Helper()
	h.initializeArmed(t, terminal, terminal)
}

// initializeArmed is initialize for the cases where advertising is not
// enough: wantArmed is the lane state the test expects once the handshake
// landed (false when the platform cannot honour the environment contract).
func (h *terminalHarness) initializeArmed(t *testing.T, terminal, wantArmed bool) {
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
	// The read loop answers initialize only after the backend's Initialize
	// ran (arm happens inside it), so the reply being out means the lane's
	// state is final. The fake client swallows replies, hence the count.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		h.client.mu.Lock()
		replies := h.client.replies
		h.client.mu.Unlock()
		if replies > 0 {
			h.terminals.mu.Lock()
			armed := h.terminals.armed
			h.terminals.mu.Unlock()
			if armed != wantArmed {
				t.Fatalf("terminal lane armed=%t after initialize, want %t", armed, wantArmed)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("initialize was not answered within 5s")
}

// cancelTurn interrupts the running turn the way a client does (Esc in
// the UI): a session/cancel notification, no reply.
func (h *terminalHarness) cancelTurn(t *testing.T) {
	t.Helper()
	if err := h.enc.Encode(map[string]any{
		"jsonrpc": "2.0", "method": "session/cancel",
		"params": map[string]any{"sessionId": "sess-term"},
	}); err != nil {
		t.Fatalf("session/cancel: %v", err)
	}
}

// prompt drives one simulated turn: the backend executes the bash tool
// exactly the way acpBackend.Prompt does (ctx call-id, update frame, then
// release).
func (h *terminalHarness) prompt(t *testing.T, command string, callID string) (string, *acp.SessionUpdate) {
	t.Helper()
	return h.awaitPrompt(t, h.startPrompt(t, command))
}

// startPrompt sends the turn on its way and returns the channel that
// yields its outcome — for the tests that must act mid-turn (cancel).
func (h *terminalHarness) startPrompt(t *testing.T, command string) <-chan promptOutcome {
	t.Helper()
	h.backend.lastMu.Lock()
	h.backend.lastDone, h.backend.lastResult, h.backend.lastUpdate = false, "", nil
	h.backend.lastMu.Unlock()
	if err := h.enc.Encode(map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "session/prompt",
		"params": map[string]any{
			"sessionId": "sess-term",
			"prompt":    []map[string]string{{"type": "text", "text": command}},
		},
	}); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	ch := make(chan promptOutcome, 1)
	go func() { ch <- h.await() }()
	return ch
}

type promptOutcome struct {
	res    string
	update *acp.SessionUpdate
}

func (h *terminalHarness) awaitPrompt(t *testing.T, ch <-chan promptOutcome) (string, *acp.SessionUpdate) {
	t.Helper()
	select {
	case o := <-ch:
		return o.res, o.update
	case <-time.After(30 * time.Second):
		t.Fatal("prompt did not finish within 30s")
		return "", nil
	}
}

// await polls the backend until the current turn has produced its result.
func (h *terminalHarness) await() promptOutcome {
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		h.backend.lastMu.Lock()
		done := h.backend.lastDone
		res := h.backend.lastResult
		upd := h.backend.lastUpdate
		h.backend.lastMu.Unlock()
		if done {
			return promptOutcome{res: res, update: upd}
		}
		time.Sleep(5 * time.Millisecond)
	}
	return promptOutcome{}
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
	// passthrough is the tool's bash_env_passthrough list (config in
	// production) — the variables the scrub is told to keep.
	passthrough []string
	// timeoutMS, when positive, rides the bash call as timeout_ms.
	timeoutMS int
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
	tool := bash.New(pol).WithEnvPassthrough(b.passthrough).WithRunner(b.terminals.runner)

	b.terminals.beginTurn(ctx, p.SessionID)
	defer b.terminals.endTurn()
	defer b.terminals.releaseAll()

	const callID = "call-term"
	b.lastMu.Lock()
	timeoutMS := b.timeoutMS
	b.lastMu.Unlock()
	argsMap := map[string]any{"command": p.PromptText()}
	if timeoutMS > 0 {
		argsMap["timeout_ms"] = timeoutMS
	}
	argsJSON, _ := json.Marshal(argsMap)
	args := string(argsJSON)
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

// In the in-process pair that is simultaneously the agent's environment (what
// the local path scrubs) and the client's (what a real client's terminal
// inherits) — exactly the relationship `seek acp` has with the process that
// spawned it.
func plantedEnv(t *testing.T, name, value string) {
	t.Helper()
	t.Setenv(name, value)
}

// setClientEnv models a variable that exists ONLY on the client side: it
// is added to every terminal this client spawns and never appears in the
// agent's environment, so no name-based scrub could know to drop it.
func (c *fakeTerminalClient) setClientEnv(kv ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clientEnv = append(c.clientEnv, kv...)
}

// setOnWait arranges for fn to run when wait_for_exit arrives — the
// earliest moment the command is known to be running in the terminal.
func (c *fakeTerminalClient) setOnWait(fn func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onWait = fn
}

// setOnReads shapes the post-exit output replies: the first holdTail one
// line short; with grow each one longer; with delta all after the first empty.
func (c *fakeTerminalClient) setOnReads(holdTail int, grow, delta bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.holdTail, c.growOnRead, c.deltaReads = holdTail, grow, delta
}

// postExitReads is how many output replies this client sent after the exit.
func (c *fakeTerminalClient) postExitReads() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.outputReads
}

// dropLastLine removes the last complete line of s.
func dropLastLine(s string) string {
	s = strings.TrimSuffix(s, "\n")
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		return s[:i+1]
	}
	return ""
}

// methodCalls is the ordered list of terminal methods this client saw.
func (c *fakeTerminalClient) methodCalls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, m := range c.calls {
		if strings.HasPrefix(m, "terminal/") {
			out = append(out, strings.TrimPrefix(m, "terminal/"))
		}
	}
	return out
}

func (c *fakeTerminalClient) counts() (creates, kills, releases int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.creates, c.kills, c.releases
}

// currentTerm returns the terminal this client last created.
func (c *fakeTerminalClient) currentTerm() *fakeTerm {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.term
}

// outputOf strips the result header (`$ cmd` and the `(exit=… )` line)
// and returns the command's own output.
func outputOf(t *testing.T, res string) string {
	t.Helper()
	_, out, ok := strings.Cut(res, ")\n")
	if !ok {
		t.Fatalf("result has no header line to strip: %q", res)
	}
	return out
}

// localResult runs the same bash call through a runner-less tool in the
// harness's policy cwd — the reference every fallback is compared to.
func (h *terminalHarness) localResult(t *testing.T, command string, passthrough []string) string {
	t.Helper()
	pol, err := permission.New(h.dir, permission.PrefYolo)
	if err != nil {
		t.Fatal(err)
	}
	res, err := bash.New(pol).WithEnvPassthrough(passthrough).Execute(context.Background(), json.RawMessage(`{"command":`+strconv.Quote(command)+`}`))
	if err != nil {
		t.Fatalf("local reference: %v", err)
	}
	return res
}

func TestACPTerminal_CreateRebuildsTheScrubbedEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX argv asserted")
	}
	plantedEnv(t, "DEEPSEEK_API_KEY", "sk-test-do-not-leak")
	plantedEnv(t, "GH_TOKEN", "ghp_passthrough_visible")
	const cmd = `echo "it's \$HOME"`
	h := newTerminalHarness(t, false)
	h.backend.passthrough = []string{"GH_TOKEN"}
	h.initialize(t, true)
	h.prompt(t, cmd, "call-term")

	envPath := terminalEnvPath(runtime.GOOS)
	if envPath == "" {
		t.Fatal("this platform has no usable `env`, so the lane cannot be under test here")
	}
	wantEnv := childenv.Sanitized("GH_TOKEN")
	h.client.mu.Lock()
	got := h.client.lastCreate
	h.client.mu.Unlock()

	if got.Command != envPath {
		t.Fatalf("terminal/create command = %q, want the absolute env path %q", got.Command, envPath)
	}
	// `-i` (empty start) and `--` (no entry read as a flag) lead; the
	// model's command is the LAST element, untouched.
	if len(got.Args) < 6 || got.Args[0] != "-i" || got.Args[1] != "--" {
		t.Fatalf("terminal/create args must lead with -i --: %q", got.Args)
	}
	n := len(got.Args)
	if got.Args[n-3] != "/bin/sh" || got.Args[n-2] != "-c" || got.Args[n-1] != cmd {
		t.Fatalf("terminal/create must end with /bin/sh -c <verbatim command>: %q", got.Args[n-3:])
	}
	gotEnv := got.Args[2 : n-3]
	if !reflect.DeepEqual(wantEnv, gotEnv) {
		t.Fatalf("environment handed to the client terminal differs from the local path's childEnv\n want: %q\n  got: %q", wantEnv, gotEnv)
	}
	if got.Cwd != h.dir {
		t.Fatalf("terminal/create cwd = %q, want the policy cwd %q", got.Cwd, h.dir)
	}
}

func TestACPTerminal_DelegatedCommandCannotSeeCredentials(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX argv asserted")
	}
	const passthrough = "ghp_passthrough_visible"
	// In the environment the client spawns terminals from. The first three
	// are credential-shaped names the scrub drops; SEEK_HOME is seek's own
	// namespace, withheld for the same reason.
	plantedEnv(t, "DEEPSEEK_API_KEY", "sk-test-do-not-leak")
	plantedEnv(t, "GITHUB_TOKEN", "ghp_test_do_not-leak")
	plantedEnv(t, "SEEK_HOME", "/tmp/seek-home-must-vanish")
	plantedEnv(t, "GH_TOKEN", passthrough)
	h := newTerminalHarness(t, false)
	h.backend.passthrough = []string{"GH_TOKEN"}
	// A credential that exists only on the client's side: seek cannot
	// scrub by name what it has never seen, so this one proves the
	// environment is REBUILT rather than filtered.
	h.client.setClientEnv("PASEO_CLIENT_SECRET=sk-client-only-do-not-leak")
	h.initialize(t, true)

	// ① Scrubbed variables are invisible to the model's command.
	scrubbed := []string{"DEEPSEEK_API_KEY", "GITHUB_TOKEN", "SEEK_HOME", "PASEO_CLIENT_SECRET"}
	for _, name := range scrubbed {
		res, _ := h.prompt(t, "printenv "+name, "call-term")
		if !strings.HasPrefix(res, "$ printenv "+name+"\n(exit=1,") {
			t.Fatalf("%s must be unset in a client terminal (printenv exits 1), got %q", name, res)
		}
	}
	if creates, _, _ := h.client.counts(); creates != len(scrubbed) {
		t.Fatalf("terminal/create count = %d, want %d — every probe must have run in the CLIENT terminal, or the probes prove nothing", creates, len(scrubbed))
	}

	// ② The passthrough list is honoured exactly like local execution.
	res, _ := h.prompt(t, "printenv GH_TOKEN", "call-term")
	if !strings.Contains(res, "(exit=0,") || !strings.Contains(outputOf(t, res), passthrough) {
		t.Fatalf("bash_env_passthrough variable must stay visible in a client terminal, got %q", res)
	}

	// ③ The whole environment, not just the names we thought of.
	const probe = "env | LC_ALL=C sort"
	delegated, _ := h.prompt(t, probe, "call-term")
	local := h.localResult(t, probe, h.backend.passthrough)
	if creates, _, _ := h.client.counts(); creates != len(scrubbed)+2 {
		t.Fatalf("terminal/create count = %d, want %d (the env probe must have been delegated)", creates, len(scrubbed)+2)
	}
	if got, want := outputOf(t, delegated), outputOf(t, local); got != want {
		t.Fatalf("environment seen by a client-terminal command differs from local execution\n want (local):  %q\n  got (client): %q", want, got)
	}
}

func TestACPTerminal_PlatformWithoutEnvRunsLocally(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX argv asserted")
	}
	plantedEnv(t, "DEEPSEEK_API_KEY", "sk-local-must-not-leak")
	h := newTerminalHarness(t, false)
	h.terminals.resolveEnvPath = func() string { return "" }
	// The client DID advertise the capability; the lane must still decline.
	h.initializeArmed(t, true, false)
	const probe = "printenv DEEPSEEK_API_KEY"
	res, upd := h.prompt(t, probe, "call-term")

	if normalizeElapsed(res) != normalizeElapsed(h.localResult(t, probe, nil)) {
		t.Fatalf("fallback result differs from local execution: %q", res)
	}
	if strings.Contains(res, "must-not-leak") {
		t.Fatalf("local fallback leaked the planted credential: %q", res)
	}
	if calls := h.client.methodCalls(); len(calls) != 0 {
		t.Fatalf("a platform that cannot honour the environment contract must not touch the terminal channel, got %v", calls)
	}
	if upd != nil {
		u := upd.Update.(map[string]any)
		if _, has := u["_meta"]; has {
			t.Fatalf("_meta emitted without a terminal: %v", u["_meta"])
		}
	}
	// Not a fault: an unavailable platform feature must not trip the
	// breaker that exists for a misbehaving client.
	if h.terminals.broken {
		t.Fatal("a missing `env` binary is a platform limit, not a client failure — the breaker must stay intact")
	}
}

func TestACPTerminal_UpdateCarriesMeta(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX argv asserted")
	}
	h := newTerminalHarness(t, false)
	h.initialize(t, true)
	// Quotes, backticks and backslashes: the command rides JSON and must
	// come back byte-identical.
	const cmd = "echo \"quo'te `and` \\\\ backslash\""
	_, upd := h.prompt(t, cmd, "call-term")
	if upd == nil {
		t.Fatal("no tool_call_update produced")
	}
	wantMeta := map[string]any{"seek": map[string]any{"terminal": map[string]any{
		"terminalId": "term-e2e",
		"command":    cmd,
		"cwd":        h.dir,
	}}}
	if got := upd.Update.(map[string]any)["_meta"]; !reflect.DeepEqual(wantMeta, got) {
		t.Fatalf("tool_call_update _meta\n want: %#v\n  got: %#v", wantMeta, got)
	}

	// The mapping itself, without a transport: `_meta` appears with the
	// terminal block and only then.
	const args = `{"command":"echo x","timeout_ms":1000}`
	end := agent.ToolExecEnd{CallID: "c1", Name: "bash", Args: args, Result: "$ echo x\n(exit=0, elapsed=1ms)\nx\n"}
	termOf := func(string) string { return "term-1" }
	withTerminal, ok := acpUpdate("s", "/proj", end, termOf)
	if !ok {
		t.Fatal("ToolExecEnd must map to an update")
	}
	wantMeta = map[string]any{"seek": map[string]any{"terminal": map[string]any{
		"terminalId": "term-1", "command": "echo x", "cwd": "/proj",
	}}}
	if got := withTerminal.Update.(map[string]any)["_meta"]; !reflect.DeepEqual(wantMeta, got) {
		t.Fatalf("acpUpdate _meta\n want: %#v\n  got: %#v", wantMeta, got)
	}
	// Unparsable args: no command key, never a failed frame.
	odd, ok := acpUpdate("s", "/proj", agent.ToolExecEnd{CallID: "c1", Name: "bash", Args: "{not json", Result: "r"}, termOf)
	if !ok {
		t.Fatal("ToolExecEnd with unparsable args must still map to an update")
	}
	wantMeta = map[string]any{"seek": map[string]any{"terminal": map[string]any{
		"terminalId": "term-1", "cwd": "/proj",
	}}}
	if got := odd.Update.(map[string]any)["_meta"]; !reflect.DeepEqual(wantMeta, got) {
		t.Fatalf("acpUpdate _meta with unparsable args\n want: %#v\n  got: %#v", wantMeta, got)
	}
	for name, termID := range map[string]func(string) string{
		"no terminal lane": nil,
		"unknown call id":  func(string) string { return "" },
	} {
		got, _ := acpUpdate("s", "/proj", end, termID)
		u := got.Update.(map[string]any)
		if _, has := u["_meta"]; has {
			t.Fatalf("%s: tool_call_update must not carry _meta, got %v", name, u["_meta"])
		}
		if _, has := u["content"]; has {
			t.Fatalf("%s: tool_call_update must not carry content without a terminal", name)
		}
	}
	// Other event kinds are untouched by the terminal lookup.
	start, _ := acpUpdate("s", "/proj", agent.ToolExecStart{CallID: "c1", Name: "bash", Args: args}, termOf)
	if _, has := start.Update.(map[string]any)["_meta"]; has {
		t.Fatalf("tool_call must not carry _meta: %v", start.Update)
	}
}

func TestACPTerminal_TimeoutKillsClientTerminal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX argv asserted")
	}
	h := newTerminalHarness(t, false)
	h.initialize(t, true)
	// The wait budget is the command's timeout, never under one second —
	// short enough that a hang is obvious, long enough to outrun the spawn.
	h.backend.timeoutMS = 200
	begin := time.Now()
	res, upd := h.prompt(t, "sleep 10", "call-term")
	if elapsed := time.Since(begin); elapsed > 8*time.Second {
		t.Fatalf("a timed-out command must be killed promptly, the turn took %s", elapsed)
	}
	if !strings.Contains(res, ", TIMED OUT") || !strings.Contains(res, "(exit=-1,") {
		t.Fatalf("timeout result must read like the local path's (exit=-1, … TIMED OUT), got %q", res)
	}
	h.assertKilledAndReleasedAfterUpdate(t, upd)
	h.assertTerminalDead(t)
}

func TestACPTerminal_CancelKillsClientTerminal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX argv asserted")
	}
	h := newTerminalHarness(t, false)
	h.initialize(t, true)
	running := make(chan struct{})
	h.client.setOnWait(func() { close(running) })
	outcome := h.startPrompt(t, "sleep 30")
	select {
	case <-running:
	case <-time.After(10 * time.Second):
		t.Fatal("the command never reached the client's terminal")
	}
	h.cancelTurn(t)

	begin := time.Now()
	cancelled, cancelledUpdate := h.awaitPrompt(t, outcome)
	if elapsed := time.Since(begin); elapsed > 8*time.Second {
		t.Fatalf("a cancelled turn must not wait out the command (it slept 30s), it took %s", elapsed)
	}
	if !strings.Contains(cancelled, "(exit=-1,") {
		t.Fatalf("a cancelled command has no exit code, got %q", cancelled)
	}
	if strings.Contains(cancelled, "TIMED OUT") {
		t.Fatalf("a cancelled turn is not a timeout — the header must not say TIMED OUT: %q", cancelled)
	}
	h.assertKilledAndReleasedAfterUpdate(t, cancelledUpdate)
	h.assertTerminalDead(t)
}

// assertKilledAndReleasedAfterUpdate checks the method order the kill
// paths must produce: exactly one kill, and the release after — never
// before — the tool_call_update that carries the terminal block.
func (h *terminalHarness) assertKilledAndReleasedAfterUpdate(t *testing.T, upd *acp.SessionUpdate) {
	t.Helper()
	want := []string{"create", "wait_for_exit", "kill", "output", "release"}
	if calls := h.client.methodCalls(); !reflect.DeepEqual(want, calls) {
		t.Fatalf("terminal method order\n want: %v\n  got: %v", want, calls)
	}
	if _, kills, releases := h.client.counts(); kills != 1 || releases != 1 {
		t.Fatalf("terminal kill/release counts = %d/%d, want 1/1", kills, releases)
	}
	h.client.mu.Lock()
	before := h.client.releaseBeforeUpdate
	h.client.mu.Unlock()
	if before {
		t.Fatal("terminal/release arrived before the terminal-carrying tool_call_update — the client's card would be blank")
	}
	if upd == nil {
		t.Fatal("no closing tool_call_update was produced")
	}
	u := upd.Update.(map[string]any)
	blocks, _ := u["content"].([]map[string]any)
	if len(blocks) != 1 || blocks[0]["type"] != "terminal" || blocks[0]["terminalId"] != "term-e2e" {
		t.Fatalf("closing update must carry the terminal block, got %v", u["content"])
	}
}

// assertTerminalDead waits for the client-side process to have exited.
func (h *terminalHarness) assertTerminalDead(t *testing.T) {
	t.Helper()
	term := h.client.currentTerm()
	if term == nil {
		t.Fatal("no terminal was ever created")
	}
	select {
	case <-term.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the client's terminal process is still running after terminal/kill")
	}
}

// Must not answer before the last line arrives, and must give up when the
// pipe never closes.
func TestFakeTerm_OutputAfterExitWaitsForDrain(t *testing.T) {
	t.Run("waits for the last write", func(t *testing.T) {
		term := &fakeTerm{done: make(chan struct{}), drained: make(chan struct{})}
		close(term.done)
		go func() {
			time.Sleep(30 * time.Millisecond)
			term.mu.Lock()
			term.out.WriteString("GH_TOKEN=[last line]\n")
			term.mu.Unlock()
			close(term.drained)
		}()
		begin := time.Now()
		if got := term.outputAfterExitWithin(time.Second); got != "GH_TOKEN=[last line]\n" {
			t.Fatalf("outputAfterExit = %q, want the drained output", got)
		}
		if time.Since(begin) < 30*time.Millisecond {
			t.Fatal("it answered before the pipe drained")
		}
	})

	t.Run("gives up on a pipe that never closes", func(t *testing.T) {
		term := &fakeTerm{done: make(chan struct{}), drained: make(chan struct{})}
		close(term.done)
		term.out.WriteString("partial")
		begin := time.Now()
		if got := term.outputAfterExitWithin(80 * time.Millisecond); got != "partial" {
			t.Fatalf("outputAfterExit = %q, want what the terminal has", got)
		}
		if waited := time.Since(begin); waited < 80*time.Millisecond || waited > 2*time.Second {
			t.Fatalf("waited %s, want about the grace period", waited)
		}
	})
}

// The first read after a normal exit can be a line short. The marker is
// split in the command on purpose: the result also quotes the command.
func TestACPTerminal_OutputSettlesAfterExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the lane never delegates on windows")
	}
	const command = "printf 'settled-%s\\n' tail-marker"

	t.Run("a late last line still reaches the result", func(t *testing.T) {
		h := newTerminalHarness(t, false)
		h.initialize(t, true)
		h.client.setOnReads(1, false, false)
		res, _ := h.prompt(t, command, "call-term")
		if !strings.Contains(res, "settled-tail-marker") {
			t.Fatalf("the command's last line never reached the result: %q", res)
		}
	})

	// The control: settling is what carries the line, not an accident of
	// timing.
	t.Run("without settling the line is lost", func(t *testing.T) {
		h := newTerminalHarness(t, false)
		h.initialize(t, true)
		h.terminals.mu.Lock()
		h.terminals.settleBudget = 0
		h.terminals.mu.Unlock()
		h.client.setOnReads(1, false, false)
		res, _ := h.prompt(t, command, "call-term")
		if strings.Contains(res, "settled-tail-marker") {
			t.Fatalf("the control meant to lose the tail, got %q", res)
		}
	})
}

// A client answering in deltas makes every re-read shorter than the first;
// settling must keep the fullest read.
func TestACPTerminal_OutputSettlingKeepsTheFullestRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the lane never delegates on windows")
	}
	h := newTerminalHarness(t, false)
	h.initialize(t, true)
	h.client.setOnReads(0, false, true)
	res, _ := h.prompt(t, "printf 'fullest-%s\\n' read-marker", "call-term")
	if !strings.Contains(res, "fullest-read-marker") {
		t.Fatalf("settling traded the first, fullest read for a shorter one: %q", res)
	}
	if reads := h.client.postExitReads(); reads < 2 {
		t.Fatalf("post-exit output reads = %d, want at least one re-read", reads)
	}
}

// Output that never stops growing — a grandchild the exit left behind —
// must not hold the turn past the settle budget.
func TestACPTerminal_OutputSettlingIsBounded(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the lane never delegates on windows")
	}
	h := newTerminalHarness(t, false)
	h.initialize(t, true)
	h.terminals.mu.Lock()
	h.terminals.settleDelay, h.terminals.settleBudget = 5*time.Millisecond, 60*time.Millisecond
	h.terminals.mu.Unlock()
	h.client.setOnReads(0, true, false)
	begin := time.Now()
	h.prompt(t, "echo keeps-growing", "call-term")
	if elapsed := time.Since(begin); elapsed > 3*time.Second {
		t.Fatalf("a terminal that never settles held the turn for %s; the budget is 60ms", elapsed)
	}
	if reads := h.client.postExitReads(); reads < 3 {
		t.Fatalf("post-exit output reads = %d, want the agent to have re-read until its budget ran out", reads)
	}
}

// A turn cancelled while the output is still settling must answer at once
// with what was read, not sit out the budget.
func TestACPTerminal_OutputSettlingStopsOnCancel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the lane never delegates on windows")
	}
	h := newTerminalHarness(t, false)
	h.initialize(t, true)
	h.terminals.mu.Lock()
	h.terminals.settleDelay, h.terminals.settleBudget = 10*time.Millisecond, 5*time.Second
	h.terminals.mu.Unlock()
	h.client.setOnReads(0, true, false) // never settles
	ch := h.startPrompt(t, "echo cancel-while-settling")

	// The first re-read answered: the agent is inside the settle loop.
	deadline := time.Now().Add(10 * time.Second)
	for h.client.postExitReads() < 2 {
		if time.Now().After(deadline) {
			t.Fatal("settling never began")
		}
		time.Sleep(2 * time.Millisecond)
	}
	select {
	case <-ch:
		t.Fatal("the turn finished before the cancel, so nothing was left to interrupt")
	default:
	}
	h.cancelTurn(t)
	begin := time.Now()
	h.awaitPrompt(t, ch)
	if elapsed := time.Since(begin); elapsed > 2*time.Second {
		t.Fatalf("a cancel mid-settle took %s; the budget is 5s and nothing may wait it out", elapsed)
	}
}

func TestTerminalEnvPath(t *testing.T) {
	if got := terminalEnvPath("windows"); got != "" {
		t.Fatalf("terminalEnvPath(windows) = %q, want \"\" — cmd.exe cannot rebuild a scrubbed environment", got)
	}
	if runtime.GOOS == "windows" {
		return
	}
	fake := t.TempDir()
	if err := os.WriteFile(filepath.Join(fake, "env"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fake) // a project's bin folder must not supply it
	got := terminalEnvPath(runtime.GOOS)
	if filepath.Dir(got) == fake {
		t.Fatalf("terminalEnvPath(%s) = %q, taken from PATH", runtime.GOOS, got)
	}
	if !strings.HasPrefix(got, "/") {
		t.Fatalf("terminalEnvPath(%s) = %q, want an absolute path — the client must not resolve it against its own PATH", runtime.GOOS, got)
	}
	if _, err := os.Stat(got); err != nil {
		t.Fatalf("terminalEnvPath pointed at a missing binary: %v", err)
	}
}

func TestTerminalArgv(t *testing.T) {
	env := []string{"PATH=/usr/bin", "A=space and 'quote'", "NL=a\nb"}
	want := []string{"-i", "--", "PATH=/usr/bin", "A=space and 'quote'", "NL=a\nb", "/bin/sh", "-c", `echo "$@"`}
	if got := terminalArgv(`echo "$@"`, env); !reflect.DeepEqual(want, got) {
		t.Fatalf("terminalArgv\n want: %q\n  got: %q", want, got)
	}
	// The result never aliases its input.
	got := terminalArgv("true", env)
	got[2] = "PATH=/hijacked"
	if env[0] != "PATH=/usr/bin" {
		t.Fatal("terminalArgv aliases the caller's environment slice")
	}
}

func TestDelegableEnv(t *testing.T) {
	if !delegableEnv([]string{}) || delegableEnv(nil) {
		t.Fatal("delegableEnv: an empty environment is reproducible (that is what -i means), an unstated one is not")
	}
	if delegableEnv([]string{"OK=1", "BAD=\xff."}) {
		t.Fatal("delegableEnv accepted an entry the JSON wire would rewrite")
	}
}

// TestACPTerminal_RunnerDeclinesUnstatedOrUnreproducibleEnv: the seam's
// contract is two-sided — a request without an environment, or with one
// that cannot cross the wire intact, never reaches the client.
func TestACPTerminal_RunnerDeclinesUnstatedOrUnreproducibleEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX argv asserted")
	}
	h := newTerminalHarness(t, false)
	h.initialize(t, true)
	ctx := seektools.WithCallID(context.Background(), "call-req")
	h.terminals.beginTurn(ctx, "sess-term")
	defer h.terminals.endTurn()

	for name, env := range map[string][]string{
		"unstated":      nil,
		"invalid UTF-8": {"PATH=/usr/bin", "BROKEN=\xff"},
	} {
		if _, handled := h.terminals.runner(ctx, bash.RunnerRequest{Command: "echo hi", Cwd: h.dir, Timeout: time.Second, Env: env}); handled {
			t.Fatalf("%s environment: runner must decline — the command would not see the local one", name)
		}
	}
	if calls := h.client.methodCalls(); len(calls) != 0 {
		t.Fatalf("a declined request must not reach the client, got %v", calls)
	}

	// An empty-but-stated environment IS reproducible, so it is delegated
	// — and the command really saw nothing beyond it.
	if _, handled := h.terminals.runner(ctx, bash.RunnerRequest{Command: "env", Cwd: h.dir, Timeout: 5 * time.Second, Env: []string{}}); !handled {
		t.Fatal("an empty-but-stated environment is exactly reproducible and must be delegated")
	}
	term := h.client.currentTerm()
	// The process has exited and — `env` leaves no children behind — its
	// pipe is fully drained, so the buffer is final.
	select {
	case <-term.drained:
	case <-time.After(5 * time.Second):
		t.Fatal("the terminal's output pipe never drained")
	}
	out := term.output()
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		name, _, _ := strings.Cut(line, "=")
		// The shell adds its own bookkeeping variables (PWD, SHLVL, …) on
		// top of ANY environment, local or delegated; everything else
		// would have come from the client.
		switch name {
		case "PWD", "SHLVL", "OLDPWD", "_":
		default:
			t.Fatalf("the client's environment leaked through an empty start: %q", line)
		}
	}
	h.terminals.releaseAfterUpdate("call-req")
}
