package mcptool

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/pkg/mcp"
)

// LoadServers' real connect (not the test seam) dials an http server
// when URL is set, and the bridge calls through it.
func TestLoadServers_HTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Key") != "k" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result := `{}`
		switch req.Method {
		case "tools/list":
			result = `{"tools":[{"name":"ping","description":"p","inputSchema":{"type":"object"}}]}`
		case "tools/call":
			result = `{"content":[{"type":"text","text":"pong"}]}`
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"jsonrpc":"2.0","id":`+string(req.ID)+`,"result":`+result+`}`)
	}))
	defer srv.Close()

	lr := LoadServers(context.Background(), map[string]ServerConfig{
		"web": {URL: srv.URL, Headers: []mcp.Header{{Name: "X-Key", Value: "k"}}},
		"bad": {URL: srv.URL}, // no key ⇒ 401 ⇒ per-server error, others unaffected
	}, map[string]bool{})
	defer lr.Close()

	if len(lr.Bridges) != 1 || lr.Bridges[0].Name() != "web__ping" {
		t.Fatalf("bridges = %d %v", len(lr.Bridges), lr.Errors)
	}
	if len(lr.Errors) != 1 || !strings.Contains(lr.Errors[0].Error(), "http 401") {
		t.Fatalf("errors = %v", lr.Errors)
	}
	out, err := lr.Bridges[0].Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil || out != "pong" {
		t.Fatalf("execute = %q, %v", out, err)
	}
}
