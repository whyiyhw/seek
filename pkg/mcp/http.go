package mcp

// Streamable HTTP transport (MCP spec 2025-03-26 / 2025-06-18 "Streamable
// HTTP"): every client→server message is one POST of a JSON-RPC body; the
// server answers a REQUEST with either a single application/json body or
// a text/event-stream whose events carry the response (possibly preceded
// by server notifications/requests), and answers a NOTIFICATION with 202.
//
// Scope is the client half seek needs to call tools — initialize,
// tools/list, tools/call:
//
//   - Mcp-Session-Id: captured from any response, echoed on every later
//     request, and DELETEd on Close (stateless servers — Paseo's agent
//     endpoint is one — never mint one, so the header is simply absent).
//   - MCP-Protocol-Version: sent on every request after initialize with
//     the version the server negotiated.
//   - The optional server→client GET stream and SSE resumption
//     (Last-Event-ID) are NOT implemented: tool calls never depend on
//     them, and a server must keep working without them.
//
// Header VALUES are credentials (Paseo's is a bearer token) — no error
// or log line built here ever contains one, and redirects are refused so
// a 30x cannot carry them to another origin.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// HTTPProtocolVersion is what an HTTP client asks for at initialize.
// Streamable HTTP itself first appears in 2025-03-26, so the stdio
// client's 2024-11-05 would be a lie on this transport; 2025-06-18 is the
// revision that makes the MCP-Protocol-Version header mandatory, which
// this transport sends. The server may answer with an older version —
// whatever it answers is what the header carries afterwards.
const HTTPProtocolVersion = "2025-06-18"

// Transport defaults. Exported so callers can reason about worst-case
// stalls (the ACP lane connects synchronously inside session/new).
const (
	// DefaultHTTPHandshakeTimeout bounds initialize and tools/list: a
	// server that accepts the TCP connection but never answers must not
	// wedge session/new.
	DefaultHTTPHandshakeTimeout = 15 * time.Second
	// DefaultHTTPCallTimeout bounds one tools/call. Generous: MCP tools
	// legitimately run long (builds, searches); ctx still cancels sooner.
	DefaultHTTPCallTimeout = 10 * time.Minute
	// DefaultHTTPMaxMessage caps one JSON body or one SSE event. A
	// response past it is an error, not a truncated result.
	DefaultHTTPMaxMessage = 8 << 20
)

// errBodySnippet bounds how much of a non-2xx body lands in an error.
const errBodySnippet = 256

// Header is one HTTP header sent on every request to the server. Order
// is preserved; a repeated name adds a second value.
type Header struct {
	Name  string
	Value string
}

// HTTPConfig specifies a Streamable HTTP MCP server.
type HTTPConfig struct {
	// URL is the MCP endpoint (http or https), used verbatim — query
	// included (Paseo routes the caller agent through ?callerAgentId=).
	URL string
	// Headers are sent on every request (auth lives here). Values are
	// never logged.
	Headers []Header
	// HandshakeTimeout bounds initialize / tools/list / notifications;
	// 0 = DefaultHTTPHandshakeTimeout.
	HandshakeTimeout time.Duration
	// CallTimeout bounds one tools/call; 0 = DefaultHTTPCallTimeout.
	CallTimeout time.Duration
	// MaxMessage caps one response message in bytes; 0 =
	// DefaultHTTPMaxMessage.
	MaxMessage int64
	// HTTPClient overrides the client (tests). Its CheckRedirect is
	// ignored: redirects are always refused (see package note).
	HTTPClient *http.Client
}

// httpTransport is the per-server state of the HTTP client.
type httpTransport struct {
	url       string
	redacted  string // scheme://host/path — safe for error text
	headers   []Header
	client    *http.Client
	handshake time.Duration
	call      time.Duration
	maxMsg    int64

	mu        sync.Mutex
	sessionID string
	protocol  string // negotiated; "" until initialize answered
	closed    bool
}

// NewHTTPClient returns a Client speaking Streamable HTTP to cfg.URL. No
// network traffic happens here — Initialize is the first request.
func NewHTTPClient(cfg HTTPConfig) (*Client, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("mcp: http: invalid url")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("mcp: http: url scheme %q is not http/https", u.Scheme)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("mcp: http: url has no host")
	}
	for _, h := range cfg.Headers {
		if !validHeaderName(h.Name) {
			// The NAME is safe to print; the value never is.
			return nil, fmt.Errorf("mcp: http: invalid header name %q", h.Name)
		}
		if strings.ContainsAny(h.Value, "\r\n\x00") {
			return nil, fmt.Errorf("mcp: http: header %q has an invalid value", h.Name)
		}
	}
	t := &httpTransport{
		url:       cfg.URL,
		redacted:  u.Scheme + "://" + u.Host + u.Path,
		headers:   append([]Header(nil), cfg.Headers...),
		handshake: cfg.HandshakeTimeout,
		call:      cfg.CallTimeout,
		maxMsg:    cfg.MaxMessage,
	}
	if t.handshake <= 0 {
		t.handshake = DefaultHTTPHandshakeTimeout
	}
	if t.call <= 0 {
		t.call = DefaultHTTPCallTimeout
	}
	if t.maxMsg <= 0 {
		t.maxMsg = DefaultHTTPMaxMessage
	}
	base := cfg.HTTPClient
	if base == nil {
		// Own connection pool: Close's CloseIdleConnections must not
		// reach into the process-wide DefaultTransport other clients use.
		base = &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()}
	}
	c := *base // shallow copy: never mutate a caller's client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	t.client = &c
	return &Client{http: t}, nil
}

// validHeaderName reports whether s is an RFC 7230 token.
func validHeaderName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// wireMsg is any inbound JSON-RPC message on the HTTP transport. The id
// stays raw: a server→client REQUEST may carry a string id, which the
// stdio path's int64 response type would refuse to decode.
type wireMsg struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

func (t *httpTransport) timeoutFor(method string) time.Duration {
	if method == "tools/call" {
		return t.call
	}
	return t.handshake
}

// roundTrip sends one request (id != 0) or notification (id == 0) and,
// for a request, returns the matching result.
func (t *httpTransport) roundTrip(ctx context.Context, id int64, method string, params json.RawMessage) (json.RawMessage, error) {
	body, err := json.Marshal(request{JSONRPC: "2.0", ID: id, Method: method, Params: params})
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, t.timeoutFor(method))
	defer cancel()

	resp, err := t.post(ctx, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	t.captureSession(resp)

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, errBodySnippet))
		msg := strings.TrimSpace(string(snippet))
		if resp.StatusCode == http.StatusNotFound && t.session() != "" {
			msg = "session expired (server dropped Mcp-Session-Id); " + msg
		}
		return nil, fmt.Errorf("http %d from %s: %s", resp.StatusCode, t.redacted, msg)
	}
	if id == 0 {
		// Notification: 202 Accepted with no body is the spec answer;
		// any 2xx is fine and the body (if any) is not ours to read.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, t.maxMsg))
		return nil, nil
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	switch {
	case strings.HasPrefix(ct, "text/event-stream"):
		return t.readSSE(ctx, resp.Body, id)
	case strings.HasPrefix(ct, "application/json"), ct == "":
		return t.readJSON(ctx, resp.Body, id)
	default:
		return nil, fmt.Errorf("unexpected content-type %q from %s", ct, t.redacted)
	}
}

// post builds and sends one POST. Protocol headers are set AFTER the
// configured ones so a declared Accept/Content-Type cannot break framing.
func (t *httpTransport) post(ctx context.Context, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build request for %s", t.redacted)
	}
	t.applyHeaders(req)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, t.transportErr(ctx, err)
	}
	return resp, nil
}

// applyHeaders sets the configured headers plus session/protocol state.
func (t *httpTransport) applyHeaders(req *http.Request) {
	for _, h := range t.headers {
		if strings.EqualFold(h.Name, "Host") {
			req.Host = h.Value
			continue
		}
		req.Header.Add(h.Name, h.Value)
	}
	t.mu.Lock()
	sid, proto := t.sessionID, t.protocol
	t.mu.Unlock()
	if sid != "" {
		req.Header.Set("Mcp-Session-Id", sid)
	}
	if proto != "" {
		req.Header.Set("MCP-Protocol-Version", proto)
	}
}

// transportErr strips the URL (whose query may carry a token) from a
// net/http error and prefers the ctx's own error when it fired.
func (t *httpTransport) transportErr(ctx context.Context, err error) error {
	if cerr := ctx.Err(); cerr != nil {
		if errors.Is(cerr, context.DeadlineExceeded) {
			return fmt.Errorf("POST %s: timed out: %w", t.redacted, cerr)
		}
		return fmt.Errorf("POST %s: %w", t.redacted, cerr)
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return fmt.Errorf("POST %s: %w", t.redacted, err)
}

func (t *httpTransport) captureSession(resp *http.Response) {
	sid := resp.Header.Get("Mcp-Session-Id")
	if sid == "" {
		return
	}
	t.mu.Lock()
	if t.sessionID == "" {
		t.sessionID = sid
	}
	t.mu.Unlock()
}

func (t *httpTransport) session() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sessionID
}

func (t *httpTransport) setProtocol(v string) {
	t.mu.Lock()
	t.protocol = v
	t.mu.Unlock()
}

// readJSON decodes a single JSON body (or a batch array) and returns the
// result of the message whose id matches.
func (t *httpTransport) readJSON(ctx context.Context, r io.Reader, id int64) (json.RawMessage, error) {
	data, err := io.ReadAll(io.LimitReader(r, t.maxMsg+1))
	if err != nil {
		return nil, t.readErr(ctx, err)
	}
	if int64(len(data)) > t.maxMsg {
		return nil, fmt.Errorf("response from %s exceeds %d bytes", t.redacted, t.maxMsg)
	}
	msgs, err := decodeMessages(data)
	if err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	for _, m := range msgs {
		if matchID(m.ID, id) && m.Method == "" {
			return m.result()
		}
	}
	return nil, fmt.Errorf("response from %s carried no reply to request %d", t.redacted, id)
}

// readSSE scans an event stream until the event carrying the response to
// id arrives. Notifications and comments (keepalives) are skipped; a
// server→client request is answered (ping → {}, anything else → method
// not found) so a server blocked on it does not hold the call hostage —
// seek declares no client capabilities, so a well-behaved server only
// ever pings.
func (t *httpTransport) readSSE(ctx context.Context, r io.Reader, id int64) (json.RawMessage, error) {
	br := bufio.NewReader(r)
	var data bytes.Buffer
	hasData := false
	for {
		line, err := readLine(br, t.maxMsg)
		if err != nil {
			if errors.Is(err, errLineTooLong) {
				return nil, fmt.Errorf("event from %s exceeds %d bytes", t.redacted, t.maxMsg)
			}
			if errors.Is(err, io.EOF) {
				return nil, fmt.Errorf("event stream from %s closed before the reply to request %d: %w", t.redacted, id, io.ErrUnexpectedEOF)
			}
			return nil, t.readErr(ctx, err)
		}
		if line == "" { // dispatch
			if !hasData {
				continue
			}
			payload := bytes.TrimSpace(data.Bytes())
			data.Reset()
			hasData = false
			if len(payload) == 0 {
				continue // priming event (empty data) — resumability marker
			}
			msgs, err := decodeMessages(payload)
			if err != nil {
				return nil, fmt.Errorf("decode event: %w", err)
			}
			for _, m := range msgs {
				switch {
				case m.Method != "" && len(m.ID) > 0:
					t.answerServerRequest(ctx, m)
				case m.Method != "":
					// notification (progress, logging) — not ours to act on
				case matchID(m.ID, id):
					return m.result()
				}
			}
			continue
		}
		if line[0] == ':' {
			continue // comment / keepalive
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		if field != "data" {
			continue // event / id / retry: not needed without resumption
		}
		if hasData {
			data.WriteByte('\n')
		}
		data.WriteString(value)
		hasData = true
		if int64(data.Len()) > t.maxMsg {
			return nil, fmt.Errorf("event from %s exceeds %d bytes", t.redacted, t.maxMsg)
		}
	}
}

func (t *httpTransport) readErr(ctx context.Context, err error) error {
	if cerr := ctx.Err(); cerr != nil {
		if errors.Is(cerr, context.DeadlineExceeded) {
			return fmt.Errorf("read from %s: timed out: %w", t.redacted, cerr)
		}
		return fmt.Errorf("read from %s: %w", t.redacted, cerr)
	}
	return fmt.Errorf("read from %s: %w", t.redacted, err)
}

// answerServerRequest POSTs a reply to a request the server sent on a
// response stream. Best effort: a failure here surfaces as the original
// call's own timeout, never as a second error.
func (t *httpTransport) answerServerRequest(ctx context.Context, m wireMsg) {
	reply := map[string]any{"jsonrpc": "2.0", "id": m.ID}
	if m.Method == "ping" {
		reply["result"] = map[string]any{}
	} else {
		reply["error"] = map[string]any{"code": -32601, "message": "method not supported by client: " + m.Method}
	}
	body, err := json.Marshal(reply)
	if err != nil {
		return
	}
	resp, err := t.post(ctx, body)
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, errBodySnippet))
	resp.Body.Close()
}

// close DELETEs the session (if the server minted one) — the spec's
// polite teardown. Bounded and best effort; stateless servers answer 405.
func (t *httpTransport) close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	sid := t.sessionID
	t.mu.Unlock()
	if sid != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if req, err := http.NewRequestWithContext(ctx, http.MethodDelete, t.url, nil); err == nil {
			t.applyHeaders(req)
			if resp, err := t.client.Do(req); err == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, errBodySnippet))
				resp.Body.Close()
			}
		}
	}
	t.client.CloseIdleConnections()
}

func (m wireMsg) result() (json.RawMessage, error) {
	if m.Error != nil {
		return nil, fmt.Errorf("rpc error %d: %s", m.Error.Code, m.Error.Message)
	}
	return m.Result, nil
}

// decodeMessages accepts one JSON-RPC message or a batch array.
func decodeMessages(data []byte) ([]wireMsg, error) {
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '[' {
		var batch []wireMsg
		if err := json.Unmarshal(data, &batch); err != nil {
			return nil, err
		}
		return batch, nil
	}
	var m wireMsg
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return []wireMsg{m}, nil
}

// matchID reports whether a raw JSON id equals the numeric id we sent.
// A server echoing it as a string ("7") is tolerated.
func matchID(raw json.RawMessage, id int64) bool {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return false
	}
	s = strings.Trim(s, `"`)
	n, err := strconv.ParseInt(s, 10, 64)
	return err == nil && n == id
}

var errLineTooLong = errors.New("line too long")

// readLine returns one SSE line without its LF / CRLF terminator,
// refusing lines longer than max. (The SSE grammar also allows a bare CR;
// no MCP server SDK emits one, so it is not split on.) A stream that ends
// mid-line yields io.EOF — a truncated event is never dispatched.
func readLine(br *bufio.Reader, max int64) (string, error) {
	var buf []byte
	for {
		chunk, err := br.ReadSlice('\n')
		buf = append(buf, chunk...)
		if int64(len(buf)) > max+2 {
			return "", errLineTooLong
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return "", err
		}
		break
	}
	buf = bytes.TrimSuffix(buf, []byte("\n"))
	buf = bytes.TrimSuffix(buf, []byte("\r"))
	return string(buf), nil
}
