package servecli

// settings/set (card c_rek5gq) — the write face's acceptance tests.
// One test per card acceptance item; the letter in each test's comment
// is the card's.
//
// (a) unknown keys survive a write   — TestSettingsSet_PreservesUnknownKeys
// (b) unknown writes rejected, no write — TestSettingsSet_UnknownKeyRejected
// (c) invalid values → -32602, no write — TestSettingsSet_InvalidValues
// (d) two writes (incl. concurrent) whole, 0600 — TestSettingsSet_ConcurrentWrites
// (e) live/restart groups match the spec — TestSettingsSet_LiveRestartGroups
// (f) cookie w/o same-origin Origin → 403, no write — TestSettingsSet_HTTPWriteGate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/controlplane"
	"github.com/whyiyhw/seek/internal/rpc"
)

// configPath resolves ~/.seek/config.json under the test's SEEK_HOME.
func configPath(t *testing.T) string {
	t.Helper()
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// seedConfig writes one config.json body under the test's SEEK_HOME.
func seedConfig(t *testing.T, body string) string {
	t.Helper()
	path := configPath(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// readConfigFile returns the file's bytes and its parsed top-level
// object, failing on anything that is not valid JSON.
func readConfigFile(t *testing.T, path string) (string, map[string]json.RawMessage) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(b, &obj); err != nil {
		t.Fatalf("config.json is not a JSON object after the write: %v\n%s", err, b)
	}
	return string(b), obj
}

// callSet drives one settings/set through the writer and returns the
// decoded result or the rpc error.
func callSet(t *testing.T, params string) (controlplane.SettingsWriteResult, *rpc.Error) {
	t.Helper()
	return callSetWith(t, newSettingsWriter(), params)
}

func callSetWith(t *testing.T, w controlplane.SettingsWriter, params string) (controlplane.SettingsWriteResult, *rpc.Error) {
	t.Helper()
	res, err := w.WriteSettings(json.RawMessage(params))
	if err == nil {
		return res, nil
	}
	var e *rpc.Error
	if !errors.As(err, &e) {
		t.Fatalf("error is not an *rpc.Error: %v", err)
	}
	return controlplane.SettingsWriteResult{}, e
}

// (a) A file carrying keys this version has no field for — top-level
// and inside `serve` — keeps every one of them across a write.
func TestSettingsSet_PreservesUnknownKeys(t *testing.T) {
	withHome(t)
	path := seedConfig(t, `{
  "default_provider": "deepseek",
  "providers": {"deepseek": {"api_key": "sk-from-file"}},
  "a_future_top_level_key": {"nested": [true, 7]},
  "serve": {
    "max_concurrency": 2,
    "project_roots": ["/srv/projects"],
    "serve_key_from_a_later_version": 11
  }
}`)

	res, rerr := callSet(t, `{"model":"m-new","serve.max_concurrency":5}`)
	if rerr != nil {
		t.Fatalf("settings/set: %+v", rerr)
	}
	if len(res.Applied) != 2 {
		t.Errorf("applied = %v, want the two keys written", res.Applied)
	}

	_, obj := readConfigFile(t, path)
	for _, k := range []string{"a_future_top_level_key", "providers", "default_provider"} {
		if _, ok := obj[k]; !ok {
			t.Errorf("write dropped top-level %q", k)
		}
	}
	var serve map[string]json.RawMessage
	if err := json.Unmarshal(obj["serve"], &serve); err != nil {
		t.Fatalf("serve section unreadable: %v", err)
	}
	for _, k := range []string{"project_roots", "serve_key_from_a_later_version"} {
		if _, ok := serve[k]; !ok {
			t.Errorf("write dropped serve.%q", k)
		}
	}
	var mc int
	if err := json.Unmarshal(serve["max_concurrency"], &mc); err != nil || mc != 5 {
		t.Errorf("serve.max_concurrency = %v (%v), want 5", mc, err)
	}
	// And the newly written key is really the Config-visible one.
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Model != "m-new" || cfg.Serve == nil || cfg.Serve.MaxConcurrency != 5 {
		t.Errorf("Load does not see the write: model=%q serve=%+v", cfg.Model, cfg.Serve)
	}
}

// (b) A whitelist-external key is rejected BY NAME and the file's
// bytes do not move at all (read-before/read-after).
func TestSettingsSet_UnknownKeyRejected(t *testing.T) {
	withHome(t)
	const body = `{
  "serve": {"max_concurrency": 3},
  "keep": "me"
}`
	path := seedConfig(t, body)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// One unknown key beside a valid one: the valid key must not be
	// half-written either — whole-call refusal.
	res, rerr := callSet(t, `{"model":"m","providers":{"deepseek":{"api_key":"sk-x"}}}`)
	if rerr == nil {
		t.Fatalf("mixed valid+unknown call accepted: %+v", res)
	}
	if rerr.Code != rpc.CodeInvalidParams {
		t.Errorf("code = %d, want -32602", rerr.Code)
	}
	if !strings.Contains(rerr.Message, "providers") {
		t.Errorf("rejection must name the offending key, got %q", rerr.Message)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Errorf("rejected call changed the file:\nbefore: %s\nafter:  %s", before, after)
	}
}

// (c) Every invalid value is -32602 and leaves the file untouched.
func TestSettingsSet_InvalidValues(t *testing.T) {
	const seed = `{"model":"untouched","serve":{"projects":["` + "/definitely/not/here" + `"]}}`
	cases := []struct {
		name   string
		params string
	}{
		{"temperature above range", `{"temperature":3}`},
		{"temperature below range", `{"temperature":-0.1}`},
		{"temperature not a number", `{"temperature":"hot"}`},
		{"max_concurrency too big", `{"serve.max_concurrency":99}`},
		{"max_concurrency negative", `{"serve.max_concurrency":-1}`},
		{"web_addr not loopback/tailnet", `{"serve.web_addr":"0.0.0.0:8790"}`},
		{"web_addr public IP", `{"serve.web_addr":"203.0.113.9:8790"}`},
		{"project path missing", `{"serve.projects":["/definitely/not/a/dir-xyz"]}`},
		{"project path relative", `{"serve.projects":["relative/dir"]}`},
		{"project entries not strings", `{"serve.projects":[1,2]}`},
		{"unknown provider lane", `{"default_provider":"not-a-lane"}`},
		{"auto_compact below floor", `{"auto_compact.at_tokens":999}`},
		{"auto_compact fraction above 1", `{"auto_compact.at_fraction":1.5}`},
		{"auto_compact fraction negative", `{"auto_compact.at_fraction":-0.2}`},
		{"auto_compact tokens not integer", `{"auto_compact.at_tokens":1000.5}`},
		{"yolo not a bool", `{"serve.yolo":"yes"}`},
		{"params not an object", `"nope"`},
		{"empty call", `{}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Fresh home each subtest: SEEK_HOME is a process-wide env
			// var, so t.Setenv's cleanup restores it between subtests.
			withHome(t)
			path := seedConfig(t, seed)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			_, rerr := callSet(t, c.params)
			if rerr == nil {
				t.Fatalf("%s accepted", c.params)
			}
			if rerr.Code != rpc.CodeInvalidParams {
				t.Errorf("code = %d, want -32602 (%q)", rerr.Code, rerr.Message)
			}
			if rerr.Message == "" {
				t.Error("rejection must carry a reason the page can render")
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) {
				t.Errorf("rejected call changed the file:\nbefore: %s\nafter:  %s", before, after)
			}
		})
	}
}

// The write face validates against config's exported floor; the
// RESOLVER is what proves the two agree — a threshold one below reads
// as "off" (0), the floor itself reads as on.
func TestSettingsSet_AutoCompactFloorMatchesConfig(t *testing.T) {
	if minSettingsAutoCompactTokens != config.MinAutoCompactTokens {
		t.Fatalf("write-face floor %d != config.MinAutoCompactTokens %d", minSettingsAutoCompactTokens, config.MinAutoCompactTokens)
	}
	const justBelow = config.MinAutoCompactTokens - 1
	if got := (config.Config{AutoCompact: &config.AutoCompactConfig{AtTokens: justBelow}}).AutoCompactThreshold("deepseek-flash"); got != 0 {
		t.Errorf("config reads %d as ON; the resolver's floor moved", justBelow)
	}
	if got := (config.Config{AutoCompact: &config.AutoCompactConfig{AtTokens: config.MinAutoCompactTokens}}).AutoCompactThreshold("deepseek-flash"); got != config.MinAutoCompactTokens {
		t.Errorf("config reads the floor %d as OFF (%d)", config.MinAutoCompactTokens, got)
	}
}

// (d) Two writes in a row (concurrently) land whole: every key
// present, the file still valid JSON, perms still 0600.
func TestSettingsSet_ConcurrentWrites(t *testing.T) {
	if isWindowsTest() {
		t.Skip("0600 semantics don't apply on Windows")
	}
	withHome(t)
	dir := t.TempDir() // an existing directory for a valid serve.projects entry
	path := seedConfig(t, `{"keep_me":true}`)

	type call struct {
		name   string
		params string
	}
	calls := []call{
		{"auto_compact.at_tokens", `{"auto_compact.at_tokens":350000}`},
		{"auto_compact.at_fraction", `{"auto_compact.at_fraction":0.4}`},
		{"default_provider", `{"default_provider":"deepseek"}`},
		{"model", `{"model":"m-conc"}`},
		{"serve.max_concurrency", `{"serve.max_concurrency":6}`},
		{"serve.projects", fmt.Sprintf(`{"serve.projects":[%q]}`, dir)},
		{"serve.web_addr", `{"serve.web_addr":"127.0.0.1:18790"}`},
		{"serve.yolo", `{"serve.yolo":true}`},
		{"temperature", `{"temperature":0.7}`},
	}
	var wg sync.WaitGroup
	errCh := make(chan error, len(calls))
	for _, c := range calls {
		wg.Add(1)
		go func(c call) {
			defer wg.Done()
			if _, rerr := callSet(t, c.params); rerr != nil {
				errCh <- fmt.Errorf("%s: %+v", c.name, rerr)
			}
		}(c)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent write failed: %v", err)
	}

	raw, obj := readConfigFile(t, path)
	if !strings.Contains(raw, `"keep_me"`) {
		t.Error("the pre-existing key was lost by the concurrent writes")
	}
	var serve map[string]json.RawMessage
	if err := json.Unmarshal(obj["serve"], &serve); err != nil {
		t.Fatalf("serve section unreadable (torn write?): %v", err)
	}
	for _, k := range []string{"auto_compact", "default_provider", "model", "temperature", "serve"} {
		if _, ok := obj[k]; !ok {
			t.Errorf("concurrent writes lost %q", k)
		}
	}
	for _, k := range []string{"max_concurrency", "projects", "web_addr", "yolo"} {
		if _, ok := serve[k]; !ok {
			t.Errorf("concurrent writes lost serve.%q", k)
		}
	}
	// The merged result must be loadable as one coherent Config.
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("merged file does not load: %v", err)
	}
	if cfg.DefaultProvider != "deepseek" || cfg.Model != "m-conc" ||
		cfg.Temperature == nil || *cfg.Temperature != 0.7 ||
		cfg.AutoCompact == nil || cfg.AutoCompact.AtTokens != 350000 || cfg.AutoCompact.AtFraction != 0.4 ||
		cfg.Serve == nil || cfg.Serve.MaxConcurrency != 6 || !cfg.Serve.Yolo ||
		cfg.Serve.WebAddr != "127.0.0.1:18790" || len(cfg.Serve.Projects) != 1 {
		t.Errorf("merged config lost fields: %+v %+v", cfg, cfg.Serve)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := st.Mode().Perm(); mode != 0o600 {
		t.Errorf("perm after writes = %o, want 0600", mode)
	}
}

// (e) The reply's two groups are exactly the spec's partition, and
// together they cover the whole whitelist.
func TestSettingsSet_LiveRestartGroups(t *testing.T) {
	withHome(t)
	seedConfig(t, `{}`)
	res, rerr := callSet(t, `{
	  "default_provider":"deepseek","model":"m","temperature":0.2,
	  "auto_compact.at_tokens":200000,
	  "serve.max_concurrency":2,"serve.yolo":true,
	  "serve.web_addr":"127.0.0.1:8790","serve.projects":[]
	}`)
	if rerr != nil {
		t.Fatalf("settings/set: %+v", rerr)
	}

	// The spec's own wording: default_provider / model / temperature /
	// auto_compact are live (the next spawned child re-reads the file);
	// the four serve.* knobs need a serve restart.
	wantLive := []string{"auto_compact.at_tokens", "default_provider", "model", "temperature"}
	wantRestart := []string{"serve.max_concurrency", "serve.projects", "serve.web_addr", "serve.yolo"}
	if got := strings.Join(res.Live, ","); got != strings.Join(wantLive, ",") {
		t.Errorf("live = [%s], want [%s]", got, strings.Join(wantLive, ","))
	}
	if got := strings.Join(res.Restart, ","); got != strings.Join(wantRestart, ",") {
		t.Errorf("restart = [%s], want [%s]", got, strings.Join(wantRestart, ","))
	}
	// applied lists every knob the call carried, in WHITELIST order
	// (stable across calls, so a page diffing replies never sees them
	// reordered).
	var wantApplied []string
	for _, k := range settingsWriteKeys {
		for _, given := range append(append([]string{}, wantLive...), wantRestart...) {
			if given == k {
				wantApplied = append(wantApplied, k)
			}
		}
	}
	if got := strings.Join(res.Applied, ","); got != strings.Join(wantApplied, ",") {
		t.Errorf("applied = [%s], want [%s]", got, strings.Join(wantApplied, ","))
	}

	// The two static groups must PARTITION the whitelist: a key added
	// to the whitelist but to neither group would silently vanish from
	// both reply lists (and the page's hint would lose it).
	var live, restart []string
	for _, k := range settingsWriteKeys {
		if isLiveSetting(k) {
			live = append(live, k)
		} else {
			restart = append(restart, k)
		}
	}
	if strings.Join(live, ",") != strings.Join(settingsLiveKeys, ",") {
		t.Errorf("settingsLiveKeys drifted from the whitelist partition: %v vs %v", settingsLiveKeys, live)
	}
	if strings.Join(restart, ",") != strings.Join(settingsRestartKeys, ",") {
		t.Errorf("settingsRestartKeys drifted from the whitelist partition: %v vs %v", settingsRestartKeys, restart)
	}
	if n := len(settingsLiveKeys) + len(settingsRestartKeys); n != len(settingsWriteKeys) {
		t.Errorf("live+restart = %d keys, whitelist = %d — a key belongs to neither group", n, len(settingsWriteKeys))
	}
}

// (f) A cookie-authenticated POST with no same-origin Origin gets 403
// and NOTHING lands; the token face (and cookie + same-origin Origin)
// does land. Reuses the writeGate the route already applies.
//
// The cookie is obtained the way the page obtains it — the
// /?token= first hop mints it into a jar — so the test exercises the
// real browser credential shape rather than reaching for the cookie's
// name.
func TestSettingsSet_HTTPWriteGate(t *testing.T) {
	home := withHome(t)
	// Token file the frontend will load (paths.ServeDir = SEEK_HOME/serve).
	tokenPath := filepath.Join(home, "serve", "web.token")
	if err := os.MkdirAll(filepath.Dir(tokenPath), 0o700); err != nil {
		t.Fatal(err)
	}
	const tok = "settings-gate-token-0123456789"
	if err := os.WriteFile(tokenPath, []byte(tok), 0o600); err != nil {
		t.Fatal(err)
	}
	seedConfig(t, `{"keep":"me"}`)

	addr := freeSettingsAddr(t)
	fe := controlplane.NewWeb(controlplane.WebConfig{Addr: addr, Banner: io.Discard})
	fe.SetSettingsWriter(newSettingsWriter())
	fe.RegisterSettingsMethods(fe.RPCRegistry())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- fe.Run(ctx, make(chan controlplane.Inbound)) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("frontend run: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("frontend did not stop after cancel")
		}
	}()
	base := "http://" + addr
	waitListening(t, addr)

	// The first hop mints the HttpOnly cookie into jar (the browser shape).
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	if resp, err := client.Get(base + "/?token=" + tok); err != nil {
		t.Fatalf("token hop: %v", err)
	} else {
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("token hop = %d, want 200 after the 303", resp.StatusCode)
		}
	}

	body := `{"jsonrpc":"2.0","id":1,"method":"settings/set","params":{"model":"from-cookie"}}`
	// post uses `client` for the cookie shape and a plain client for the
	// query-token shape (a script sends no cookies).
	post := func(useJar bool, url, origin string) (int, string) {
		req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		c := client
		if !useJar {
			c = http.DefaultClient
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	path := configPath(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// Cookie alone, no Origin: 403, no result member, file untouched.
	code, resp := post(true, base+"/rpc", "")
	if code != http.StatusForbidden {
		t.Fatalf("cookie-only settings/set = %d, want 403 (%s)", code, resp)
	}
	if strings.Contains(resp, "result") {
		t.Errorf("denied call still answered a result: %s", resp)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Errorf("denied settings/set changed the file:\nbefore: %s\nafter:  %s", before, after)
	}

	// Cookie + cross-site Origin: also 403.
	if code, _ := post(true, base+"/rpc", "http://attacker.example"); code != http.StatusForbidden {
		t.Errorf("cross-site Origin = %d, want 403", code)
	}

	// Cookie + same-origin Origin: lands. (The reply names the knob
	// (`applied:[model]`), not the value — the value's proof is the file
	// below, which is also the "did it really write?" leg.)
	code, resp = post(true, base+"/rpc", base)
	if code != http.StatusOK || !strings.Contains(resp, `"applied":["model"]`) {
		t.Fatalf("same-origin write = %d %s, want 200 with applied=[model]", code, resp)
	}
	_, obj := readConfigFile(t, path)
	var model string
	if err := json.Unmarshal(obj["model"], &model); err != nil || model != "from-cookie" {
		t.Errorf("model = %q (%v), want from-cookie", model, err)
	}

	// Token face (script/curl shape) works without an Origin.
	if code, _ := post(false, base+"/rpc?token="+tok, ""); code != http.StatusOK {
		t.Errorf("query-token settings/set = %d, want 200", code)
	}
}

// freeSettingsAddr reserves a loopback port for the frontend test.
func freeSettingsAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return fmt.Sprintf("127.0.0.1:%d", ln.Addr().(*net.TCPAddr).Port)
}

// waitListening polls GET / until the frontend answers or 5s pass.
func waitListening(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://" + addr + "/")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("frontend listener never came up")
}

// isWindowsTest mirrors internal/config's test helper (config's is
// another package's test file, hence the local copy).
func isWindowsTest() bool {
	return os.PathSeparator == '\\'
}

// Clearing is part of the write contract: null (and, for the text
// knobs, the empty string a blanked input posts) removes the KEY from
// the file — that is the prefix-cache spelling ("no temperature key on
// the wire"), not a zero. And a cleared section never leaves an empty
// `"serve": {}` behind.
func TestSettingsSet_ClearKeys(t *testing.T) {
	withHome(t)
	seedConfig(t, `{
  "default_provider": "deepseek",
  "model": "m-old",
  "temperature": 0.9,
  "auto_compact": {"at_tokens": 350000},
  "serve": {"max_concurrency": 6, "yolo": true, "project_roots": ["/srv"]},
  "keep": 1
}`)
	path := configPath(t)

	if _, rerr := callSet(t, `{
	  "temperature": null,
	  "model": "",
	  "default_provider": "",
	  "serve.yolo": null,
	  "serve.max_concurrency": 0,
	  "auto_compact.at_tokens": 0
	}`); rerr != nil {
		t.Fatalf("clear call: %+v", rerr)
	}

	_, obj := readConfigFile(t, path)
	for _, k := range []string{"default_provider", "model", "temperature", "auto_compact"} {
		if _, ok := obj[k]; ok {
			t.Errorf("%q still present after the clear", k)
		}
	}
	var serve map[string]json.RawMessage
	if err := json.Unmarshal(obj["serve"], &serve); err != nil {
		t.Fatalf("serve unreadable: %v", err)
	}
	if _, ok := serve["yolo"]; ok {
		t.Error("serve.yolo still present after null")
	}
	if _, ok := serve["max_concurrency"]; ok {
		t.Error("serve.max_concurrency still present after 0 (0 = executor default)")
	}
	// Untouched siblings survive — the invariant one level down again.
	if _, ok := serve["project_roots"]; !ok {
		t.Error("clearing a serve knob dropped an unrelated serve sub-key")
	}
	if _, ok := obj["keep"]; !ok {
		t.Error("clearing dropped an unrelated top-level key")
	}

	// An emptied section goes away whole (no `"serve": {}` stub).
	seedConfig(t, `{"serve": {"max_concurrency": 6, "yolo": true}}`)
	if _, rerr := callSet(t, `{"serve.max_concurrency": null, "serve.yolo": null}`); rerr != nil {
		t.Fatalf("clear the whole section: %+v", rerr)
	}
	_, obj = readConfigFile(t, path)
	if _, ok := obj["serve"]; ok {
		t.Errorf("emptied serve section left behind: %s", obj["serve"])
	}
}

// The production wiring: buildFrontends("web") must hang settings/set
// with the config-backed writer on the frontend's registry — a
// regression here would leave the panel read-only in the shipped plane
// while every writer-level test stayed green.
func TestBuildFrontendsWebWiresSettingsWriter(t *testing.T) {
	withHome(t)
	seedConfig(t, `{"keep":"me"}`)

	fes, err := buildFrontends([]string{"web"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	fe, ok := fes[0].(*controlplane.WebFrontend)
	if !ok {
		t.Fatalf("web frontend = %T", fes[0])
	}

	res, err := fe.RPCRegistry().Dispatch(context.Background(), "settings/set",
		json.RawMessage(`{"model":"from-wiring"}`))
	if err != nil {
		t.Fatalf("settings/set through the production registry: %v", err)
	}
	out, ok := res.(controlplane.SettingsWriteResult)
	if !ok || len(out.Live) != 1 || out.Live[0] != "model" || len(out.Restart) != 0 {
		t.Errorf("result = %#v, want live=[model] restart=[]", res)
	}
	_, obj := readConfigFile(t, configPath(t))
	var model string
	if err := json.Unmarshal(obj["model"], &model); err != nil || model != "from-wiring" {
		t.Errorf("model = %q (%v), want from-wiring", model, err)
	}
	if _, ok := obj["keep"]; !ok {
		t.Error("production wiring dropped an unrelated key")
	}
}
