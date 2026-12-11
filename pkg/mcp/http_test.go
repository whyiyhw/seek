package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeHTTPServer is a minimal Streamable HTTP MCP server. mode picks the
// response framing for requests: "json" or "sse". It records every
// request's headers so tests can assert on what the client sent.
type fakeHTTPServer struct {
	t         *testing.T
	mode      string
	sessionID string // minted at initialize when non-empty

	mu      sync.Mutex
	headers []http.Header
	methods []string
	deletes int

	// sseWrite, when set, replaces the default SSE writer for requests.
	sseWrite func(w http.ResponseWriter, f http.Flusher, id json.RawMessage, result []byte)
	// intercept, when set, sees every POST body first; returning true
	// means it answered the request itself.
	intercept func(w http.ResponseWriter, r *http.Request, body []byte) bool
}

// newFakeHTTP starts the server AFTER opts run, so no field is written
// while a handler goroutine may read it.
func newFakeHTTP(t *testing.T, mode string, opts ...func(*fakeHTTPServer)) (*fakeHTTPServer, *httptest.Server) {
	t.Helper()
	f := &fakeHTTPServer{t: t, mode: mode}
	for _, o := range opts {
		o(f)
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeHTTPServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.headers = append(f.headers, r.Header.Clone())
	if r.Method == http.MethodDelete {
		f.deletes++
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		return
	}
	f.mu.Unlock()
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !strings.Contains(r.Header.Get("Accept"), "text/event-stream") || !strings.Contains(r.Header.Get("Accept"), "application/json") {
		w.WriteHeader(http.StatusNotAcceptable)
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	body, _ := io.ReadAll(r.Body)
	if f.intercept != nil && f.intercept(w, r, body) {
		return
	}
	if err := json.Unmarshal(body, &req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.methods = append(f.methods, req.Method)
	f.mu.Unlock()
	if req.Method != "initialize" && f.sessionID != "" && r.Header.Get("Mcp-Session-Id") != f.sessionID {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "missing session")
		return
	}
	if len(req.ID) == 0 { // notification
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var result any
	switch req.Method {
	case "initialize":
		if f.sessionID != "" {
			w.Header().Set("Mcp-Session-Id", f.sessionID)
		}
		result = map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "fake-http", "version": "1"},
		}
	case "tools/list":
		result = map[string]any{"tools": []map[string]any{
			{"name": "echo", "description": "echo", "inputSchema": map[string]any{"type": "object"}},
		}}
	case "tools/call":
		var p struct {
			Arguments map[string]any `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		result = map[string]any{"content": []map[string]any{{"type": "text", "text": fmt.Sprintf("echo:%v", p.Arguments["msg"])}}}
	default:
		result = map[string]any{}
	}
	raw, _ := json.Marshal(result)
	if f.mode == "json" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": json.RawMessage(raw)})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	fl, _ := w.(http.Flusher)
	if f.sseWrite != nil {
		f.sseWrite(w, fl, req.ID, raw)
		return
	}
	resp, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": json.RawMessage(raw)})
	fmt.Fprintf(w, "data: %s\n\n", resp)
}

func (f *fakeHTTPServer) seenHeaders() []http.Header {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]http.Header(nil), f.headers...)
}

func dialHTTP(t *testing.T, url string, mut func(*HTTPConfig)) *Client {
	t.Helper()
	cfg := HTTPConfig{URL: url, Headers: []Header{{Name: "Authorization", Value: "Bearer s3cret"}}}
	if mut != nil {
		mut(&cfg)
	}
	c, err := NewHTTPClient(cfg)
	if err != nil {
		t.Fatalf("NewHTTPClient: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func handshakeAndCall(t *testing.T, c *Client) {
	t.Helper()
	ctx := context.Background()
	if _, err := c.Initialize(ctx); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	tools, err := c.ListTools(ctx)
	if err != nil || len(tools) != 1 || tools[0].Name != "echo" {
		t.Fatalf("tools = %+v, %v", tools, err)
	}
	res, err := c.CallTool(ctx, "echo", map[string]any{"msg": "hi"})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if got := res.TextContent(); got != "echo:hi" {
		t.Fatalf("text = %q", got)
	}
}

func TestHTTP_JSONMode(t *testing.T) {
	_, srv := newFakeHTTP(t, "json")
	handshakeAndCall(t, dialHTTP(t, srv.URL, nil))
}

func TestHTTP_SSEMode(t *testing.T) {
	_, srv := newFakeHTTP(t, "sse")
	handshakeAndCall(t, dialHTTP(t, srv.URL, nil))
}

// The reply arrives after notifications, a keepalive comment, an empty
// priming event and a server→client ping, and is itself split across
// two data: lines and two flushed writes.
func TestHTTP_SSEInterleavedAndSplit(t *testing.T) {
	var pinged atomic.Int32
	_, srv := newFakeHTTP(t, "sse", func(f *fakeHTTPServer) {
		f.intercept = func(w http.ResponseWriter, r *http.Request, body []byte) bool {
			if strings.Contains(string(body), `"srv-1"`) && strings.Contains(string(body), `"result"`) {
				pinged.Add(1)
				w.WriteHeader(http.StatusAccepted)
				return true
			}
			return false
		}
		f.sseWrite = sseInterleaved
	})
	handshakeAndCall(t, dialHTTP(t, srv.URL, nil))
	if pinged.Load() == 0 {
		t.Fatal("server ping was never answered")
	}
}

func sseInterleaved(w http.ResponseWriter, fl http.Flusher, id json.RawMessage, result []byte) {
	io.WriteString(w, "id: 1\ndata: \n\n")
	io.WriteString(w, ": keepalive\n\n")
	io.WriteString(w, "event: message\r\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{}}\r\n\r\n")
	io.WriteString(w, "data: {\"jsonrpc\":\"2.0\",\"id\":\"srv-1\",\"method\":\"ping\"}\n\n")
	resp, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": json.RawMessage(result)})
	// Two data: lines, split at a token boundary (SSE joins them with
	// "\n", whitespace between JSON tokens but not inside a string)...
	half := strings.IndexByte(string(resp), ',') + 1
	io.WriteString(w, "data: "+string(resp[:half])+"\n")
	fl.Flush()
	time.Sleep(20 * time.Millisecond)
	// ...and the second line itself torn across two flushed writes.
	rest := "data: " + string(resp[half:]) + "\n\n"
	io.WriteString(w, rest[:len(rest)/2])
	fl.Flush()
	time.Sleep(20 * time.Millisecond)
	io.WriteString(w, rest[len(rest)/2:])
	fl.Flush()
}

func TestHTTP_SessionIDAndHeaders(t *testing.T) {
	f, srv := newFakeHTTP(t, "json", func(f *fakeHTTPServer) { f.sessionID = "sess-42" })
	c := dialHTTP(t, srv.URL+"/mcp?callerAgentId=a1", func(cfg *HTTPConfig) {
		cfg.Headers = append(cfg.Headers, Header{Name: "Accept", Value: "text/plain"}, Header{Name: "X-Extra", Value: "x"})
	})
	handshakeAndCall(t, c)
	_ = c.Close()
	hs := f.seenHeaders()
	if len(hs) < 5 {
		t.Fatalf("saw %d requests", len(hs))
	}
	for i, h := range hs {
		if h.Get("Authorization") != "Bearer s3cret" || h.Get("X-Extra") != "x" {
			t.Fatalf("request %d missing configured headers: %v", i, h)
		}
		if i == 0 {
			if h.Get("Mcp-Session-Id") != "" || h.Get("Mcp-Protocol-Version") != "" {
				t.Fatalf("initialize must carry neither session nor version: %v", h)
			}
			continue
		}
		if h.Get("Mcp-Session-Id") != "sess-42" {
			t.Fatalf("request %d: session id = %q", i, h.Get("Mcp-Session-Id"))
		}
		if h.Get("Mcp-Protocol-Version") != "2025-03-26" {
			t.Fatalf("request %d: protocol version = %q (want the negotiated one)", i, h.Get("Mcp-Protocol-Version"))
		}
	}
	f.mu.Lock()
	deletes := f.deletes
	f.mu.Unlock()
	if deletes != 1 {
		t.Fatalf("Close sent %d DELETEs, want 1", deletes)
	}
}

func TestHTTP_ErrorStatuses(t *testing.T) {
	for _, code := range []int{401, 404, 500, 503} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(code)
				io.WriteString(w, strings.Repeat("z", 4096))
			}))
			defer srv.Close()
			c := dialHTTP(t, srv.URL+"?tok=SECRETQUERY", nil)
			_, err := c.Initialize(context.Background())
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("http %d", code)) {
				t.Fatalf("err = %v", err)
			}
			if len(err.Error()) > 600 {
				t.Fatalf("error body not capped: %d bytes", len(err.Error()))
			}
			if strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "SECRETQUERY") {
				t.Fatalf("error leaks a credential: %v", err)
			}
		})
	}
}

func TestHTTP_RedirectRefused(t *testing.T) {
	var leaked atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			leaked.Add(1)
		}
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	_, err := dialHTTP(t, srv.URL, nil).Initialize(context.Background())
	if err == nil || !strings.Contains(err.Error(), "http 307") {
		t.Fatalf("err = %v", err)
	}
	if leaked.Load() != 0 {
		t.Fatal("redirect carried the Authorization header to another origin")
	}
}

func TestHTTP_MalformedJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{`)
	}))
	defer srv.Close()
	if _, err := dialHTTP(t, srv.URL, nil).Initialize(context.Background()); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("err = %v", err)
	}
}

func TestHTTP_MalformedSSEEvent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {not json\n\n")
	}))
	defer srv.Close()
	if _, err := dialHTTP(t, srv.URL, nil).Initialize(context.Background()); err == nil || !strings.Contains(err.Error(), "decode event") {
		t.Fatalf("err = %v", err)
	}
}

// The stream closes mid-event (no blank-line dispatch): the partial
// event must not be treated as a reply.
func TestHTTP_TruncatedSSE(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"jsonrpc":"2.0","id":1,"result":{}}`)
	}))
	defer srv.Close()
	_, err := dialHTTP(t, srv.URL, nil).Initialize(context.Background())
	if err == nil || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("err = %v", err)
	}
}

func TestHTTP_OversizedBodies(t *testing.T) {
	big := `{"jsonrpc":"2.0","id":1,"result":{"pad":"` + strings.Repeat("x", 4096) + `"}}`
	for _, mode := range []string{"json", "sse"} {
		t.Run(mode, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if mode == "json" {
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, big)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, "data: "+big+"\n\n")
			}))
			defer srv.Close()
			c := dialHTTP(t, srv.URL, func(cfg *HTTPConfig) { cfg.MaxMessage = 1024 })
			if _, err := c.Initialize(context.Background()); err == nil || !strings.Contains(err.Error(), "exceeds") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestHTTP_UnexpectedContentType(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<html>")
	}))
	defer srv.Close()
	if _, err := dialHTTP(t, srv.URL, nil).Initialize(context.Background()); err == nil || !strings.Contains(err.Error(), "content-type") {
		t.Fatalf("err = %v", err)
	}
}

func TestHTTP_RPCError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"nope"}}`)
	}))
	defer srv.Close()
	if _, err := dialHTTP(t, srv.URL, nil).Initialize(context.Background()); err == nil || !strings.Contains(err.Error(), "rpc error -32601: nope") {
		t.Fatalf("err = %v", err)
	}
}

// stallServer accepts the request and then sends nothing until the
// client gives up (or the test ends).
func stallServer(t *testing.T, sse bool) *httptest.Server {
	t.Helper()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sse {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			io.WriteString(w, ": keepalive\n\n")
			w.(http.Flusher).Flush()
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(func() { close(release); srv.Close() })
	return srv
}

func TestHTTP_ContextCancel(t *testing.T) {
	for _, sse := range []bool{false, true} {
		t.Run(fmt.Sprint("sse=", sse), func(t *testing.T) {
			srv := stallServer(t, sse)
			c := dialHTTP(t, srv.URL, nil)
			ctx, cancel := context.WithCancel(context.Background())
			go func() { time.Sleep(50 * time.Millisecond); cancel() }()
			start := time.Now()
			_, err := c.Initialize(ctx)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
			if time.Since(start) > 5*time.Second {
				t.Fatal("cancel did not interrupt the request")
			}
		})
	}
}

func TestHTTP_Timeout(t *testing.T) {
	for _, sse := range []bool{false, true} {
		t.Run(fmt.Sprint("sse=", sse), func(t *testing.T) {
			srv := stallServer(t, sse)
			c := dialHTTP(t, srv.URL, func(cfg *HTTPConfig) { cfg.HandshakeTimeout = 100 * time.Millisecond })
			_, err := c.Initialize(context.Background())
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "timed out") {
				t.Fatalf("err = %v, want a timeout", err)
			}
		})
	}
}

func TestHTTP_CallTimeoutIsSeparate(t *testing.T) {
	_, srv := newFakeHTTP(t, "json", func(f *fakeHTTPServer) {
		f.intercept = func(w http.ResponseWriter, r *http.Request, body []byte) bool {
			if !strings.Contains(string(body), `"tools/call"`) {
				return false
			}
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return true
		}
	})
	c := dialHTTP(t, srv.URL, func(cfg *HTTPConfig) { cfg.CallTimeout = 100 * time.Millisecond })
	if _, err := c.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CallTool(context.Background(), "echo", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestHTTP_Unreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	_, err := dialHTTP(t, url+"/mcp?tok=SECRETQUERY", nil).Initialize(context.Background())
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), "SECRETQUERY") {
		t.Fatalf("transport error leaks the URL query: %v", err)
	}
}

func TestHTTP_ConcurrentCalls(t *testing.T) {
	for _, mode := range []string{"json", "sse"} {
		t.Run(mode, func(t *testing.T) {
			_, srv := newFakeHTTP(t, mode, func(f *fakeHTTPServer) { f.sessionID = "s" })
			c := dialHTTP(t, srv.URL, nil)
			if _, err := c.Initialize(context.Background()); err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			errs := make(chan error, 32)
			for i := 0; i < 32; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					res, err := c.CallTool(context.Background(), "echo", map[string]any{"msg": i})
					if err != nil {
						errs <- err
						return
					}
					if got, want := res.TextContent(), fmt.Sprintf("echo:%d", i); got != want {
						errs <- fmt.Errorf("got %q want %q", got, want)
					}
				}(i)
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				t.Fatal(err)
			}
		})
	}
}

func TestHTTP_ConfigValidation(t *testing.T) {
	bad := []HTTPConfig{
		{URL: "ftp://x/y"},
		{URL: "http://"},
		{URL: "::"},
		{URL: "http://x", Headers: []Header{{Name: "Bad Name", Value: "v"}}},
		{URL: "http://x", Headers: []Header{{Name: "X", Value: "a\r\nInjected: 1"}}},
	}
	for _, cfg := range bad {
		if _, err := NewHTTPClient(cfg); err == nil {
			t.Fatalf("NewHTTPClient(%+v) accepted an invalid config", cfg)
		} else if strings.Contains(err.Error(), "Injected") {
			t.Fatalf("validation error echoes the header value: %v", err)
		}
	}
}

// Initialize asks for the HTTP protocol revision, not the stdio one.
func TestHTTP_InitializeVersion(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				ProtocolVersion string `json:"protocolVersion"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method == "initialize" {
			got = req.Params.ProtocolVersion
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`)
	}))
	defer srv.Close()
	if _, err := dialHTTP(t, srv.URL, nil).Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got != HTTPProtocolVersion {
		t.Fatalf("initialize asked for %q", got)
	}
}
