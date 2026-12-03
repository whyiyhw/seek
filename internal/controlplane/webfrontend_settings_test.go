package controlplane

// Settings-panel tests (W5 card c_ni7mzw): the serve-side snapshot the
// page's ⚙ panel renders, plus the about block's token short display.
// These pin the read contract — what the method returns, that it never
// leaks the token, and that a frontend with no snapshot says so instead
// of inventing values. The WRITE half (settings/set, c_rek5gq) is
// tested where it lives: internal/servecli/settings_write_test.go
// (whitelist, validation, unknown-key preservation) plus the two
// transport tests at the bottom of this file (injection contract and
// route-level 403).

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/rpc"
)

func TestWeb_SettingsGet(t *testing.T) {
	fe, _, _ := newTestWeb(t)
	fe.SetSettings(ServeSettings{
		Version:         "v0.9.0 · abc1234",
		DefaultProvider: "deepseek",
		MaxConcurrency:  6,
		Yolo:            true,
		WebAddr:         "127.0.0.1:18790",
		Projects:        []string{"/tmp/alpha", "/tmp/beta"},
		AutoCompact:     "350000 tokens",
	})
	fe.RegisterSettingsMethods(fe.RPCRegistry())

	srv := httptest.NewServer(fe.handler())
	defer srv.Close()

	body := `{"jsonrpc":"2.0","id":1,"method":"settings/get","params":{}}`
	resp, err := http.Post(srv.URL+"/rpc?token=test-token-0123456789abcdef", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /rpc = %d, want 200", resp.StatusCode)
	}
	var env struct {
		Result struct {
			Version         string   `json:"version"`
			TokenTail       string   `json:"token_tail"`
			DefaultProvider string   `json:"default_provider"`
			MaxConcurrency  int      `json:"max_concurrency"`
			Yolo            bool     `json:"yolo"`
			WebAddr         string   `json:"web_addr"`
			Projects        []string `json:"projects"`
			AutoCompact     string   `json:"auto_compact"`
		} `json:"result"`
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatal(err)
	}
	if env.Error != nil {
		t.Fatalf("settings/get errored: %+v", env.Error)
	}
	r := env.Result
	if r.Version != "v0.9.0 · abc1234" || r.DefaultProvider != "deepseek" ||
		r.MaxConcurrency != 6 || !r.Yolo || r.WebAddr != "127.0.0.1:18790" ||
		r.AutoCompact != "350000 tokens" || len(r.Projects) != 2 {
		t.Errorf("settings snapshot drifted: %+v", r)
	}
	// About block: the token's LAST 6 chars only — never the whole
	// secret, and never its head (hashes/tokens share prefixes least
	// often at the tail... this is a display aid, not a proof).
	const tok = "test-token-0123456789abcdef"
	if r.TokenTail != tok[len(tok)-tokenTailLen:] {
		t.Errorf("token_tail = %q, want the last %d chars of the live token", r.TokenTail, tokenTailLen)
	}
	if strings.Contains(r.TokenTail, "test-token") {
		t.Errorf("token_tail leaks the token's head: %q", r.TokenTail)
	}
}

// A bare frontend (tests/embedders: no snapshot handed in) must answer
// an explicit error — the page then renders "settings unavailable"
// instead of a card full of zeros that reads like real config.
func TestWeb_SettingsUnavailable(t *testing.T) {
	fe, _, _ := newTestWeb(t)
	fe.RegisterSettingsMethods(fe.RPCRegistry())

	srv := httptest.NewServer(fe.handler())
	defer srv.Close()

	body := `{"jsonrpc":"2.0","id":7,"method":"settings/get","params":{}}`
	resp, err := http.Post(srv.URL+"/rpc?token=test-token-0123456789abcdef", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var env struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatal(err)
	}
	if env.Error == nil {
		t.Fatal("settings/get on a snapshot-less frontend returned a result, want an error")
	}
	if env.Error.Code != -32603 || !strings.Contains(env.Error.Message, "settings unavailable") {
		t.Errorf("error = %+v, want -32603 with an explicit 'settings unavailable' message", env.Error)
	}
}

// Non-object params are a client bug worth naming (the family's
// convention), not something to silently ignore.
func TestWeb_SettingsBadParams(t *testing.T) {
	fe, _, _ := newTestWeb(t)
	fe.SetSettings(ServeSettings{Version: "dev"})
	fe.RegisterSettingsMethods(fe.RPCRegistry())

	srv := httptest.NewServer(fe.handler())
	defer srv.Close()

	body := `{"jsonrpc":"2.0","id":9,"method":"settings/get","params":"nope"}`
	resp, err := http.Post(srv.URL+"/rpc?token=test-token-0123456789abcdef", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var env struct {
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatal(err)
	}
	if env.Error == nil || env.Error.Code != -32602 {
		t.Errorf("scalar params = %+v, want -32602", env.Error)
	}
}

// settings/set (c_rek5gq): the method is transport + injection — a
// frontend with no writer must say so rather than half-succeed, the
// writer must get the params object verbatim, and a *rpc.Error from the
// writer must survive Dispatch with its code (the page renders -32602
// reasons; a generic -32603 would lose them).
func TestWeb_SettingsSet(t *testing.T) {
	fe, _, _ := newTestWeb(t)
	fe.RegisterSettingsMethods(fe.RPCRegistry())

	// No writer: -32603 with an explicit message.
	srv := httptest.NewServer(fe.handler())
	defer srv.Close()
	resp, err := http.Post(srv.URL+"/rpc?token=test-token-0123456789abcdef", "application/json",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"settings/set","params":{"model":"m"}}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var env struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatal(err)
	}
	if env.Error == nil || env.Error.Code != -32603 || !strings.Contains(env.Error.Message, "write unavailable") {
		t.Errorf("writer-less settings/set = %+v, want -32603 'write unavailable'", env.Error)
	}

	// With a writer: params arrive verbatim, the result is the writer's,
	// and its coded error passes through Dispatch unchanged.
	w := &recordingWriter{result: SettingsWriteResult{Applied: []string{"model"}, Live: []string{"model"}, Restart: []string{}}}
	fe.SetSettingsWriter(w)
	got, err := fe.RPCRegistry().Dispatch(t.Context(), "settings/set", json.RawMessage(`{"model":"m","serve.yolo":true}`))
	if err != nil {
		t.Fatalf("settings/set with a writer: %v", err)
	}
	if w.sawParams != `{"model":"m","serve.yolo":true}` {
		t.Errorf("writer saw params %q, want the object verbatim", w.sawParams)
	}
	if res, ok := got.(SettingsWriteResult); !ok || len(res.Applied) != 1 || res.Applied[0] != "model" {
		t.Errorf("dispatch result = %#v, want the writer's result", got)
	}

	w.err = rpc.Errorf(rpc.CodeInvalidParams, "temperature: 3 out of range")
	_, err = fe.RPCRegistry().Dispatch(t.Context(), "settings/set", json.RawMessage(`{"temperature":3}`))
	var rerr *rpc.Error
	if !errors.As(err, &rerr) {
		t.Fatalf("coded writer error lost its type: %v", err)
	}
	if rerr.Code != rpc.CodeInvalidParams || !strings.Contains(rerr.Message, "out of range") {
		t.Errorf("error = %d %q, want -32602 with the writer's message", rerr.Code, rerr.Message)
	}
}

// recordingWriter is the injection-contract fake: it records what it
// was handed and answers a canned result/error.
type recordingWriter struct {
	sawParams string
	result    SettingsWriteResult
	err       error
}

func (r *recordingWriter) WriteSettings(params json.RawMessage) (SettingsWriteResult, error) {
	r.sawParams = string(params)
	if r.err != nil {
		return SettingsWriteResult{}, r.err
	}
	return r.result, nil
}
