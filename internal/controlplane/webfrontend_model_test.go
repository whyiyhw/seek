package controlplane

// Card c_sbiect acceptance: the composer's model chip switches THIS
// conversation's model — `/rpc conv/model` writes Binding.Model (the
// per-binding override the executor turns into `--model`), the menu
// method feeds the picker from pricing's curated lane slices, and the
// write rides /rpc's existing §5.2 gate. The argv half is pinned in
// executor/model tests below; this file covers the RPC + store contract.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newModelRPC builds a frontend with the conv/* methods hung on the
// requested store, plus a server to reach them. The store is the
// caller's so a test can inspect it after the call.
func newModelRPC(t *testing.T, store *BindingStore) (*WebFrontend, *httptest.Server) {
	t.Helper()
	fe, _, _ := newTestWeb(t)
	fe.RegisterConvModelMethods(fe.RPCRegistry(), store)
	srv := httptest.NewServer(fe.handler())
	t.Cleanup(srv.Close)
	return fe, srv
}

func postRPC(t *testing.T, url, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func rpcErrCode(t *testing.T, body string) int {
	t.Helper()
	var env struct {
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatalf("decode envelope: %v\n%s", err, body)
	}
	if env.Error == nil {
		t.Fatalf("want an error envelope, got %s", body)
	}
	return env.Error.Code
}

// seedTwoConvBindings writes two conversations, each with a session id and
// a distinct yolo posture, so acceptance (a) can prove nothing else moved.
func seedTwoConvBindings(t *testing.T, store *BindingStore) (ConvID, ConvID) {
	t.Helper()
	a := NewConvID("web", "conv-a")
	b := NewConvID("web", "conv-b")
	if err := store.Put(Binding{ConvID: a, ProjectPath: "/tmp/proj-a", SessionID: "sid-a", Yolo: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(Binding{ConvID: b, ProjectPath: "/tmp/proj-b", SessionID: "sid-b", Yolo: false}); err != nil {
		t.Fatal(err)
	}
	return a, b
}

// acceptance (a): conv/model changes ONLY the target conversation's Model —
// the sibling conversation and the same row's session_id / yolo survive
// (SetModel is a read-modify-write, not Put's whole-row upsert).
func TestWeb_ConvModelOnlyTouchesTarget(t *testing.T) {
	store := OpenBindingStoreAt(filepath.Join(t.TempDir(), "bindings.json"))
	_, srv := newModelRPC(t, store)
	a, b := seedTwoConvBindings(t, store)

	code, body := postRPC(t, srv.URL+"/rpc?token=test-token-0123456789abcdef",
		`{"jsonrpc":"2.0","id":1,"method":"conv/model","params":{"conv":"conv-a","model":"deepseek-v4-pro"}}`)
	if code != http.StatusOK || !strings.Contains(body, `"model":"deepseek-v4-pro"`) {
		t.Fatalf("conv/model = %d %q, want 200 with the new model", code, body)
	}

	gotA, err := store.Get(a)
	if err != nil {
		t.Fatal(err)
	}
	if gotA.Model != "deepseek-v4-pro" {
		t.Errorf("target conv model = %q, want deepseek-v4-pro", gotA.Model)
	}
	if gotA.SessionID != "sid-a" || !gotA.Yolo || gotA.ProjectPath != "/tmp/proj-a" {
		t.Errorf("session_id / yolo / project lost on the same row: %+v", gotA)
	}
	gotB, err := store.Get(b)
	if err != nil {
		t.Fatal(err)
	}
	if gotB.Model != "" {
		t.Errorf("sibling conv picked up a model: %+v", gotB)
	}
	if gotB.SessionID != "sid-b" || gotB.Yolo || gotB.ProjectPath != "/tmp/proj-b" {
		t.Errorf("sibling conv mutated: %+v", gotB)
	}
}

// acceptance (b): an empty / whitespace / non-id model is refused with
// -32602 and nothing is written.
func TestWeb_ConvModelRejectsBadIDs(t *testing.T) {
	store := OpenBindingStoreAt(filepath.Join(t.TempDir(), "bindings.json"))
	_, srv := newModelRPC(t, store)
	a, _ := seedTwoConvBindings(t, store)
	path := store.Path()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ name, params string }{
		{"empty", `{"conv":"conv-a","model":""}`},
		{"whitespace", `{"conv":"conv-a","model":"  "}`},
		{"spaced", `{"conv":"conv-a","model":"deepseek v4"}`},
		{"too long", `{"conv":"conv-a","model":"` + strings.Repeat("m", modelIDMax+1) + `"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body := postRPC(t, srv.URL+"/rpc?token=test-token-0123456789abcdef",
				`{"jsonrpc":"2.0","id":1,"method":"conv/model","params":`+tc.params+`}`)
			if code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (JSON-RPC error tier)", code)
			}
			if got := rpcErrCode(t, body); got != -32602 {
				t.Errorf("error code = %d, want -32602\n%s", got, body)
			}
		})
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("refused writes must not touch bindings.json:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if b, _ := store.Get(a); b.Model != "" {
		t.Errorf("refused write landed anyway: %+v", b)
	}
}

// Unbound conversation: a model switch has nothing to attach to — refused,
// and the page is told to bind first (not a generic internal error).
func TestWeb_ConvModelUnbound(t *testing.T) {
	store := OpenBindingStoreAt(filepath.Join(t.TempDir(), "bindings.json"))
	_, srv := newModelRPC(t, store)
	code, body := postRPC(t, srv.URL+"/rpc?token=test-token-0123456789abcdef",
		`{"jsonrpc":"2.0","id":1,"method":"conv/model","params":{"conv":"conv-none","model":"deepseek-v4-pro"}}`)
	if code != http.StatusOK || rpcErrCode(t, body) != -32602 {
		t.Fatalf("unbound conv/model = %d %q, want 200 / -32602", code, body)
	}
	if !strings.Contains(body, "bind") {
		t.Errorf("unbound refusal must name the fix: %s", body)
	}
}

// acceptance (c): a cookie-authenticated POST without a same-origin
// Origin (and without X-Seek-Token) is 403 and the write never lands.
func TestWeb_ConvModelPermission(t *testing.T) {
	store := OpenBindingStoreAt(filepath.Join(t.TempDir(), "bindings.json"))
	_, srv := newModelRPC(t, store)
	a, _ := seedTwoConvBindings(t, store)
	path := store.Path()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	body := `{"jsonrpc":"2.0","id":1,"method":"conv/model","params":{"conv":"conv-a","model":"deepseek-v4-pro"}}`
	for _, tc := range []struct{ name, origin string }{
		{"cookie alone", ""},
		{"cross-site origin", "http://attacker.example"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodPost, srv.URL+"/rpc", strings.NewReader(body))
			req.Header.Set("Cookie", webTokenCookie+"=test-token-0123456789abcdef")
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", resp.StatusCode)
			}
		})
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("denied requests must not touch bindings.json")
	}
	if b, _ := store.Get(a); b.Model != "" {
		t.Errorf("denied write landed: %+v", b)
	}

	// The token face (scripts / first-hop) reaches the write.
	code, rbody := postRPC(t, srv.URL+"/rpc?token=test-token-0123456789abcdef", body)
	if code != http.StatusOK || !strings.Contains(rbody, `"model":"deepseek-v4-pro"`) {
		t.Fatalf("token conv/model = %d %q, want 200 with the model", code, rbody)
	}
}

// The menu method: rows come from pricing's curated slices, each row
// carries its lane label, and the current override is checkable —
// including a freeform id the curated menu doesn't list.
func TestWeb_ConvModelsMenu(t *testing.T) {
	store := OpenBindingStoreAt(filepath.Join(t.TempDir(), "bindings.json"))
	_, srv := newModelRPC(t, store)
	a, _ := seedTwoConvBindings(t, store)

	// No override yet: rows present, current empty.
	code, body := postRPC(t, srv.URL+"/rpc?token=test-token-0123456789abcdef",
		`{"jsonrpc":"2.0","id":1,"method":"conv/models","params":{"conv":"conv-a"}}`)
	if code != http.StatusOK {
		t.Fatalf("conv/models = %d", code)
	}
	var env struct {
		Result struct {
			Models  []convModelRow `json:"models"`
			Current string         `json:"current"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatalf("decode: %v\n%s", err, body)
	}
	if env.Result.Current != "" {
		t.Errorf("current = %q, want empty before any override", env.Result.Current)
	}
	if len(env.Result.Models) < len(curatedModelRows()) {
		t.Errorf("menu rows = %d, want at least the curated %d", len(env.Result.Models), len(curatedModelRows()))
	}
	// Every curated lane-menu id is offered with a lane label.
	if laneOf := func(id string) string {
		for _, r := range env.Result.Models {
			if r.ID == id {
				return r.Lane
			}
		}
		return "<missing>"
	}; laneOf("deepseek-v4.1-flash") != "OpenCode 网关" || laneOf("deepseek-flash") != "DeepSeek 直连" {
		t.Errorf("lane labels drifted: flash-lane=%q deepseek-lane=%q", laneOf("deepseek-v4.1-flash"), laneOf("deepseek-flash"))
	}

	// Freeform override outside the menu: still listed, marked current.
	if _, err := store.SetModel(a, "vendor/odd-model"); err != nil {
		t.Fatal(err)
	}
	_, body = postRPC(t, srv.URL+"/rpc?token=test-token-0123456789abcdef",
		`{"jsonrpc":"2.0","id":2,"method":"conv/models","params":{"conv":"conv-a"}}`)
	if !strings.Contains(body, `"id":"vendor/odd-model"`) || !strings.Contains(body, `"current":"vendor/odd-model"`) {
		t.Errorf("freeform current override missing from the menu: %s", body)
	}
}

// /state carries the binding's model + lane so a page refresh restores the
// chip without waiting for a usage frame (c_sbiect's 即时回读 half).
func TestWeb_StateCarriesModel(t *testing.T) {
	fe, _, tok := newTestWeb(t)
	conv := NewConvID("web", "state-model")
	if err := fe.store.Put(Binding{
		ConvID: conv, ProjectPath: "/tmp/proj", SessionID: "sid-x",
		Model: "deepseek-v4-pro", UpdatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(fe.handler())
	t.Cleanup(srv.Close)

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/state?conv=state-model", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("decode /state: %v\n%s", err, raw)
	}
	if m["model"] != "deepseek-v4-pro" {
		t.Errorf("/state model = %v, want the binding override", m["model"])
	}
	if m["lane"] != "DeepSeek 直连" {
		t.Errorf("/state lane = %v, want the lane label", m["lane"])
	}
	if m["session"] != "sid-x" || m["bound"] != true {
		t.Errorf("/state lost its existing fields: %v", m)
	}
}

// curatedModelRows is deduplicated and every row resolves to a lane OR
// is the first-tier default — a duplicated id would render twice in the
// picker (one-slice-N-surfaces discipline).
func TestCuratedModelRowsUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range curatedModelRows() {
		if seen[r.ID] {
			t.Errorf("duplicate menu row %q", r.ID)
		}
		seen[r.ID] = true
	}
}

// SetModel persists across a reopen (the store handle is per-process; a
// serve restart must keep the conversation's chip choice) and clearing it
// (empty) drops the key from the JSON.
func TestBindingSetModelPersists(t *testing.T) {
	store := OpenBindingStoreAt(filepath.Join(t.TempDir(), "bindings.json"))
	a := NewConvID("web", "conv-persist")
	if err := store.Put(Binding{ConvID: a, ProjectPath: "/tmp/p", SessionID: "sid-p", Yolo: true}); err != nil {
		t.Fatal(err)
	}
	b, err := store.SetModel(a, "kimi-k2.7-code")
	if err != nil {
		t.Fatal(err)
	}
	if b.Model != "kimi-k2.7-code" || b.SessionID != "sid-p" || !b.Yolo {
		t.Fatalf("SetModel returned %+v", b)
	}

	reopened := OpenBindingStoreAt(store.Path())
	got, err := reopened.Get(a)
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "kimi-k2.7-code" || got.SessionID != "sid-p" || !got.Yolo {
		t.Errorf("reloaded binding = %+v, want the model override + untouched fields", got)
	}

	// Clearing writes the key away (omitempty) rather than storing "".
	if _, err := reopened.SetModel(a, ""); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"model"`) {
		t.Errorf("cleared override still serialises a model key: %s", raw)
	}

	// A model switch on an unbound conversation has nothing to attach to.
	if _, err := reopened.SetModel(NewConvID("web", "conv-absent"), "glm-5.3"); err == nil {
		t.Error("SetModel on a missing conversation must fail with ErrBindingNotFound")
	}
}
