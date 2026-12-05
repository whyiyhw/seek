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
	"os/exec"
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
	releaseCount int
	// sawTerminalUpdate flips when a tool_call_update carrying a terminal
	// block has been observed — release must come after it.
	sawTerminalUpdate   bool
	releaseBeforeUpdate bool
	updates             []map[string]json.RawMessage
	replies             map[string]json.RawMessage
}

type e2eTerm struct {
	tid  string
	cmd  *exec.Cmd
	out  bytes.Buffer
	done chan struct{}
	code int
	mu   sync.Mutex
}

func newTerminalE2EClient(t *testing.T, backendURL, workDir string, createFails bool, extraEnv ...string) *terminalE2EClient {
	t.Helper()
	c := &terminalE2EClient{
		acpChild:    startACPChild(t, backendURL, workDir, extraEnv...),
		t:           t,
		createFails: createFails,
		replies:     map[string]json.RawMessage{},
	}
	go c.readLoop()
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
			c.handleWait(m)
		case acp.MethodTerminalOutput:
			c.handleOutput(m)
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
	// Paseo runs the terminal as a SIBLING of the agent and carries its
	// launch env. Here the test process's env is the equivalent launch
	// env, so the child is spawned with the parent environment (nil Env
	// inherits it) — the same effective contract.
	cmd := exec.Command(p.Command, p.Args...)
	if p.Cwd != "" {
		cmd.Dir = p.Cwd
	}
	term := &e2eTerm{tid: "e2e-term-1", cmd: cmd, done: make(chan struct{})}
	cmd.Stdout = &term.out
	cmd.Stderr = &term.out
	if err := cmd.Start(); err != nil {
		c.replyErr(m["id"], -32000, err.Error())
		return
	}
	go func() {
		_ = cmd.Wait()
		term.mu.Lock()
		term.code = cmd.ProcessState.ExitCode()
		term.mu.Unlock()
		close(term.done)
	}()
	c.mu.Lock()
	c.term = term
	c.mu.Unlock()
	c.reply(m["id"], map[string]any{"terminalId": term.tid})
}

func (c *terminalE2EClient) handleWait(m map[string]json.RawMessage) {
	c.mu.Lock()
	term := c.term
	c.mu.Unlock()
	if term == nil {
		c.replyErr(m["id"], -32000, "unknown terminal")
		return
	}
	<-term.done
	c.reply(m["id"], map[string]any{"exitCode": term.code})
}

func (c *terminalE2EClient) handleOutput(m map[string]json.RawMessage) {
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
