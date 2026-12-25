// Package acp implements the agent side of the Agent Client Protocol
// (ACP, agentclientprotocol.com) — the standard protocol Zed and other
// editors use to drive a coding agent (v7 柱 P). It lets seek run as
// `seek acp`, spoken to by any ACP client over stdio.
//
// Transport is JSON-RPC 2.0 over newline-delimited stdio (same shape as
// seek's MCP client, pkg/mcp — json.Encoder/Decoder, no Content-Length
// framing). This file is the transport + dispatch core (M-P.1): it owns
// the read loop, method routing, response/notification writing, per-
// session cancellation, AND the agent→client request lane (Call — the
// half JSON-RPC gives the server for free but ACP actually needs:
// session/request_permission, feature-acp.md backlog ①). The mapping to
// seek's agent (session/prompt → Agent.Prompt event stream) is injected
// as a Backend so this layer is testable with a fake (no real agent).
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

// --- JSON-RPC 2.0 envelope (newline-delimited) ----------------------

// request doubles as the inbound frame: a client message with Method set
// is a request/notification from the client; one with Method absent and
// ID present is a RESPONSE to an agent→client Call (Result/Error carry
// its payload). The two share one decoder, so the read loop peeks Method
// before routing.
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

// --- ACP method types (minimal subset for the handshake + prompt) ---

type InitializeParams struct {
	ProtocolVersion int `json:"protocolVersion"`
	// ClientCapabilities is what the CLIENT can do (schema:
	// InitializeRequest.clientCapabilities). seek reads exactly one thing
	// out of it — `elicitation.form`, the gate on whether the ask_user
	// lane can reach this human (see elicitation.go). Pointer so an
	// absent field marshals as absent (a client that declares nothing is
	// the common case) and so the nil-safe accessor below is the only way
	// to read it.
	ClientCapabilities *ClientCapabilities `json:"clientCapabilities,omitempty"`
}

// SupportsElicitationForm is the nil-safe gate the ACP lane reads to
// decide whether ask_user can reach this human (acp_askuser.go). A
// client that declares no capabilities answers false — the pre-existing
// behaviour.
func (p InitializeParams) SupportsElicitationForm() bool {
	return p.ClientCapabilities != nil && p.ClientCapabilities.SupportsElicitationForm()
}

// SupportsTerminal is the nil-safe gate for the client terminal channel
// (terminal.go). A client that declares no capabilities, or declares
// `terminal` without meaning it, answers false — and every bash call then
// runs locally, exactly as before this channel existed.
func (p InitializeParams) SupportsTerminal() bool {
	return p.ClientCapabilities != nil && p.ClientCapabilities.SupportsTerminal()
}

type InitializeResult struct {
	ProtocolVersion   int               `json:"protocolVersion"`
	AgentCapabilities AgentCapabilities `json:"agentCapabilities"`
}

// ProtocolVersion is the newest ACP protocol MAJOR version seek
// implements. ACP versions are a single integer, bumped only on breaking
// changes; capabilities carry everything else, so "we speak 1" is the
// whole story until the wire changes.
const ProtocolVersion = 1

// supportedVersions is every protocol version seek can actually speak,
// newest first. One row today; the list exists so negotiation stays a
// lookup rather than an if-chain when a v2 lands.
var supportedVersions = []int{1}

// NegotiateVersion answers initialize with the highest version BOTH
// sides speak that is not newer than what the client asked for — the
// ACP spec's own rule ("If the Agent supports the requested version, it
// MUST respond with the same version. Otherwise, the Agent MUST respond
// with the latest version it supports", i.e. the intersection, not an
// echo).
//
// requested == 0 / negative (field absent or a client bug — the spec
// says the request MUST carry it) has no intersection; ok is false and
// the caller answers ProtocolVersion, the pre-negotiation behaviour, so
// a sloppy client still gets a usable handshake instead of a dead one.
// A client that asked for something seek does NOT speak learns it from
// the response and is the side that closes the connection (spec: "If
// the Client does not support the version specified by the Agent … the
// Client SHOULD close the connection").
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
	// SessionCapabilities advertises the session-lifecycle extras
	// (sessionCapabilities.list → session/list). Pointer so the whole
	// object is omitted when nil — in the ACP schema these
	// sub-capabilities are OBJECTS where presence means "supported"
	// (supplying {} is the on-state); there is no boolean to set.
	// Same persistence gate as LoadSession at the call site.
	SessionCapabilities *SessionCapabilities `json:"sessionCapabilities,omitempty"`
	// PromptCapabilities tells the client what content types it may put in
	// a session/prompt. Advertising image lets editors (Zed) offer image
	// attachment; seek sends those natively to the multimodal lane
	// (feature-vision; M-P.5's OCR-to-text is long gone). Omitted when zero
	// so a text-only agent stays silent.
	PromptCapabilities PromptCapabilities `json:"promptCapabilities"`
	// MCPCapabilities declares which non-stdio McpServer variants
	// session/new may carry. The schema defaults both to false, and
	// clients filter on it (Paseo drops its own http "paseo" server only
	// when http === false), so http must be said out loud.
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
	// MCPServers is the client's MCP roster for this session (ACP schema
	// NewSessionRequest.mcpServers). seek connects its stdio and http
	// entries for the session's lifetime and registers their tools as
	// "mcp__<server>__<tool>" (backlog ⑦, internal/acp/mcp.go). Absent or
	// empty ⇒ exactly the pre-passthrough behaviour: no child processes,
	// no extra tools, no prompt bytes.
	MCPServers []MCPServer `json:"mcpServers,omitempty"`
}

// LoadSessionParams is session/load's request (ACP schema
// LoadSessionRequest). SessionID is the handle the agent minted at
// session/new — for seek that is the durable transcript id, because a
// resumable handle must outlive the process. Cwd is where the session
// runs; seek re-anchors both cwd conventions to it exactly as
// session/new does.
//
// MCPServers gets the same treatment as on session/new: resuming a
// conversation must not silently lose the tools the client declared for
// it (paseo re-sends the roster here). AdditionalDirectories stays
// decoded-and-ignored — multi-root sessions are still unsupported, and
// honouring half of them would be worse than ignoring all.
type LoadSessionParams struct {
	SessionID             string      `json:"sessionId"`
	Cwd                   string      `json:"cwd"`
	MCPServers            []MCPServer `json:"mcpServers,omitempty"`
	AdditionalDirectories []string    `json:"additionalDirectories,omitempty"`
}

// LoadSessionResult is session/load's response. Every field is optional
// in the schema; seek returns the config menu so the client's model
// dropdown reflects the RESUMED session rather than the process default,
// and the mode state so a plan-mode session resumes as plan (ACP·P2).
type LoadSessionResult struct {
	ConfigOptions []ConfigOption    `json:"configOptions,omitempty"`
	Modes         *SessionModeState `json:"modes,omitempty"`
}

// ListSessionsParams is session/list's request (ACP schema
// ListSessionsRequest). Cwd, when set, filters to sessions recorded
// with exactly that working directory (absolute path). Cursor is
// deliberately NOT decoded: seek returns the whole store in one page
// and never emits nextCursor, so a compliant client has no cursor to
// send — one arriving anyway is ignored (same leniency as unknown
// fields elsewhere; a page request re-listing everything is
// indistinguishable from page one for a single-page agent).
type ListSessionsParams struct {
	Cwd string `json:"cwd,omitempty"`
}

// ListSessionsResult is session/list's response (ACP schema
// ListSessionsResponse). Sessions is REQUIRED on the wire and must be
// an array, not null — an empty store answers `sessions: []`, never
// `{}` or `null` (JS clients render the array directly). nextCursor is
// omitted: everything is on one page.
type ListSessionsResult struct {
	Sessions []SessionSummary `json:"sessions"`
}

// SessionSummary is one entry of session/list's response (ACP schema
// SessionInfo). SessionID + Cwd are required by the schema; Title /
// UpdatedAt are optional (omitted when the transcript carries nothing
// usable). UpdatedAt is RFC3339/ISO 8601 UTC — "timestamp of last
// activity" is the session header's UpdatedAt.
type SessionSummary struct {
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd"`
	Title     string `json:"title,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

type NewSessionResult struct {
	SessionID string `json:"sessionId"`
	// ConfigOptions is the session-scoped configuration menu (model
	// selector). Non-nil ⇒ ACP clients (paseo) render a model dropdown
	// and may follow up with session/set_config_option; nil/null ⇒ the
	// client filters the session-configure capability and shows nothing
	// (the pre-C behaviour). Wire shape reverse-engineered from the
	// @agentclientprotocol/sdk schema + the zcode-acp-server reference
	// bridge; see SetConfigOptionParams for the switch direction.
	ConfigOptions []ConfigOption `json:"configOptions"`
	// Modes is the session-mode capability advertisement (ACP·P2,
	// backlog ④): non-nil ⇒ the client may render a mode switcher and
	// drive it with session/set_mode. Absent ⇒ no mode support (the
	// backend doesn't implement ModeSwitcher, or the lane has none).
	Modes *SessionModeState `json:"modes,omitempty"`
}

// ConfigOption is one entry of the session configuration menu carried on
// session/new (and echoed back, with an updated CurrentValue, on every
// session/set_config_option response). Schema: SessionConfigOption with
// the select variant flattened — id/name/description/category plus
// type:"select" with currentValue/options inlined on the same object.
// seek deliberately serves ONLY the select variant: the boolean variant
// (an on/off toggle) exists in the schema but nothing in seek needs it,
// and a client sending one would fail SetConfigOptionParams decoding
// (loud, by design) rather than half-work.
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
	// Meta is the schema's reserved `_meta`. seek sets it on model rows
	// only to say "this model takes no reasoning effort"
	// ({"supportsReasoningEffort": false}) — Paseo reads exactly that key
	// to hide its thinking picker per model (acp-agent.js
	// ACPModelReasoningSchema). nil is omitted.
	Meta map[string]any `json:"_meta,omitempty"`
}

// SetConfigOptionParams is the request the client sends when the user
// picks a value in the config dropdown. Schema: sessionId + configId +
// a value that is a BARE STRING for select-type options (no "type"
// field on the wire — the string variant is the default when type is
// absent). seek's multi-provider model menu encodes the choice as
// "<provider>:<model>" (e.g. "glm:glm-5.3"); the cmd/seek backend owns
// the parsing.
type SetConfigOptionParams struct {
	SessionID string `json:"sessionId"`
	ConfigID  string `json:"configId"`
	Value     string `json:"value"`
}

// SetConfigOptionResult must carry the FULL option set with the new
// CurrentValue — the schema marks configOptions required on this
// response, and clients re-render their dropdown from it (a partial
// echo would blank the menu).
type SetConfigOptionResult struct {
	ConfigOptions []ConfigOption `json:"configOptions"`
}

type ContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	// Data + MimeType carry an image block's bytes (type=="image"): Data is
	// base64, MimeType e.g. "image/png" — the ACP/MCP image block shape.
	// What happens to the bytes is the backend's call and depends on the
	// turn's model: a vision model gets them as a native image part, any
	// other model gets an in-band note instead and the bytes stay home
	// (cmd/seek's visionRouter).
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	// URI / Name / Title are a resource_link block's fields (ACP schema
	// ResourceLink; uri + name required, the rest optional — size,
	// description and annotations are not decoded, seek has no use for
	// them). MimeType above is shared with the link's optional mimeType.
	URI   string `json:"uri,omitempty"`
	Name  string `json:"name,omitempty"`
	Title string `json:"title,omitempty"`
	// Resource is a `resource` block's payload (ACP EmbeddedResource):
	// text contents OR blob contents. A block whose "resource" is not an
	// object fails the whole session/prompt decode with -32602 — loud,
	// not a silent drop.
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

// ImageBlocks returns the prompt's image content blocks (type=="image"
// with non-empty Data), in order — the "just the images" projection.
// NOTE: the prompt path deliberately does NOT use this (card c_4pczu3
// ④): pulling images out of the block list loses their position among
// the text blocks, so buildACPPromptText walks Segments instead. Keep
// this for callers that genuinely want only the images (tests, a
// protocol trace).
func (p PromptParams) ImageBlocks() []ContentBlock {
	var out []ContentBlock
	for _, c := range p.Prompt {
		if c.Type == "image" && c.Data != "" {
			out = append(out, c)
		}
	}
	return out
}

// Segment is one ordered piece of a session/prompt as the backend
// consumes it. Exactly one of Text / Image is meaningful: Text for a
// text block or a rendered resource block, Image for an image block
// (the pointer is into p.Prompt, so its Data / MimeType are the wire
// bytes verbatim) or an image-typed blob resource.
//
// Why this exists (M-P.5 / card c_4pczu3 ④): PromptText() flattens all
// text blocks into one string, which loses the ORDER relative to image
// blocks. A prompt like ["look at this", <image>, "and this too"] must
// reach the model with the image's marker BETWEEN the two sentences, so
// the consumer needs a view that keeps the sequence. Empty text and
// payload-less image blocks yield no segment (nothing to forward).
type Segment struct {
	Text  string
	Image *ContentBlock
	// Embedded marks Text as an inlined resource's contents (a
	// <context type="file"> block, resource.go). It is its own paragraph
	// — like an image marker — and it is the CLIENT's file content, not
	// user prose: consumers must not scan it for document references
	// (a README naming docs/spec.pdf must not upload that PDF).
	Embedded bool
}

// Segments walks the prompt in wire order, yielding every block as the
// backend should forward it. cwd is the session's working directory:
// file:// URIs inside it render relative ("" ⇒ always absolute).
//
//   - text / image: as sent.
//   - resource_link: a reference line ("@path", the TUI's @-mention
//     form) — never auto-read; the model has the read tool.
//   - resource (text): an Embedded <context type="file"> block, capped.
//   - resource (blob): image mimeTypes ride the image path; anything
//     else becomes a reference line (bytes are not inlined).
//   - anything else (audio, unknown): an in-band note naming the type,
//     so the model can tell the user instead of the block vanishing.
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
	// StopReason is the spec's session/prompt response enum (v1):
	// end_turn | max_tokens | refusal | cancelled (constants in
	// stopreason.go). Internal errors do not appear here — they ride
	// the JSON-RPC error response; the finer-grained classification
	// (silent_timeout / internal_error) and a readable detail live on
	// the _seek_turn_stop termination frame instead.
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
	// LoadSession resumes a previous conversation (session/load). It
	// replays the whole history to the client through send — the schema
	// asks for exactly that ("Stream the entire conversation history back
	// to the client via notifications") — and returns the session's
	// config menu so the client's dropdown reflects the RESUMED lane
	// rather than the process default.
	LoadSession(p LoadSessionParams, send func(SessionUpdate)) (LoadSessionResult, error)
	// ListSessions enumerates resumable transcripts (session/list).
	// Read-only: no anchoring, no agent mutation, no in-flight-turn
	// conflict — unlike load/set_config_option it may run any time.
	// Data source is the transcript store scan (same store session/load
	// reads), so a listed id is loadable by construction.
	ListSessions(p ListSessionsParams) (ListSessionsResult, error)
	// Prompt runs one turn. It streams progress by calling send (each call
	// becomes a session/update notification) and returns when the turn
	// ends or ctx is cancelled.
	Prompt(ctx context.Context, p PromptParams, send func(SessionUpdate)) (PromptResult, error)
	// SetConfigOption applies a dropdown pick (session/set_config_option).
	// The server only calls it between turns — a prompt in flight gets the
	// request rejected in dispatch — so implementations may swap turn-lane
	// state (the model/provider) without locks against concurrent turns.
	SetConfigOption(p SetConfigOptionParams) (SetConfigOptionResult, error)
}

// TurnInjector is the OPTIONAL sibling interface a backend implements to
// accept a session/prompt that arrives while that session already has a
// turn in flight (card c_c26s26). Without it, the transport rejects such
// a prompt between-turns (c_n3hdal) — correct, but it means the user's
// second message in an editor either cancels the running turn (the
// client's own choice) or fails, never "steers" it.
//
// The contract, in order:
//   - the text lands in the RUNNING turn at its next inference boundary
//     (pkg/agent.QueueUserMessage's semantics: after the current tool
//     batch's results are committed, never mid-generation) — this is the
//     same boundary TUI's /steer uses;
//   - send emits the termination frame the injector itself decides on
//     (acp.FrameStopInjected). The transport writes the response frame
//     right after this returns, so frame-before-response still holds;
//   - the returned PromptResult is what the client sees for THIS
//     session/prompt. The spec enum has no "injected" value, so the
//     honest answers are StopEndTurn (this prompt produced no turn of
//     its own) — the frame carries the finer classification.
//
// Returning a non-nil error DECLINES the injection (caps exceeded, the
// in-flight turn belongs to another session, the agent has no active
// round); dispatch then falls through to the between-turns rejection
// rather than queueing silently.
//
// Why a sibling interface and not a Backend method: every fake backend
// in tests keeps compiling, and a lane that has not opted in keeps the
// exact pre-existing wire behaviour (the optional-sibling rule in
// AGENTS.md).
type TurnInjector interface {
	PromptDuringTurn(ctx context.Context, p PromptParams, send func(SessionUpdate)) (PromptResult, error)
}

// Server speaks ACP over r/w to a single client.
type Server struct {
	enc     *json.Encoder
	dec     *json.Decoder
	backend Backend

	mu sync.Mutex // serialises writes + guards cancels
	// cancels maps sessionID → the registration of the ONE turn currently
	// in flight for that session. A second session/prompt for the same
	// session does NOT overwrite this entry (card c_n3hdal): it takes the
	// mid-turn path (TurnInjector) or the between-turns rejection. The
	// value is a pointer so the deregister step can delete only ITS OWN
	// registration — deleting by key alone let a finishing turn erase the
	// next turn's cancel (the turn then ran uncancellable).
	cancels map[string]*turnReg

	// Agent→client request lane (Call). waiters is keyed by the string
	// ids Call mints; a reply frame with a matching id resolves exactly
	// one waiter. callSeq is under mu too (ids must be unique even when
	// two turns ask concurrently).
	waiters map[string]chan callResult
	callSeq int64
}

// callResult is one resolved agent→client call: either the reply's
// Result payload, or the ending error (client JSON-RPC error, or a
// sentinel — ErrDisconnected / ErrCallCancelled — from the transport's
// own synthetic resolutions).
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

// Call errors — each names one way an agent→client request can end
// without a usable answer. The permission asker treats ALL of them as
// deny (feature-acp.md backlog ①: unanswered/disconnected defaults to
// deny, mirroring --approval-stdin's EOF posture).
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

// Call sends one agent→client JSON-RPC request and blocks for the reply
// (the transport half of session/request_permission). method is the wire
// method ("session/request_permission"); params marshals to its params.
// The reply's Result is returned raw — the caller owns decoding. Every
// non-reply ending (timeout, disconnect, cancellation, JSON-RPC error
// from the client — e.g. a headless driver that doesn't implement the
// method answering -32601) is an error; none of them block forever.
//
// Ids are minted here as strings ("p1", "p2", …): JSON-RPC allows
// string ids, the client echoes them verbatim, and strings keep the
// waiter map free of number/string dual keys.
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

// deliverResponse routes one client frame that carries an ID but no
// method (a reply to a Call) to its waiter. Unknown or unparsable ids
// are dropped: the agent only ever has its own Calls pending, so an
// unmatched reply is client noise, not a protocol event.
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

// failWaiters resolves every pending Call as disconnected. Called from
// the read loop's exit paths (EOF, decode error, Serve ctx done): the
// turn goroutines may be mid-tool inside an askFn, and denying them is
// what lets the process unwind instead of hanging on a dead client.
func (s *Server) failWaiters() {
	s.mu.Lock()
	pending := s.waiters
	s.waiters = map[string]chan callResult{}
	s.mu.Unlock()
	for _, ch := range pending {
		ch <- callResult{err: ErrDisconnected}
	}
}

// Serve runs the read loop until the client disconnects (EOF) or ctx is
// done. Each request is dispatched by method; prompts run in their own
// goroutine so session/cancel can interrupt them. Replies to agent→
// client Calls (id set, no method) are routed to their waiters here —
// the read loop is the only frame source, so it is the only deliverer.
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
		// Decode errors stay lenient here for the same reason they always
		// were: session/new's historical contract is "whatever parses, use
		// it" (a roster-less client must see zero change). A malformed
		// mcpServers element therefore yields no roster rather than a
		// protocol error — the same non-fatal posture as a server that
		// will not start.
		_ = json.Unmarshal(req.Params, &p)
		// A declared MCP roster registers tools, and the registry is read
		// by a running turn (and frozen after the first one) — so the
		// connect belongs to the between-turns window, exactly like
		// set_config_option's lane swap. A roster-less session/new keeps
		// its historical behaviour (re-anchor mid-turn is tolerated), so
		// clients that never send mcpServers see no change at all.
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
		// session/load is request/response like session/new, but it also
		// REPLAYS the transcript through session/update notifications
		// before the response — the schema's own words. Ordering is the
		// contract here: all replay notifications are written (under mu,
		// in order) before the result frame, so a client that renders
		// updates as they arrive shows the history and then accepts the
		// loaded session. Running it inline in the read loop is correct
		// because load is not interruptible and holds no lock the prompt
		// path needs; a prompt arriving later is serialised behind it.
		//
		// Loading WHILE a turn runs is rejected (same rule and same race
		// argument as set_config_option): load swaps the agent's whole
		// history via Reset, which would yank the floor out from under the
		// in-flight turn.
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
		// Parse + cancel registration happen SYNCHRONOUSLY here, before
		// the goroutine is spawned. That ordering is what makes the
		// set_config_option lane-swap below race-free: the read loop is
		// serial, so by the time a later dispatch runs, this prompt is
		// either visible in s.cancels (swap rejected) or its goroutine
		// was created after the swap completed — and the `go` statement
		// is a happens-before edge, so the turn is guaranteed to see the
		// swapped lane state. Registration used to live inside
		// handlePrompt; moving it here closed the spawn-to-register
		// window (feature-paseo-provider.md C).
		//
		// A SECOND prompt for a session that already has one in flight
		// (card c_n3hdal / c_c26s26) must never overwrite that entry:
		// the old code did, so the finishing turn's deregister deleted
		// the newcomer's cancel and session/cancel could no longer
		// reach the turn actually running. Two outcomes are legal —
		//
		//   - the backend opts into mid-turn injection (TurnInjector) and
		//     takes this text into the RUNNING turn: the prompt is
		//     answered immediately by the backend itself, no goroutine,
		//     no registration;
		//   - otherwise the second prompt is rejected between-turns, the
		//     same posture set_config_option / set_mode already take.
		//
		// The read loop is serial, so the "is one in flight" probe and
		// the registration below cannot interleave with another
		// dispatch's — no lock needs to span the injector call.
		var p PromptParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			s.replyErr(req.ID, -32602, "bad prompt params: "+err.Error())
			return
		}
		if s.busy(p.SessionID) {
			if inj, ok := s.backend.(TurnInjector); ok {
				// context.WithoutCancel: the injection targets the RUNNING
				// turn, whose own ctx is what cancels it. Inheriting the
				// transport's ctx here would let a shutdown race drop the
				// text after the injector accepted it.
				if res, err := inj.PromptDuringTurn(context.WithoutCancel(ctx), p, func(u SessionUpdate) { s.notify("session/update", u) }); err == nil {
					s.reply(req.ID, res) // the backend already emitted its termination frame
					return
				}
				// An injector that declines (cap exceeded, no live turn for
				// this session, cross-session mismatch) falls through to
				// the rejection below rather than queueing silently —
				// "silently swallowed" is the bug card c_n3hdal describes.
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
		// Model/provider swaps are between turns only: any prompt in
		// flight (its cancel is registered) rejects the switch. The check
		// is under mu for the same race argument as above — a prompt
		// registered after this point was spawned after dispatch returns,
		// hence sees the post-swap state by construction.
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
		// Mode switches are between turns — same rule and same race
		// argument as set_config_option above: SetMode flips the shared
		// permission workflow + the agent's mode label, which an
		// in-flight turn's gate checks would race. (The ACP schema
		// allows mode changes "at any point"; an error reply is how an
		// agent declines, and clients retry between turns.)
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

// sessionStarted runs the backend's optional post-response hook
// (SessionStarter) for a session the client now knows. Inline in the read
// loop, after the response frame: notifications it sends land strictly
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
		// Only deregister if the map still holds OUR registration. Deleting
		// by key unconditionally was the bug (c_n3hdal): a turn finishing
		// after a (formerly allowed) second prompt erased that newer
		// turn's cancel, leaving it uncancellable.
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

// turnReg is one in-flight turn's registration. The pointer identity
// (not the sessionID key) is what lets the finishing turn delete only
// its own entry: the old map-by-key deletion could erase a newer turn's
// cancel, after which session/cancel reached nothing.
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

// PromptText joins the text content blocks of a prompt — the text-only
// projection of an ACP prompt.
//
// It is NO LONGER the path a prompt takes into seek: buildACPPromptText
// consumes PromptParams.Segments so image markers and resource blocks
// keep their wire position (M-P.5 / card c_4pczu3 ④, c_u2urne).
// PromptText survives as the obvious accessor for text-only consumers
// (fake backends in tests, a protocol trace) — do not add image or
// resource handling here, it would have no place to put the block order.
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
