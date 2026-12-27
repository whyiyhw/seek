// Wire types and request wrappers for ACP's terminal/* family, where the
// client runs the command and renders a tool-call block referencing its own
// terminalId.
package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// The five client methods of the terminal channel (schema:
// CLIENT_METHODS terminal_create / terminal_output / terminal_wait_for_exit
// / terminal_kill / terminal_release).
const (
	MethodTerminalCreate  = "terminal/create"
	MethodTerminalOutput  = "terminal/output"
	MethodTerminalWait    = "terminal/wait_for_exit"
	MethodTerminalKill    = "terminal/kill"
	MethodTerminalRelease = "terminal/release"
)

// Call deadlines: the schema gives none, so an alive-but-silent client would
// otherwise hang the turn. wait_for_exit takes the turn's remaining budget.
const (
	TerminalCreateTimeout  = 30 * time.Second
	TerminalOutputTimeout  = 5 * time.Second
	TerminalKillTimeout    = 5 * time.Second
	TerminalReleaseTimeout = 5 * time.Second
)

// TerminalMetaSwitch is the `_meta` key that disables the terminal channel;
// only an explicit false disables.
const TerminalMetaSwitch = "terminal_output"

// SupportsTerminal reports whether the client advertised `terminal` and did
// not opt out through `_meta.terminal_output`.
func (c ClientCapabilities) SupportsTerminal() bool {
	if !c.Terminal {
		return false
	}
	if raw, ok := c.Meta[TerminalMetaSwitch]; ok {
		var on bool
		if err := json.Unmarshal(raw, &on); err == nil && !on {
			return false
		}
	}
	return true
}

// TerminalEnvVar is one environment variable handed to the client's
// terminal (schema: EnvVariable {name, value}).
type TerminalEnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// CreateTerminalParams is terminal/create's params; Cwd is where the command
// must run.
type CreateTerminalParams struct {
	SessionID string           `json:"sessionId"`
	Command   string           `json:"command"`
	Args      []string         `json:"args,omitempty"`
	Env       []TerminalEnvVar `json:"env,omitempty"`
	Cwd       string           `json:"cwd,omitempty"`
	// OutputByteLimit bounds the accumulated output the CLIENT keeps.
	// Pointer so an explicit 0 (unbounded per the schema's nullish
	// semantics) is distinguishable from "not asked".
	OutputByteLimit *int `json:"outputByteLimit,omitempty"`
}

// CreateTerminalResult is terminal/create's response: the id every
// later call and the tool-call content block must reference.
type CreateTerminalResult struct {
	TerminalID string `json:"terminalId"`
}

// TerminalExitStatus is the schema's exit description: an exit code, a
// signal, or both. Both are pointers because 0 is a real exit code.
type TerminalExitStatus struct {
	ExitCode *int    `json:"exitCode,omitempty"`
	Signal   *string `json:"signal,omitempty"`
}

type TerminalOutputParams struct {
	SessionID  string `json:"sessionId"`
	TerminalID string `json:"terminalId"`
}

// TerminalOutputResult is terminal/output's response: the output the
// client accumulated so far (bounded by the create-time byte limit),
// whether it is truncated, and the exit status once the process is done.
type TerminalOutputResult struct {
	Output     string              `json:"output"`
	Truncated  bool                `json:"truncated"`
	ExitStatus *TerminalExitStatus `json:"exitStatus,omitempty"`
}

type WaitForTerminalExitParams struct {
	SessionID  string `json:"sessionId"`
	TerminalID string `json:"terminalId"`
}

// WaitForTerminalExitResult is the response: the real exit code, or the
// signal that ended the process (a killed command has no code).
type WaitForTerminalExitResult struct {
	ExitCode *int    `json:"exitCode,omitempty"`
	Signal   *string `json:"signal,omitempty"`
}

// KillTerminalParams is terminal/kill's request (terminate, keep the
// readable output).
type KillTerminalParams struct {
	SessionID  string `json:"sessionId"`
	TerminalID string `json:"terminalId"`
}

// ReleaseTerminalParams is terminal/release's request (free the client's
// terminal — and, per the client contract that matters here, drop the
// output the tool-call card reads).
type ReleaseTerminalParams struct {
	SessionID  string `json:"sessionId"`
	TerminalID string `json:"terminalId"`
}

// ParseCreateTerminalResult decodes one terminal/create reply. A missing
// id is an error, not an empty id: every later call keys on it.
func ParseCreateTerminalResult(raw []byte) (CreateTerminalResult, error) {
	var r CreateTerminalResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return CreateTerminalResult{}, fmt.Errorf("acp: bad terminal/create result: %w", err)
	}
	if r.TerminalID == "" {
		return CreateTerminalResult{}, errors.New("acp: terminal/create returned no terminalId")
	}
	return r, nil
}

// ParseTerminalOutput decodes one terminal/output reply. A malformed
// body is an error; a body with no output is legal (a command that
// printed nothing).
func ParseTerminalOutput(raw []byte) (TerminalOutputResult, error) {
	var r TerminalOutputResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return TerminalOutputResult{}, fmt.Errorf("acp: bad terminal/output result: %w", err)
	}
	return r, nil
}

func ParseWaitForTerminalExit(raw []byte) (WaitForTerminalExitResult, error) {
	var r WaitForTerminalExitResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return WaitForTerminalExitResult{}, fmt.Errorf("acp: bad terminal/wait_for_exit result: %w", err)
	}
	return r, nil
}

// TerminalClient wraps the five terminal methods over the transport's
// agent→client Call lane. One per server; safe for concurrent use
// (Call mints its own ids).
type TerminalClient struct {
	srv *Server
}

func NewTerminalClient(s *Server) *TerminalClient { return &TerminalClient{srv: s} }

// Create spawns the command on the client and returns its terminal id.
func (c *TerminalClient) Create(ctx context.Context, p CreateTerminalParams) (CreateTerminalResult, error) {
	raw, err := c.call(ctx, MethodTerminalCreate, p, TerminalCreateTimeout)
	if err != nil {
		return CreateTerminalResult{}, err
	}
	return ParseCreateTerminalResult(raw)
}

// Output pulls the accumulated output + exit status.
func (c *TerminalClient) Output(ctx context.Context, p TerminalOutputParams) (TerminalOutputResult, error) {
	raw, err := c.call(ctx, MethodTerminalOutput, p, TerminalOutputTimeout)
	if err != nil {
		return TerminalOutputResult{}, err
	}
	return ParseTerminalOutput(raw)
}

// WaitForExit blocks until the client's process exits. timeout is the
// caller's remaining budget (the turn's), not a fixed protocol constant.
func (c *TerminalClient) WaitForExit(ctx context.Context, p WaitForTerminalExitParams, timeout time.Duration) (WaitForTerminalExitResult, error) {
	raw, err := c.call(ctx, MethodTerminalWait, p, timeout)
	if err != nil {
		return WaitForTerminalExitResult{}, err
	}
	return ParseWaitForTerminalExit(raw)
}

// Kill terminates the process; the output stays readable until release.
func (c *TerminalClient) Kill(ctx context.Context, p KillTerminalParams) error {
	_, err := c.call(ctx, MethodTerminalKill, p, TerminalKillTimeout)
	return err
}

// Release frees the client's terminal. Callers MUST release only after
// the last tool_call_update that references the id has been written:
// clients resolve the content block against their own live terminal
// table, so an early release blanks the card.
func (c *TerminalClient) Release(ctx context.Context, p ReleaseTerminalParams) error {
	_, err := c.call(ctx, MethodTerminalRelease, p, TerminalReleaseTimeout)
	return err
}

func (c *TerminalClient) call(ctx context.Context, method string, params any, timeout time.Duration) (json.RawMessage, error) {
	if c.srv == nil {
		return nil, ErrDisconnected
	}
	return c.srv.Call(ctx, method, params, timeout)
}

// ClientError is a JSON-RPC error reply from the client; code -32601 is what
// trips the terminal lane's circuit breaker.
type ClientError struct {
	ID      string
	Code    int
	Message string
}

func (e *ClientError) Error() string {
	return fmt.Sprintf("acp: client error on request %s: %d %s", e.ID, e.Code, e.Message)
}

// IsMethodNotFound reports whether err is a client's -32601 reply.
func IsMethodNotFound(err error) bool {
	var ce *ClientError
	return errors.As(err, &ce) && ce.Code == -32601
}
