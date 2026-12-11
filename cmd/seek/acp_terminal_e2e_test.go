package main

// Terminal-channel acceptance through the REAL binary (card c_jvz5cu ⑥,
// the integration half): `seek acp` spawned against the same fake
// OpenAI-compatible backend the approval e2e uses, with this test acting
// as a full ACP client that implements the five terminal/* methods
// against real local processes — the contract Paseo 0.17.4 implements in
// its acp-agent.js.
//
// The in-process pair (acp_terminal_test.go) pins the lane wiring; this
// one additionally proves main's own wiring: the bash tool really gets
// the Runner on the ACP lane, initialize really arms it from the
// handshake, and the card really carries the created terminal id.
//
// Two lanes:
//
//	① terminal-capable client → the card carries {type:"terminal",
//	   terminalId} with the id terminal/create returned, terminal/release
//	   arrives AFTER that update, and the model-visible rawOutput has the
//	   command's output + exit code.
//	② client answers create with -32601 (capability advertised, handler
//	   missing) → the command still runs (locally), the turn ends cleanly,
//	   one stderr line records the circuit breaker, and no terminal block
//	   ever appears.
//
// Sandbox-only: httptest backend + temp SEEK_HOME/HOME, no keys, no
// network.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/acp"
)

// terminalE2EClient drives the child and implements the terminal side.
// It owns the child's frame stream (the acpChild read pump fills
// acpChild.frames; this goroutine is the single consumer).
type terminalE2EClient struct {
	*acpChild
	t *testing.T

	mu           sync.Mutex
	createFails  bool
	term         *e2eTerm
	createCount  int
	killCount    int
	releaseCount int
	// calls is the terminal/* method sequence in arrival order.
	calls []string
	// waitSeen closes when terminal/wait_for_exit arrives — the moment
	// the command is running in this client's terminal.
	waitSeen chan struct{}
	// sawTerminalUpdate flips when a tool_call_update carrying a terminal
	// block has been observed — release must come after it.
	sawTerminalUpdate   bool
	releaseBeforeUpdate bool
	updates             []map[string]json.RawMessage
	replies             map[string]json.RawMessage
	// clientEnv is added to every terminal on top of THIS process's
	// environment: variables only the client knows (a launch-env overlay,
	// a per-provider env block), which no agent-side scrub can name.
	clientEnv []string
}

// e2eTerm is the same client-side terminal the in-process pair uses
// (acp_terminal_test.go): spawned from the client's environment, exit
// reported when the PROCESS exits.
type e2eTerm = fakeTerm

func newTerminalE2EClient(t *testing.T, backendURL, workDir string, createFails bool, extraEnv ...string) *terminalE2EClient {
	t.Helper()
	c := &terminalE2EClient{
		acpChild:    startACPChild(t, backendURL, workDir, extraEnv...),
		t:           t,
		createFails: createFails,
		replies:     map[string]json.RawMessage{},
		waitSeen:    make(chan struct{}),
	}
	go c.readLoop()
	t.Cleanup(func() {
		// A terminal a failing test left running must not outlive it.
		c.mu.Lock()
		term := c.term
		c.mu.Unlock()
		if term != nil && term.cmd.Process != nil {
			select {
			case <-term.done:
			default:
				_ = term.cmd.Process.Kill()
			}
		}
	})
	return c
}

func (c *terminalE2EClient) reply(id json.RawMessage, result any) {
	line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id), "result": result})
	_, _ = c.stdin.Write(append(line, '\n'))
}

func (c *terminalE2EClient) replyErr(id json.RawMessage, code int, msg string) {
	line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id),
		"error": map[string]any{"code": code, "message": msg}})
	_, _ = c.stdin.Write(append(line, '\n'))
}

// notify sends a JSON-RPC notification (no id, no reply) — how a client
// cancels a turn.
func (c *terminalE2EClient) notify(t *testing.T, method string, params any) {
	t.Helper()
	pb, _ := json.Marshal(params)
	line := fmt.Sprintf(`{"jsonrpc":"2.0","method":%q,"params":%s}`+"\n", method, pb)
	if _, err := c.stdin.Write([]byte(line)); err != nil {
		t.Fatalf("notify %s: %v", method, err)
	}
}

// setClientEnv adds variables only this client knows to its terminals.
func (c *terminalE2EClient) setClientEnv(kv ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clientEnv = append(c.clientEnv, kv...)
}

// terminalCalls is the terminal/* method sequence in arrival order.
func (c *terminalE2EClient) terminalCalls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.calls...)
}

// awaitRelease waits until this client has released a terminal.
func (c *terminalE2EClient) awaitRelease(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		done := c.releaseCount > 0
		c.mu.Unlock()
		if done {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("terminal/release never arrived\nstderr:\n%s", c.stderrText())
}

func (c *terminalE2EClient) readLoop() {
	for m := range c.frames {
		var method string
		if raw, ok := m["method"]; ok {
			_ = json.Unmarshal(raw, &method)
		}
		if method == "" {
			// A reply to one of our requests: park it for waitReply.
			if raw, ok := m["id"]; ok {
				c.mu.Lock()
				c.replies[string(raw)] = m["result"]
				c.mu.Unlock()
			}
			continue
		}
		if strings.HasPrefix(method, "terminal/") {
			c.mu.Lock()
			c.calls = append(c.calls, strings.TrimPrefix(method, "terminal/"))
			c.mu.Unlock()
		}
		switch method {
		case "session/update":
			var p struct {
				Update json.RawMessage `json:"update"`
			}
			if err := json.Unmarshal(m["params"], &p); err == nil {
				var u map[string]json.RawMessage
				if json.Unmarshal(p.Update, &u) == nil {
					var kind string
					_ = json.Unmarshal(u["sessionUpdate"], &kind)
					c.mu.Lock()
					c.updates = append(c.updates, u)
					if kind == "tool_call_update" && bytes.Contains(compactJSON(u["content"]), []byte(`"type":"terminal"`)) {
						c.sawTerminalUpdate = true
					}
					c.mu.Unlock()
				}
			}
		case acp.MethodTerminalCreate:
			c.handleCreate(m)
		case acp.MethodTerminalWait:
			c.mu.Lock()
			term := c.term
			c.mu.Unlock()
			if term == nil {
				c.replyErr(m["id"], -32000, "unknown terminal")
				continue
			}
			select {
			case <-c.waitSeen:
			default:
				close(c.waitSeen)
			}
			// Answered off the read loop, like a real client's async
			// handler: the agent gives up at its deadline and sends
			// terminal/kill while this request is still pending.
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
				continue
			}
			done := false
			select {
			case <-term.done:
				done = true
			default:
			}
			res := map[string]any{"output": term.output(), "truncated": false}
			if done {
				res["exitStatus"] = term.status()
			}
			c.reply(m["id"], res)
		case acp.MethodTerminalKill:
			c.mu.Lock()
			c.killCount++
			term := c.term
			c.mu.Unlock()
			// Like paseo's terminateProcess: the direct child is
			// signalled, and kill answers once it is gone.
			if term != nil && term.cmd.Process != nil {
				_ = term.cmd.Process.Kill()
			}
			if term != nil {
				select {
				case <-term.done:
				case <-time.After(5 * time.Second):
				}
			}
			c.reply(m["id"], map[string]any{})
		case acp.MethodTerminalRelease:
			c.mu.Lock()
			c.releaseCount++
			if !c.sawTerminalUpdate {
				c.releaseBeforeUpdate = true
			}
			c.mu.Unlock()
			c.reply(m["id"], map[string]any{})
		}
	}
}

func (c *terminalE2EClient) handleCreate(m map[string]json.RawMessage) {
	c.mu.Lock()
	c.createCount++
	fails := c.createFails
	clientEnv := append([]string(nil), c.clientEnv...)
	c.mu.Unlock()
	if fails {
		c.replyErr(m["id"], -32601, "method not found: terminal/create")
		return
	}
	var p acp.CreateTerminalParams
	if err := json.Unmarshal(m["params"], &p); err != nil {
		c.replyErr(m["id"], -32602, err.Error())
		return
	}
	// A real client runs the terminal as a SIBLING of the agent and
	// carries ITS OWN launch environment — never anything the agent sent
	// beyond the argv. That is the asymmetry the credential lanes test.
	term, err := startFakeTerm("e2e-term-1", p.Command, p.Args, p.Cwd, clientEnv)
	if err != nil {
		c.replyErr(m["id"], -32000, err.Error())
		return
	}
	c.mu.Lock()
	c.term = term
	c.mu.Unlock()
	c.reply(m["id"], map[string]any{"terminalId": term.tid})
}

// waitReply blocks until the reply for id arrives.
func (c *terminalE2EClient) waitReply(t *testing.T, id int, timeout time.Duration) json.RawMessage {
	t.Helper()
	key := fmt.Sprintf("%d", id)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		if raw, ok := c.replies[key]; ok {
			c.mu.Unlock()
			return raw
		}
		c.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no reply for request %d within %s\nstderr:\n%s", id, timeout, c.stderrText())
	return nil
}

// waitFor polls the collected session/update bodies for one satisfying
// pred, returning it.
func (c *terminalE2EClient) waitFor(t *testing.T, label string, timeout time.Duration, pred func(map[string]json.RawMessage) bool) map[string]json.RawMessage {
	t.Helper()
	deadline := time.Now().Add(timeout)
	seen := 0
	for time.Now().Before(deadline) {
		c.mu.Lock()
		for ; seen < len(c.updates); seen++ {
			u := c.updates[seen]
			if pred(u) {
				c.mu.Unlock()
				return u
			}
		}
		c.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no %s within %s\nstderr:\n%s", label, timeout, c.stderrText())
	return nil
}

// handshake drives initialize (with an explicit capability set) and
// session/new, returning the session id.
func (c *terminalE2EClient) handshake(t *testing.T, terminal bool) string {
	t.Helper()
	caps := map[string]any{}
	if terminal {
		caps["terminal"] = true
	}
	c.rpc(t, 1, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": caps})
	c.waitReply(t, 1, 60*time.Second)

	c.rpc(t, 2, "session/new", map[string]any{"cwd": c.cmd.Dir})
	raw := c.waitReply(t, 2, 60*time.Second)
	var res struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &res); err != nil || res.SessionID == "" {
		t.Fatalf("session/new = %s (%v)", raw, err)
	}
	return res.SessionID
}

// runTurn sends the prompt the fake backend turns into one bash call and
// returns after the turn's response frame arrives.
func (c *terminalE2EClient) runTurn(t *testing.T, sessionID string) {
	t.Helper()
	c.rpc(t, 3, "session/prompt", map[string]any{
		"sessionId": sessionID,
		"prompt":    []map[string]string{{"type": "text", "text": "请跑一次 echo"}},
	})
	c.waitReply(t, 3, 120*time.Second)
}

func compactJSON(raw json.RawMessage) []byte {
	if len(raw) == 0 {
		return nil
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return raw
	}
	return buf.Bytes()
}

func TestACPTerminalE2E_CardCarriesClientTerminal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the lane never delegates on windows (terminalEnvPath); PlatformWithoutEnvRunsLocally pins the local path there")
	}
	workDir := t.TempDir()
	b := newApprovalBackend(t)
	c := newTerminalE2EClient(t, b.srv.URL, workDir, false, "SEEK_ACP_YOLO=1")
	sid := c.handshake(t, true)
	c.runTurn(t, sid)

	u := c.waitFor(t, "tool_call_update with a terminal block", 30*time.Second, func(u map[string]json.RawMessage) bool {
		var kind string
		_ = json.Unmarshal(u["sessionUpdate"], &kind)
		return kind == "tool_call_update" && bytes.Contains(compactJSON(u["content"]), []byte(`"type":"terminal"`))
	})
	if !bytes.Contains(compactJSON(u["content"]), []byte(`"terminalId":"e2e-term-1"`)) {
		t.Fatalf("terminal block must reference the id terminal/create returned: %s", compactJSON(u["content"]))
	}

	// Exit code + output reach the model-visible rawOutput.
	c.waitFor(t, "completed tool_call_update with rawOutput", 30*time.Second, func(u map[string]json.RawMessage) bool {
		var status string
		_ = json.Unmarshal(u["status"], &status)
		return status == "completed" && bytes.Contains(compactJSON(u["rawOutput"]), []byte("approval-e2e"))
	})

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		done := c.releaseCount > 0
		c.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.createCount != 1 {
		t.Fatalf("terminal/create count = %d, want 1", c.createCount)
	}
	if c.releaseCount != 1 {
		t.Fatalf("terminal/release count = %d, want 1", c.releaseCount)
	}
	if c.releaseBeforeUpdate {
		t.Fatal("terminal/release arrived before the terminal-carrying tool_call_update — the client's card would be blank")
	}
}

func TestACPTerminalE2E_CreateNotImplementedFallsBackLocal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the lane never delegates on windows (terminalEnvPath); PlatformWithoutEnvRunsLocally pins the local path there")
	}
	workDir := t.TempDir()
	b := newApprovalBackend(t)
	c := newTerminalE2EClient(t, b.srv.URL, workDir, true, "SEEK_ACP_YOLO=1")
	sid := c.handshake(t, true)
	c.runTurn(t, sid)

	// The command still ran (locally) — the tool result carries its output.
	c.waitFor(t, "completed bash update with local output", 30*time.Second, func(u map[string]json.RawMessage) bool {
		var status string
		_ = json.Unmarshal(u["status"], &status)
		return status == "completed" && bytes.Contains(compactJSON(u["rawOutput"]), []byte("approval-e2e"))
	})

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.createCount != 1 {
		t.Fatalf("terminal/create attempts = %d, want exactly 1 (the circuit breaker forbids retries)", c.createCount)
	}
	if !strings.Contains(c.stderrText(), "terminal channel disabled for this session") {
		t.Fatalf("expected the circuit-breaker stderr line, got:\n%s", c.stderrText())
	}
	for _, u := range c.updates {
		var kind string
		_ = json.Unmarshal(u["sessionUpdate"], &kind)
		if kind == "tool_call_update" && bytes.Contains(compactJSON(u["content"]), []byte(`"type":"terminal"`)) {
			t.Fatalf("terminal block emitted without a created terminal: %v", u)
		}
	}
}

// newTerminalBackend is newApprovalBackend with the first tool call's
// arguments chosen by the test (the same "done." answer on request two).
func newTerminalBackend(t *testing.T, args map[string]any) *approvalBackend {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal tool args: %v", err)
	}
	lit, err := json.Marshal(string(raw)) // `arguments` is itself a JSON string
	if err != nil {
		t.Fatalf("marshal tool args literal: %v", err)
	}
	b := &approvalBackend{}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		b.reqs++
		n := b.reqs
		b.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"bash","arguments":`+string(lit)+`}}]},"finish_reason":null}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`+"\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"done."},"finish_reason":null}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":30,"completion_tokens":3}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(b.srv.Close)
	return b
}

// completedBashUpdate matches the closing tool_call_update whose rawOutput
// contains marker.
func completedBashUpdate(marker string) func(map[string]json.RawMessage) bool {
	return func(u map[string]json.RawMessage) bool {
		var status string
		_ = json.Unmarshal(u["status"], &status)
		return status == "completed" && bytes.Contains(compactJSON(u["rawOutput"]), []byte(marker))
	}
}

// assertTerminalSequence pins the client-side method order and the
// release-after-update invariant, then returns them unlocked.
func (c *terminalE2EClient) assertTerminalSequence(t *testing.T, want []string) (creates, kills int) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if got := append([]string(nil), c.calls...); !reflect.DeepEqual(want, got) {
		t.Fatalf("terminal method order\n want: %v\n  got: %v", want, got)
	}
	if c.releaseCount != 1 {
		t.Fatalf("terminal/release count = %d, want 1", c.releaseCount)
	}
	if c.releaseBeforeUpdate {
		t.Fatal("terminal/release arrived before the terminal-carrying tool_call_update — the client's card would be blank")
	}
	return c.createCount, c.killCount
}

// TestACPTerminalE2E_DelegatedCommandCannotSeeClientCredentials runs
// acceptance ⑧ through the real binary: main's own wiring (config →
// bash_env_passthrough → bash tool → Runner → terminal/create) is what
// hands a client-terminal command its environment.
func TestACPTerminalE2E_DelegatedCommandCannotSeeClientCredentials(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the lane never delegates on windows")
	}
	const (
		passthrough = "ghp_e2e_passthrough_visible"
		probe       = `for v in DEEPSEEK_API_KEY PASEO_CLIENT_SECRET GH_TOKEN; do printf '%s=[%s]\n' "$v" "$(printenv "$v")"; done`
	)
	// This process IS the client: the `seek acp` child inherits its
	// environment, and so would a terminal this client spawns.
	t.Setenv("DEEPSEEK_API_KEY", "sk-e2e-do-not-leak")
	t.Setenv("GH_TOKEN", passthrough)
	workDir := t.TempDir()
	// The passthrough list comes from config, as in production (SEEK_HOME
	// is workDir for the child).
	if err := os.WriteFile(filepath.Join(workDir, "config.json"), []byte(`{"bash_env_passthrough":["GH_TOKEN"]}`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	b := newTerminalBackend(t, map[string]any{"command": probe})
	c := newTerminalE2EClient(t, b.srv.URL, workDir, false, "SEEK_ACP_YOLO=1")
	// A credential that exists only on the client's side.
	c.setClientEnv("PASEO_CLIENT_SECRET=sk-e2e-client-only-do-not-leak")
	sid := c.handshake(t, true)
	c.runTurn(t, sid)

	u := c.waitFor(t, "completed bash update with the passthrough variable visible", 30*time.Second, completedBashUpdate("GH_TOKEN=["+passthrough+"]"))
	raw := string(compactJSON(u["rawOutput"]))
	for _, unset := range []string{"DEEPSEEK_API_KEY=[]", "PASEO_CLIENT_SECRET=[]"} {
		if !strings.Contains(raw, unset) {
			t.Fatalf("%s must be unset in the client terminal; rawOutput:\n%s", unset[:len(unset)-2], raw)
		}
	}
	if strings.Contains(raw, "do-not-leak") {
		t.Fatalf("a credential reached a model-chosen command through the client terminal; rawOutput:\n%s", raw)
	}
	// Both halves of the card (④): the protocol block and the `_meta`.
	if content := string(compactJSON(u["content"])); !strings.Contains(content, `"type":"terminal"`) || !strings.Contains(content, `"terminalId":"e2e-term-1"`) {
		t.Fatalf("update lacks the terminal block referencing the created id: %s", content)
	}
	meta := string(compactJSON(u["_meta"]))
	if !strings.Contains(meta, `"seek":{"terminal":{`) || !strings.Contains(meta, `"terminalId":"e2e-term-1"`) {
		t.Fatalf("update lacks the seek-namespaced terminal _meta: %s", meta)
	}

	c.awaitRelease(t)
	creates, kills := c.assertTerminalSequence(t, []string{"create", "wait_for_exit", "output", "release"})
	if creates != 1 || kills != 0 {
		t.Fatalf("create/kill counts = %d/%d, want 1/0", creates, kills)
	}
}

// TestACPTerminalE2E_PlatformWithoutEnvRunsLocally: no `env` on the
// agent's PATH → the scrubbed environment cannot be rebuilt in a client
// terminal → the lane refuses to arm even for an advertising client, and
// the command runs locally. Windows is that platform unconditionally
// (terminalEnvPath), so there it runs with the real PATH.
func TestACPTerminalE2E_PlatformWithoutEnvRunsLocally(t *testing.T) {
	env := []string{"SEEK_ACP_YOLO=1"}
	if runtime.GOOS != "windows" {
		env = append(env, "PATH=/nonexistent-acp-terminal-e2e")
	}
	workDir := t.TempDir()
	b := newApprovalBackend(t)
	c := newTerminalE2EClient(t, b.srv.URL, workDir, false, env...)
	sid := c.handshake(t, true)
	c.runTurn(t, sid)
	c.waitFor(t, "completed bash update with local output", 30*time.Second, completedBashUpdate("approval-e2e"))

	if !strings.Contains(c.stderrText(), "terminal channel not used on this platform") {
		t.Fatalf("expected the platform stderr line, got:\n%s", c.stderrText())
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.calls) != 0 {
		t.Fatalf("a platform that cannot honour the environment contract must not touch the terminal channel, got %v", c.calls)
	}
	for _, u := range c.updates {
		if bytes.Contains(compactJSON(u["content"]), []byte(`"type":"terminal"`)) {
			t.Fatalf("terminal block emitted on a platform that never delegates: %v", u)
		}
	}
}

// TestACPTerminalE2E_TimeoutKillsClientTerminal: through the production
// Prompt loop, a command that outlives its deadline is killed on the
// client, the model-visible result says TIMED OUT, and release follows
// the terminal-carrying update.
func TestACPTerminalE2E_TimeoutKillsClientTerminal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the lane never delegates on windows")
	}
	b := newTerminalBackend(t, map[string]any{"command": "sleep 10", "timeout_ms": 200})
	c := newTerminalE2EClient(t, b.srv.URL, t.TempDir(), false, "SEEK_ACP_YOLO=1")
	sid := c.handshake(t, true)
	begin := time.Now()
	c.runTurn(t, sid)
	if elapsed := time.Since(begin); elapsed > 8*time.Second {
		t.Fatalf("a timed-out command must be killed promptly, the turn took %s", elapsed)
	}
	u := c.waitFor(t, "completed update reporting the timeout", 30*time.Second, completedBashUpdate("TIMED OUT"))
	if raw := string(compactJSON(u["rawOutput"])); !strings.Contains(raw, "exit=-1") {
		t.Fatalf("a killed command has no exit code; rawOutput:\n%s", raw)
	}
	c.awaitRelease(t)
	creates, kills := c.assertTerminalSequence(t, []string{"create", "wait_for_exit", "kill", "output", "release"})
	if creates != 1 || kills != 1 {
		t.Fatalf("create/kill counts = %d/%d, want 1/1", creates, kills)
	}
}

// TestACPTerminalE2E_CancelKillsClientTerminal: the client cancels the
// turn mid-command. The production loop must still kill the client's
// process, write the closing update, and only then release — and must not
// dress a cancellation up as a timeout.
func TestACPTerminalE2E_CancelKillsClientTerminal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the lane never delegates on windows")
	}
	b := newTerminalBackend(t, map[string]any{"command": "sleep 30"})
	c := newTerminalE2EClient(t, b.srv.URL, t.TempDir(), false, "SEEK_ACP_YOLO=1")
	sid := c.handshake(t, true)
	c.rpc(t, 3, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []map[string]string{{"type": "text", "text": "请跑一次 echo"}},
	})
	select {
	case <-c.waitSeen:
	case <-time.After(30 * time.Second):
		t.Fatalf("the command never reached the client's terminal\nstderr:\n%s", c.stderrText())
	}
	c.notify(t, "session/cancel", map[string]any{"sessionId": sid})

	begin := time.Now()
	if raw := c.waitReply(t, 3, 60*time.Second); !bytes.Contains(raw, []byte("cancelled")) {
		t.Fatalf("a cancelled turn must answer cancelled, got %s", raw)
	}
	if elapsed := time.Since(begin); elapsed > 8*time.Second {
		t.Fatalf("a cancelled turn must not wait out the command (it slept 30s), it took %s", elapsed)
	}
	c.awaitRelease(t)
	_, kills := c.assertTerminalSequence(t, []string{"create", "wait_for_exit", "kill", "output", "release"})
	if kills != 1 {
		t.Fatalf("terminal/kill count = %d, want 1", kills)
	}
	for _, u := range c.updates {
		if !bytes.Contains(compactJSON(u["content"]), []byte(`"type":"terminal"`)) {
			continue
		}
		raw := string(compactJSON(u["rawOutput"]))
		if strings.Contains(raw, "TIMED OUT") || !strings.Contains(raw, "exit=-1") {
			t.Fatalf("a cancelled command is not a timeout; rawOutput:\n%s", raw)
		}
		return
	}
	t.Fatal("no tool_call_update ever carried the terminal block")
}
