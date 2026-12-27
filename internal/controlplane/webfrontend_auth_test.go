package controlplane

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// signIn walks the real first hop and returns what the browser holds after it:
// the cookie value (sent to every port of this host) and the page key (kept in
// localStorage, so it stays with this port).
func signIn(t *testing.T, base, tok string) (cookie, key string) {
	t.Helper()
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := noFollow.Get(base + "/?token=" + tok)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.Name == webTokenCookie {
			cookie = c.Value
		}
	}
	_, key, _ = strings.Cut(resp.Header.Get("Location"), "/#key=")
	if cookie == "" || key == "" {
		t.Fatalf("sign-in: status %d, cookie %q, Location %q; want a cookie and /#key=<page key>",
			resp.StatusCode, cookie, resp.Header.Get("Location"))
	}
	return cookie, key
}

func TestWeb_AuthCredentialFamily(t *testing.T) {
	fe, _, tok := newTestWeb(t)
	srv := httptest.NewServer(fe.handler())
	defer srv.Close()
	cookie, key := signIn(t, srv.URL, tok)

	for _, tc := range []struct {
		name   string
		cookie string // cookie value ("" = send no cookie)
		key    string // ?key= value
		query  string // ?token= value
		bearer string // Authorization bearer value
		want   int
	}{
		{"no credential", "", "", "", "", http.StatusUnauthorized},
		{"wrong cookie", "wrong", key, "", "", http.StatusUnauthorized},
		{"wrong key", cookie, "wrong", "", "", http.StatusUnauthorized},
		{"cookie without the key", cookie, "", "", "", http.StatusUnauthorized},
		{"key without the cookie", "", key, "", "", http.StatusUnauthorized},
		{"cookie and key swapped", key, cookie, "", "", http.StatusUnauthorized},
		{"cookie used as its own key", cookie, cookie, "", "", http.StatusUnauthorized},
		{"pre-upgrade cookie holding the token", tok, key, "", "", http.StatusUnauthorized},
		{"cookie as query token", "", "", cookie, "", http.StatusUnauthorized},
		{"cookie as bearer", "", "", "", cookie, http.StatusUnauthorized},
		{"key as query token", "", "", key, "", http.StatusUnauthorized},
		{"wrong query token", "", "", "wrong", "", http.StatusUnauthorized},
		{"wrong query token does not fall through", cookie, key, "wrong", "", http.StatusUnauthorized},
		{"wrong bearer", "", "", "", "wrong", http.StatusUnauthorized},
		{"cookie and key", cookie, key, "", "", http.StatusOK},
		{"valid query token", "", "", tok, "", http.StatusOK},
		{"valid bearer", "", "", "", tok, http.StatusOK},
		{"wrong cookie does not shadow a valid form", "wrong", "", tok, "", http.StatusOK},
	} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/state", nil)
		q := req.URL.Query()
		if tc.query != "" {
			q.Set("token", tc.query)
		}
		if tc.key != "" {
			q.Set("key", tc.key)
		}
		req.URL.RawQuery = q.Encode()
		if tc.cookie != "" {
			req.Header.Set("Cookie", webTokenCookie+"="+tc.cookie)
		}
		if tc.bearer != "" {
			req.Header.Set("Authorization", "Bearer "+tc.bearer)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.name, resp.StatusCode, tc.want)
		}
	}
}

// Cookies ignore ports: any server on this host is handed the console's cookie
// and can replay it with every header it likes. That must open nothing.
func TestWeb_CookieReplayedFromAnotherPort(t *testing.T) {
	web, _, in, voiceURL := newTestVoice(t, &stubVoiceASR{text: "x"})
	base, tok, _ := strings.Cut(voiceURL, "/voice?token=")
	inbox := make(chan Inbound, 8)
	web.inbox = inbox
	cookie, key := signIn(t, base, tok)
	if strings.Contains(cookie, tok) || strings.Contains(key, tok) {
		t.Fatalf("the browser holds the token: cookie %q, key %q", cookie, key)
	}

	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/state"},
		{http.MethodGet, "/events?conv=c1"},
		{http.MethodGet, "/subagents"},
		{http.MethodPost, "/msg"},
		{http.MethodPost, "/attach?name=a.png"},
		{http.MethodPost, "/rpc"},
		{http.MethodPost, "/voice"},
	} {
		for _, xtok := range []string{"", cookie} {
			req, _ := http.NewRequest(route.method, base+route.path, strings.NewReader(`{"text":"hi"}`))
			req.Header.Set("Cookie", webTokenCookie+"="+cookie)
			req.Header.Set("Origin", base)
			if xtok != "" {
				req.Header.Set(webTokenHeader, xtok)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("%s %s on a replayed cookie = %d, want 401", route.method, route.path, resp.StatusCode)
			}
		}
	}
	if len(inbox) != 0 || len(in) != 0 {
		t.Error("a replayed cookie reached the plane")
	}
}

// Restarting serve keeps browsers signed in; deleting the token file signs
// every one of them out.
func TestWeb_SessionFollowsTheTokenFile(t *testing.T) {
	fe, _, tok := newTestWeb(t)
	srv := httptest.NewServer(fe.handler())
	defer srv.Close()
	cookie, key := signIn(t, srv.URL, tok)

	restarted := func() int {
		next := httptest.NewServer(NewWeb(WebConfig{TokenPath: fe.cfg.TokenPath, StorePath: fe.cfg.StorePath}).handler())
		defer next.Close()
		req, _ := http.NewRequest(http.MethodGet, next.URL+"/state?key="+key, nil)
		req.Header.Set("Cookie", webTokenCookie+"="+cookie)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := restarted(); got != http.StatusOK {
		t.Errorf("after a restart = %d, want 200", got)
	}
	if err := os.Remove(fe.cfg.TokenPath); err != nil {
		t.Fatal(err)
	}
	if got := restarted(); got != http.StatusUnauthorized {
		t.Errorf("after deleting the token file = %d, want 401", got)
	}
}

func TestWeb_TokenFirstHopExchange(t *testing.T) {
	fe, _, tok := newTestWeb(t)
	srv := httptest.NewServer(fe.handler())
	defer srv.Close()
	cookie, key := signIn(t, srv.URL, tok)

	// No-redirect client so the 303 itself is observable.
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	for _, tc := range []struct {
		name         string
		url          string
		wantCode     int
		wantCookie   bool
		wantLocation string
	}{
		{"no token serves the page", "/", http.StatusOK, false, ""},
		{"wrong token serves the page, no cookie", "/?token=wrong-token-abcdef", http.StatusOK, false, ""},
		{"valid token 303-exchanges for a cookie", "/?token=" + tok, http.StatusSeeOther, true, "/#key=" + key},
	} {
		resp, err := noFollow.Get(srv.URL + tc.url)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.wantCode {
			t.Errorf("%s: status = %d, want %d", tc.name, resp.StatusCode, tc.wantCode)
		}
		if got := resp.Header.Get("Location"); got != tc.wantLocation {
			t.Errorf("%s: Location = %q, want %q (must never carry the token)", tc.name, got, tc.wantLocation)
		}
		cookies := resp.Cookies()
		if tc.wantCookie {
			if len(cookies) != 1 {
				t.Fatalf("%s: got %d Set-Cookie, want 1", tc.name, len(cookies))
			}
			c := cookies[0]
			if c.Name != webTokenCookie || c.Value != cookie {
				t.Errorf("%s: cookie = %s=%s, want %s=%s", tc.name, c.Name, c.Value, webTokenCookie, cookie)
			}
			// §5.2 attributes: HttpOnly; Secure(若 TLS — plain httptest,
			// so absent here); SameSite=Lax; Path=/.
			if !c.HttpOnly {
				t.Errorf("%s: cookie must be HttpOnly", tc.name)
			}
			if c.SameSite != http.SameSiteLaxMode {
				t.Errorf("%s: cookie SameSite = %v, want Lax", tc.name, c.SameSite)
			}
			if c.Path != "/" {
				t.Errorf("%s: cookie Path = %q, want /", tc.name, c.Path)
			}
			if c.Secure {
				t.Errorf("%s: Secure must be TLS-conditional (absent on plain http)", tc.name)
			}
		} else if len(cookies) != 0 {
			t.Errorf("%s: got %d Set-Cookie, want 0", tc.name, len(cookies))
		}
	}

	// End-to-end browser shape: a jar-following client opens the token'd
	// URL, lands on /, and every later request rides the cookie and the key.
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	resp, err := client.Get(srv.URL + "/?token=" + tok)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Request.URL.RequestURI() != "/" {
		t.Fatalf("post-exchange landing = %d %q, want 200 on /", resp.StatusCode, resp.Request.URL)
	}
	if !strings.Contains(string(body), "<html") {
		t.Error("post-exchange landing must render the embedded page")
	}
	resp, err = client.Get(srv.URL + "/state?key=" + key)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /state on the exchanged cookie and key = %d, want 200", resp.StatusCode)
	}
}

func TestWeb_WriteGate(t *testing.T) {
	fe, _, tok := newTestWeb(t)
	srv := httptest.NewServer(fe.handler())
	defer srv.Close()

	cookie, key := signIn(t, srv.URL, tok)
	post := func(cookie, query, origin, xtok string) int {
		url := srv.URL + "/msg?key=" + key
		if query != "" {
			url = srv.URL + "/msg?token=" + query
		}
		req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(`{"text":"hi"}`))
		if cookie != "" {
			req.Header.Set("Cookie", webTokenCookie+"="+cookie)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if xtok != "" {
			req.Header.Set(webTokenHeader, xtok)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	self := srv.URL // the request's own origin (http://127.0.0.1:<port>)

	for _, tc := range []struct {
		name           string
		cookie, query  string
		origin, xtoken string
		want           int
	}{
		{"browser session: no Origin, no X-Seek-Token", cookie, "", "", "", http.StatusForbidden},
		{"browser session + cross-site Origin", cookie, "", "http://attacker.example", "", http.StatusForbidden},
		{"browser session + wrong X-Seek-Token", cookie, "", "", "wrong", http.StatusForbidden},
		{"browser session + same-origin Origin", cookie, "", self, "", http.StatusAccepted},
		{"browser session + valid X-Seek-Token", cookie, "", "", tok, http.StatusAccepted},
		{"query token (script face), no Origin", "", tok, "", "", http.StatusAccepted},
	} {
		if got := post(tc.cookie, tc.query, tc.origin, tc.xtoken); got != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestWeb_HostAllowed(t *testing.T) {
	for _, tc := range []struct {
		host string
		want bool
	}{
		// The client's own shapes: direct loopback (any port), the
		// tailnet TCP-forward posture (tailnet IP host), portless
		// default-port forms, case-insensitive localhost.
		{"127.0.0.1:8790", true},
		{"127.0.0.2:54321", true},
		{"localhost:8790", true},
		{"LOCALHOST:8790", true},
		{"localhost", true},
		{"127.0.0.1", true},
		{"[::1]:8790", true},
		{"100.80.25.74:8790", true}, // tailnet CGNAT forward (§5.4)
		{"100.64.0.0:8790", true},
		{"100.127.255.254:1", true},
		// Rebinding and strays: names (the rebinding weapon), LAN /
		// public / just-outside-CGNAT literals, empty, and names that
		// merely CONTAIN an allowed literal.
		{"attacker.example", false},
		{"attacker.example:8790", false},
		{"127.0.0.1.evil.example:8790", false},
		{"sub.localhost:8790", false},
		{"192.168.1.5:8790", false},
		{"8.8.8.8:8790", false},
		{"100.63.255.254:8790", false}, // one below the CGNAT block
		{"100.128.0.1:8790", false},    // one above it
		{"", false},
	} {
		if got := hostAllowed(tc.host); got != tc.want {
			t.Errorf("hostAllowed(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}

// TestWeb_HostGateWrapsEverything: the rebinding 403 lands BEFORE auth
// (gateHost sits outside the mux, §5.3) — even a request bearing the
// real token is refused while its Host names the attacker.
func TestWeb_HostGateWrapsEverything(t *testing.T) {
	fe, _, tok := newTestWeb(t)
	srv := httptest.NewServer(fe.handler())
	defer srv.Close()

	for _, tc := range []struct {
		name string
		host string
		path string
		want int
	}{
		{"rebinding host on the page", "attacker.example", "/", http.StatusForbidden},
		{"rebinding host on a token'd write", "attacker.example:8790", "/msg?token=" + tok, http.StatusForbidden},
		{"localhost host passes to the page", "localhost", "/", http.StatusOK},
	} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+tc.path, nil)
		req.Host = tc.host
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.name, resp.StatusCode, tc.want)
		}
	}
}
