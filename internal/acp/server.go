// Package acp implements the agent side of the Agent Client Protocol (ACP) as
// JSON-RPC 2.0 over newline-delimited stdio, with the agent injected as a
// Backend.
package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"time"
)

// request is any inbound frame: with Method set it is a request or
// notification; without Method but with ID it is a response to an agent→client
// Call.
type request struct {
	JSONRPC string           `json:"jsonrpc"`
	ID      *json.RawMessage `json:"id,omitempty"` // absent ⇒ notification
	Method  string           `json:"method,omitempty"`
	Params  json.RawMessage  `json:"params,omitempty"`
	Result  json.RawMessage  `json:"result,omitempty"` // response half
	Error   *rpcError        `json:"error,omitempty"`  // response half
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type InitializeParams struct {
	ProtocolVersion int `json:"protocolVersion"`
	// ClientCapabilities is what the client can do; nil when it declares
	// nothing, so read it through the nil-safe accessors.
	ClientCapabilities *ClientCapabilities `json:"clientCapabilities,omitempty"`
}

// SupportsElicitationForm is the nil-safe gate for whether ask_user can reach
// the human.
func (p InitializeParams) SupportsElicitationForm() bool {
	return p.ClientCapabilities != nil && p.ClientCapabilities.SupportsElicitationForm()
}

// SupportsTerminal is the nil-safe gate for the client terminal channel.
func (p InitializeParams) SupportsTerminal() bool {
	return p.ClientCapabilities != nil && p.ClientCapabilities.SupportsTerminal()
}

type InitializeResult struct {
	ProtocolVersion   int               `json:"protocolVersion"`
	AgentCapabilities AgentCapabilities `json:"agentCapabilities"`
}

// ProtocolVersion is the newest ACP protocol major version seek implements.
const ProtocolVersion = 1

// supportedVersions is every protocol version seek can actually speak,
// newest first. One row today; the list exists so negotiation stays a
// lookup rather than an if-chain when a v2 lands.
var supportedVersions = []int{1}

// NegotiateVersion returns the requested version if supported, else the latest
// one seek speaks, per the ACP spec; ok=false when requested is absent or
// non-positive, and the caller answers ProtocolVersion.
func NegotiateVersion(requested int) (version int, ok bool) {
	best := 0
	for _, v := range supportedVersions {
		if v <= requested && v > best {
			best = v
		}
	}
	if best == 0 {
		return ProtocolVersion, false
	}
	return best, true
}

type AgentCapabilities struct {
	LoadSession bool `json:"loadSession"`
	// SessionCapabilities advertises session-lifecycle extras. A pointer: in
	// the schema presence ({}) means supported.
	SessionCapabilities *SessionCapabilities `json:"sessionCapabilities,omitempty"`
	// PromptCapabilities tells the client what content types a session/prompt
	// may carry.
	PromptCapabilities PromptCapabilities `json:"promptCapabilities"`
	// MCPCapabilities declares the non-stdio MCP transports; the schema
	// defaults to false and clients filter on it, so http must be stated.
	MCPCapabilities MCPCapabilities `json:"mcpCapabilities"`
}

// MCPCapabilities is ACP's McpCapabilities. SSE (the deprecated
// HTTP+SSE MCP transport) is not spoken, so it stays false and omitted.
type MCPCapabilities struct {
	HTTP bool `json:"http,omitempty"`
	SSE  bool `json:"sse,omitempty"`
}

// SessionCapabilities is the ACP sessionCapabilities object. list and
// close are served; session/delete is not (deleting transcripts is a
// TUI/filesystem action, and advertising it would invite a client to
// yank history the store still references — close frees memory only,
// see close.go).
type SessionCapabilities struct {
	// List is `sessionCapabilities.list`: nil = not advertised;
	// non-nil (an empty object on the wire) = session/list is served.
	List *SessionListCapabilities `json:"list,omitempty"`
	// Close is `sessionCapabilities.close`: nil = not advertised;
	// non-nil ({} on the wire) = session/close is served and frees the
	// in-memory session entry (close.go, card c_qi3l36). Paseo gates
	// its closeLoadedSession on exactly this field.
	Close *SessionCloseCapabilities `json:"close,omitempty"`
}

// SessionListCapabilities is the ACP schema's list sub-capability —
// an intentionally EMPTY object (its only schema occupant is _meta,
// which seek does not use). Presence on the wire is the advertisement.
type SessionListCapabilities struct{}

// PromptCapabilities is the subset of ACP prompt content types seek
// accepts beyond the spec baseline (text + resource_link, which every
// agent MUST take — no flag exists for them; see resource.go). Audio is
// not declared. Image IS declared: an image content block is always
// accepted; what it becomes is decided per turn — native attach on a
// vision model, an in-band switch-model note otherwise (cmd/seek's
// visionRouter). EmbeddedContext is declared: a `resource` block's text
// is inlined as a <context type="file"> paragraph (capped), so an
// editor sends the @-mentioned file's contents instead of a bare link.
type PromptCapabilities struct {
	Image           bool `json:"image,omitempty"`
	EmbeddedContext bool `json:"embeddedContext,omitempty"`
}

type NewSessionParams struct {
	Cwd string `json:"cwd"`
	// MCPServers is the client's MCP roster for this session.
	MCPServers []MCPServer `json:"mcpServers,omitempty"`
}

// LoadSessionParams is session/load's request. MCPServers is honoured as on
// session/new; AdditionalDirectories is ignored.
type LoadSessionParams struct {
	SessionID             string      `json:"sessionId"`
	Cwd                   string      `json:"cwd"`
	MCPServers            []MCPServer `json:"mcpServers,omitempty"`
	AdditionalDirectories []string    `json:"additionalDirectories,omitempty"`
}

// LoadSessionResult is session/load's response.
type LoadSessionResult struct {
	ConfigOptions []ConfigOption    `json:"configOptions,omitempty"`
	Modes         *SessionModeState `json:"modes,omitempty"`
}

// ListSessionsParams is session/list's request. Cursor is not decoded:
// everything is returned in one page.
type ListSessionsParams struct {
	Cwd string `json:"cwd,omitempty"`
}

// ListSessionsResult is session/list's response; Sessions must be an array,
// never null.
type ListSessionsResult struct {
	Sessions []SessionSummary `json:"sessions"`
}

// SessionSummary is one entry of session/list's response.
type SessionSummary struct {
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd"`
	Title     string `json:"title,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

type NewSessionResult struct {
	SessionID string `json:"sessionId"`
	// ConfigOptions is the session's config menu (model selector); nil means
	// clients show none.
	ConfigOptions []ConfigOption `json:"configOptions"`
	// Modes advertises session modes; nil means no mode support.
	Modes *SessionModeState `json:"modes,omitempty"`
}

// ConfigOption is one entry of the session config menu; only the select
// variant is served.
type ConfigOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Category is UX-only metadata ("model" groups it with model pickers
	// in client UIs; the zcode bridge uses the same category string).
	Category string `json:"category,omitempty"`
	// Description is the schema's optional per-option help text. Empty
	// is omitted, so the model select's bytes are unchanged by it.
	Description  string               `json:"description,omitempty"`
	Type         string               `json:"type"` // "select"
	CurrentValue string               `json:"currentValue"`
	Options      []ConfigSelectOption `json:"options"`
}

// ConfigSelectOption is one selectable value of a select-type
// ConfigOption. Value is the wire id echoed back by the client in
// session/set_config_option; Name is the human label.
type ConfigSelectOption struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Meta is the schema's `_meta`; {"supportsReasoningEffort": false} is the
	// exact key Paseo reads to hide its thinking picker.
	Meta map[string]any `json:"_meta,omitempty"`
}

// SetConfigOptionParams is the request for a picked config value: a bare
// string with no "type" field, "<provider>:<model>" for models.
type SetConfigOptionParams struct {
	SessionID string `json:"sessionId"`
	ConfigID  string `json:"configId"`
	Value     string `json:"value"`
}

// SetConfigOptionResult must carry the full option set; the schema requires it
// and clients re-render from it.
type SetConfigOptionResult struct {
	ConfigOptions []ConfigOption `json:"configOptions"`
}

type ContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	// URI, Name and Title are a resource_link block's fields.
	URI   string `json:"uri,omitempty"`
	Name  string `json:"name,omitempty"`
	Title string `json:"title,omitempty"`
	// Resource is a `resource` block's payload: text or blob contents.
	Resource *ResourceContents `json:"resource,omitempty"`
}

// ResourceContents is the ACP EmbeddedResourceResource union flattened:
// TextResourceContents {uri, text, mimeType?} or BlobResourceContents
// {uri, blob, mimeType?}. A non-empty Blob selects the blob variant.
type ResourceContents struct {
	URI      string `json:"uri"`
	Text     string `json:"text,omitempty"`
	Blob     string `json:"blob,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

type PromptParams struct {
	SessionID string         `json:"sessionId"`
	Prompt    []ContentBlock `json:"prompt"`
}

// ImageBlocks returns the prompt's image blocks in order. The prompt path uses
// Segments instead, which keeps their position among text.
func (p PromptParams) ImageBlocks() []ContentBlock {
	var out []ContentBlock
	for _, c := range p.Prompt {
		if c.Type == "image" && c.Data != "" {
			out = append(out, c)
		}
	}
	return out
}

// Segment is one ordered piece of a session/prompt, preserving the order of
// text and image blocks.
type Segment struct {
	Text  string
	Image *ContentBlock
	// Embedded marks Text as inlined file contents, not user prose: consumers
	// must not scan it for document references.
	Embedded bool
}

// Segments walks the prompt in wire order; file:// URIs inside cwd render
// relative.
func (p PromptParams) Segments(cwd string) []Segment {
	var out []Segment
	budget := maxEmbeddedTotalBytes
	for i := range p.Prompt {
		c := &p.Prompt[i]
		switch c.Type {
		case "text":
			if c.Text != "" {
				out = append(out, Segment{Text: c.Text})
			}
		case "image":
			// A payload-less image block carries nothing to decode; dropping
			// it here keeps the consumer from having to re-check.
			if c.Data != "" {
				out = append(out, Segment{Image: c})
			}
		case "resource_link":
			out = append(out, Segment{Text: renderLink(c, cwd)})
		case "resource":
			out = append(out, renderResource(c, cwd, &budget))
		default:
			out = append(out, Segment{Text: unsupportedNote(c.Type)})
		}
	}
	return out
}

type PromptResult struct {
	// StopReason is the spec's session/prompt stop reason; internal errors use
	// the JSON-RPC error response instead.
	StopReason string `json:"stopReason"`
}

// SessionUpdate is the payload of a session/update notification (agent →
// client) carrying a streamed chunk / tool call / plan. Update is the
// opaque ACP update object; the Backend builds it.
type SessionUpdate struct {
	SessionID string `json:"sessionId"`
	Update    any    `json:"update"`
}

// Backend is seek's agent behind the protocol. Implemented by the
// cmd/seek adapter (M-P.2); faked in tests.
type Backend interface {
	Initialize(p InitializeParams) InitializeResult
	NewSession(p NewSessionParams) (NewSessionResult, error)
	// LoadSession resumes a conversation, replaying the whole history through
	// send as the schema requires.
	LoadSession(p LoadSessionParams, send func(SessionUpdate)) (LoadSessionResult, error)
	// ListSessions enumerates resumable transcripts. Read-only, so it may run
	// at any time.
	ListSessions(p ListSessionsParams) (ListSessionsResult, error)
	// Prompt runs one turn. It streams progress by calling send (each call
	// becomes a session/update notification) and returns when the turn
	// ends or ctx is cancelled.
	Prompt(ctx context.Context, p PromptParams, send func(SessionUpdate)) (PromptResult, error)
	// SetConfigOption applies a dropdown pick. Only called between turns, so
	// implementations may swap model/provider without locks.
	SetConfigOption(p SetConfigOptionParams) (SetConfigOptionResult, error)
}

// TurnInjector is an optional interface for a session/prompt arriving
// mid-turn: the text lands at the running turn's next inference boundary and
// send emits the termination frame. A non-nil error declines, and the prompt
// is rejected.
type TurnInjector interface {
	PromptDuringTurn(ctx context.Context, p PromptParams, send func(SessionUpdate)) (PromptResult, error)
}

// Server speaks ACP over r/w to a single client.
type Server struct {
	enc     *json.Encoder
	dec     *json.Decoder
	backend Backend

	mu sync.Mutex // serialises writes + guards cancels
	// cancels maps sessionID to its one in-flight turn. A pointer so
	// deregistration deletes only its own entry; deleting by key would erase
	// the next turn's cancel.
	cancels map[string]*turnReg

	// waiters is keyed by the string ids Call mints; callSeq is under mu too.
	waiters map[string]chan callResult
	callSeq int64
}

// callResult is one resolved agent→client call: the Result payload or the
// ending error.
type callResult struct {
	raw json.RawMessage
	err error
}

func NewServer(r io.Reader, w io.Writer, b Backend) *Server {
	return &Server{
		enc:     json.NewEncoder(w),
		dec:     json.NewDecoder(r),
		backend: b,
		cancels: map[string]*turnReg{},
		waiters: map[string]chan callResult{},
	}
}

// Call errors; the permission asker treats all of them as deny.
var (
	// ErrCallTimeout: no reply within the caller's deadline. The client
	// may still be rendering the prompt — but the turn cannot block
	// forever on a decider that never comes.
	ErrCallTimeout = errors.New("acp: no reply from client (timeout)")
	// ErrDisconnected: the read loop exited (client closed stdio / Serve
	// ctx done) while the call was pending.
	ErrDisconnected = errors.New("acp: client disconnected")
	// ErrCallCancelled: caller's ctx was cancelled, or the client sent
	// $/cancel_request for this id.
	ErrCallCancelled = errors.New("acp: request cancelled")
)

// Call sends an agent→client request and blocks for the reply, returning the
// raw Result. Timeout, disconnect, cancellation and client errors all return
// an error.
func (s *Server) Call(ctx context.Context, method string, params any, timeout time.Duration) (json.RawMessage, error) {
	s.mu.Lock()
	s.callSeq++
	id := "p" + strconv.FormatInt(s.callSeq, 10)
	ch := make(chan callResult, 1)
	s.waiters[id] = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.waiters, id)
		s.mu.Unlock()
	}()

	s.mu.Lock()
	err := s.enc.Encode(struct {
		JSONRPC string `json:"jsonrpc"`
		ID      string `json:"id"`
		Method  string `json:"method"`
		Params  any    `json:"params"`
	}{"2.0", id, method, params})
	s.mu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("acp: send %s: %w", method, err)
	}

	if timeout <= 0 {
		timeout = time.Hour // caller said "wait forever"; still bounded
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ErrCallCancelled
	case <-timer.C:
		return nil, ErrCallTimeout
	case r := <-ch:
		return r.raw, r.err
	}
}

func (s *Server) deliverResponse(f *request) {
	var id string
	if err := json.Unmarshal(*f.ID, &id); err != nil {
		return
	}
	s.mu.Lock()
	ch, ok := s.waiters[id]
	if ok {
		delete(s.waiters, id)
	}
	s.mu.Unlock()
	if ok {
		if f.Error != nil {
			// Typed so callers can classify (the terminal lane's circuit
			// breaker keys on -32601 — see IsMethodNotFound).
			ch <- callResult{err: &ClientError{ID: id, Code: f.Error.Code, Message: f.Error.Message}}
		} else {
			ch <- callResult{raw: f.Result}
		}
	}
}

// cancelWaiter resolves one pending Call as ErrCallCancelled ($/
// cancel_request). Ids arrive as raw JSON (string or number); the string
// form is what Call mints, anything else matches nothing by design.
func (s *Server) cancelWaiter(rawID json.RawMessage) {
	var id string
	if err := json.Unmarshal(rawID, &id); err != nil {
		return
	}
	s.mu.Lock()
	ch, ok := s.waiters[id]
	if ok {
		delete(s.waiters, id)
	}
	s.mu.Unlock()
	if ok {
		ch <- callResult{err: ErrCallCancelled}
	}
}

// failWaiters resolves every pending Call as disconnected on read-loop exit,
// so turns blocked in an askFn unwind instead of hanging.
func (s *Server) failWaiters() {
	s.mu.Lock()
	pending := s.waiters
	s.waiters = map[string]chan callResult{}
	s.mu.Unlock()
	for _, ch := range pending {
		ch <- callResult{err: ErrDisconnected}
	}
}

// Serve runs the read loop until EOF or ctx is done. Prompts run in their own
// goroutine so session/cancel can interrupt them.
func (s *Server) Serve(ctx context.Context) error {
	defer s.failWaiters()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var req request
		if err := s.dec.Decode(&req); err != nil {
			if err == io.EOF {
				return nil // client closed — clean shutdown
			}
			return err
		}
		if req.Method == "" {
			if req.ID != nil {
				s.deliverResponse(&req)
			}
			continue // no method + no id: junk, ignore
		}
		s.dispatch(ctx, req)
	}
}

func (s *Server) dispatch(ctx context.Context, req request) {
	switch req.Method {
	case "initialize":
		var p InitializeParams
		_ = json.Unmarshal(req.Params, &p)
		s.reply(req.ID, s.backend.Initialize(p))
	case "session/new":
		var p NewSessionParams
		// Decode errors are deliberately ignored: a malformed mcpServers
		// element yields no roster, not a protocol error.
		_ = json.Unmarshal(req.Params, &p)
		// Registering MCP tools mutates a registry a running turn reads, so a
		// roster is only accepted between turns.
		if len(p.MCPServers) > 0 {
			busy := s.anyBusy()
			if busy {
				s.replyErr(req.ID, -32000, "session/new rejected: a prompt is in flight (attach MCP servers between turns)")
				return
			}
		}
		res, err := s.backend.NewSession(p)
		if err != nil {
			s.replyErr(req.ID, -32000, err.Error())
			return
		}
		s.reply(req.ID, res)
		s.sessionStarted(res.SessionID)
	case "session/load":
		// session/load writes all replay notifications before the result
		// frame. Rejected while a turn runs, because it resets the agent's
		// history.
		busy := s.anyBusy()
		if busy {
			s.replyErr(req.ID, -32000, "session/load rejected: a prompt is in flight (load between turns)")
			return
		}
		var p LoadSessionParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			s.replyErr(req.ID, -32602, "bad load params: "+err.Error())
			return
		}
		send := func(u SessionUpdate) { s.notify("session/update", u) }
		res, err := s.backend.LoadSession(p, send)
		if err != nil {
			// -32000 (server error) rather than -32601: the method IS
			// handled; the requested session is what failed. Clients
			// distinguish "capability missing" from "load refused".
			s.replyErr(req.ID, -32000, err.Error())
			return
		}
		s.reply(req.ID, res)
		s.sessionStarted(p.SessionID)
	case "session/list":
		// Read-only inventory, inline in the read loop like
		// session/new: no cancellation, no locks, safe beside a
		// running prompt (it snapshots store state, touches nothing).
		var p ListSessionsParams
		if len(req.Params) > 0 {
			if err := json.Unmarshal(req.Params, &p); err != nil {
				s.replyErr(req.ID, -32602, "bad list params: "+err.Error())
				return
			}
		}
		res, err := s.backend.ListSessions(p)
		if err != nil {
			// -32000 not -32601, same distinction as session/load:
			// the method is served, the listing is what failed.
			s.replyErr(req.ID, -32000, err.Error())
			return
		}
		s.reply(req.ID, res)
	case "session/prompt":
		// Cancel registration happens synchronously before the goroutine
		// spawns, so a later dispatch sees this prompt. A second prompt for
		// the session must never overwrite the entry: it is injected or
		// rejected.
		var p PromptParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			s.replyErr(req.ID, -32602, "bad prompt params: "+err.Error())
			return
		}
		if s.busy(p.SessionID) {
			if inj, ok := s.backend.(TurnInjector); ok {
				// context.WithoutCancel: the injection belongs to the running
				// turn, so a transport shutdown must not drop accepted text.
				if res, err := inj.PromptDuringTurn(context.WithoutCancel(ctx), p, func(u SessionUpdate) { s.notify("session/update", u) }); err == nil {
					s.reply(req.ID, res) // the backend already emitted its termination frame
					return
				}
				// A declined injection falls through to the rejection below
				// rather than being silently swallowed.
			}
			s.replyErr(req.ID, -32000, "prompt rejected: a turn is in flight for this session (send between turns)")
			return
		}
		pctx, cancel := context.WithCancel(ctx)
		reg := &turnReg{cancel: cancel}
		s.mu.Lock()
		s.cancels[p.SessionID] = reg
		s.mu.Unlock()
		go s.handlePrompt(pctx, req, p, reg)
	case "session/set_config_option":
		var p SetConfigOptionParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			// Only the select variant is served (see SetConfigOptionParams)
			// — a boolean payload (type:"boolean", value:true) fails here,
			// loudly, instead of being half-applied.
			s.replyErr(req.ID, -32602, "bad config option params: "+err.Error())
			return
		}
		// Model/provider swaps are between turns only; checked under mu.
		busy := s.anyBusy()
		if busy {
			s.replyErr(req.ID, -32000, "config change rejected: a prompt is in flight (switch models / effort between turns)")
			return
		}
		res, err := s.backend.SetConfigOption(p)
		if err != nil {
			s.replyErr(req.ID, -32000, err.Error())
			return
		}
		s.reply(req.ID, res)
	case "session/set_mode":
		// Mode switches are between turns only: SetMode flips the shared
		// permission workflow, which an in-flight turn's gate checks would
		// race.
		var p SetModeParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			s.replyErr(req.ID, -32602, "bad set_mode params: "+err.Error())
			return
		}
		sw, ok := s.backend.(ModeSwitcher)
		if !ok {
			// Backend without mode support: the standard unknown-method
			// answer, not a server error — clients treat it as "this
			// agent has no modes" and hide their switcher.
			s.replyErr(req.ID, -32601, "method not handled: session/set_mode (no session modes)")
			return
		}
		busy := s.anyBusy()
		if busy {
			s.replyErr(req.ID, -32000, "mode change rejected: a prompt is in flight (switch modes between turns)")
			return
		}
		if err := sw.SetMode(p); err != nil {
			s.replyErr(req.ID, -32000, err.Error())
			return
		}
		// The response itself carries no mode info (schema: _meta only),
		// so the current_mode_update notification is the client's ONLY
		// confirmation — sent before the response, same notifications-
		// then-result ordering session/load uses.
		s.notify("session/update", SessionUpdate{
			SessionID: p.SessionID,
			Update:    CurrentModeUpdate{SessionUpdate: "current_mode_update", CurrentModeID: p.ModeID},
		})
		s.reply(req.ID, struct{}{})
	case "session/close":
		// Frees the agent-side session entry (close.go, card c_qi3l36).
		// Between turns only: closing while a prompt runs would pull the
		// session state out from under the turn — same rule and same
		// -32000 answer as session/load / set_mode / set_config_option
		// (any session's turn: the machine is shared).
		//
		// The response is the schema's empty object: CloseSessionResponse
		// carries _meta only, so `{}` is the whole payload. An id the
		// backend does not know is -32000 ("unknown session"), the same
		// distinction session/load draws between "method missing" and
		// "that session failed".
		var p CloseSessionParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			s.replyErr(req.ID, -32602, "bad close params: "+err.Error())
			return
		}
		cl, ok := s.backend.(SessionCloser)
		if !ok {
			// Backend without close support: the standard unknown-method
			// answer, not a server error — the same arm as set_mode.
			s.replyErr(req.ID, -32601, "method not handled: session/close (no session close support)")
			return
		}
		if s.anyBusy() {
			s.replyErr(req.ID, -32000, "session/close rejected: a prompt is in flight (close between turns)")
			return
		}
		if err := cl.CloseSession(p); err != nil {
			s.replyErr(req.ID, -32000, err.Error())
			return
		}
		s.reply(req.ID, struct{}{})
	case "session/cancel":
		var p struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(req.Params, &p)
		s.cancelSession(p.SessionID)
	case "$/cancel_request":
		// JSON-RPC extension ACP inherits (protocol-router names it):
		// the client withdrawing one of OUR pending requests — e.g. the
		// user closed the permission prompt. Params carry the echoed id.
		// A notification (no reply id), so cancelWaiter just fails the
		// waiter; the pending Call returns ErrCallCancelled → deny.
		var p struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if len(p.ID) > 0 {
			s.cancelWaiter(p.ID)
		}
	default:
		// Unknown method: error if it's a request, ignore if a notification.
		if req.ID != nil {
			s.replyErr(req.ID, -32601, "method not handled: "+req.Method)
		}
	}
}

// Runs inline after the response frame, so its notifications land strictly
// after the result that introduced the session id.
func (s *Server) sessionStarted(sessionID string) {
	if st, ok := s.backend.(SessionStarter); ok && sessionID != "" {
		st.SessionStarted(sessionID, func(u SessionUpdate) { s.notify("session/update", u) })
	}
}

// handlePrompt is the prompt goroutine body. Params were parsed and the
// cancel registered synchronously in dispatch (see the race note there);
// this func owns the turn itself plus deregistration.
func (s *Server) handlePrompt(ctx context.Context, req request, p PromptParams, reg *turnReg) {
	defer func() {
		s.mu.Lock()
		// Deregister only our own registration: deleting by key would erase a
		// newer turn's cancel.
		if s.cancels[p.SessionID] == reg {
			delete(s.cancels, p.SessionID)
		}
		s.mu.Unlock()
		reg.cancel()
	}()

	send := func(u SessionUpdate) { s.notify("session/update", u) }
	res, err := s.backend.Prompt(ctx, p, send)
	if err != nil {
		if ctx.Err() != nil {
			s.reply(req.ID, PromptResult{StopReason: "cancelled"})
			return
		}
		s.replyErr(req.ID, -32000, err.Error())
		return
	}
	s.reply(req.ID, res)
}

// busy reports whether a turn is in flight for a session — the same
// probe set_config_option / set_mode / session/new make, now also the
// gate for a second session/prompt (c_n3hdal).
func (s *Server) busy(sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.cancels[sessionID]
	return ok
}

// anyBusy reports whether ANY session has a turn in flight — the probe
// the between-turns methods (load, set_config_option, set_mode, MCP
// attach) share.
func (s *Server) anyBusy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.cancels) > 0
}

// turnReg is one in-flight turn's registration; pointer identity lets a
// finishing turn delete only its own entry.
type turnReg struct{ cancel context.CancelFunc }

func (s *Server) cancelSession(id string) {
	s.mu.Lock()
	reg := s.cancels[id]
	s.mu.Unlock()
	if reg != nil {
		reg.cancel()
	}
}

// reply / replyErr / notify all write under mu so an async prompt's
// notifications never interleave with another message mid-encode.
func (s *Server) reply(id *json.RawMessage, result any) {
	if id == nil {
		return // can't reply to a notification
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.enc.Encode(struct {
		JSONRPC string           `json:"jsonrpc"`
		ID      *json.RawMessage `json:"id"`
		Result  any              `json:"result"`
	}{"2.0", id, result})
}

func (s *Server) replyErr(id *json.RawMessage, code int, msg string) {
	if id == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.enc.Encode(struct {
		JSONRPC string           `json:"jsonrpc"`
		ID      *json.RawMessage `json:"id"`
		Error   rpcError         `json:"error"`
	}{"2.0", id, rpcError{Code: code, Message: msg}})
}

func (s *Server) notify(method string, params any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.enc.Encode(struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  any    `json:"params"`
	}{"2.0", method, params})
}

// PromptText joins the text blocks for text-only consumers; prompts enter seek
// through Segments, which keeps block order.
func (p PromptParams) PromptText() string {
	var b []byte
	for i, c := range p.Prompt {
		if c.Type == "text" && c.Text != "" {
			if i > 0 && len(b) > 0 {
				b = append(b, '\n')
			}
			b = append(b, c.Text...)
		}
	}
	return string(b)
}
