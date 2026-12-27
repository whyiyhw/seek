package controlplane

// Web frontend MVP tests (card c_qucxtu acceptance): the handler-level
// contract via httptest — the embedded page, the token gate on POST
// /msg, the inbound pushed by a valid POST, and one SSE reply injected
// through Send. A Run-lifecycle test covers the real listener + banner
// + ctx shutdown. Real-browser smoke stays a post-merge action (the
// card parks it with the main session).

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
)

// newTestWeb builds a WebFrontend wired to temp paths and a known
// token, with the inbox channel a test drains manually.
//
// SEEK_HOME is isolated here for the whole web surface (butler c_7vpiz5,
// 坑8). Today /attach stages under the serve dir derived from StorePath —
// no path resolver reaches ~/.seek — so this is belt-and-braces rather
// than a fix for a live leak: it keeps any FUTURE paths.* call in a web
// handler from landing in the developer's real ~/.seek (the ACP
// fileroute leak shape, cmd/seek/acp_test.go).
func newTestWeb(t *testing.T) (*WebFrontend, chan Inbound, string) {
	t.Helper()
	// Default (not override): a test that already pinned SEEK_HOME to a
	// dir it also hand-writes fixtures into keeps its own home.
	if os.Getenv("SEEK_HOME") == "" {
		t.Setenv("SEEK_HOME", t.TempDir())
	}
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "web.token")
	if err := os.WriteFile(tokenPath, []byte("test-token-0123456789abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	fe := NewWeb(WebConfig{
		TokenPath: tokenPath,
		StorePath: filepath.Join(dir, "bindings.json"),
	})
	in := make(chan Inbound, 8)
	fe.inbox = in
	return fe, in, "test-token-0123456789abcdef"
}

func TestWeb_RootServesEmbeddedPage(t *testing.T) {
	fe, _, _ := newTestWeb(t)
	srv := httptest.NewServer(fe.handler())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("GET / content-type = %q, want text/html", ct)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body, webPage) {
		t.Errorf("GET / must serve the embedded page verbatim (got %d of %d bytes)", len(body), len(webPage))
	}
}

func TestWeb_MsgRequiresToken(t *testing.T) {
	fe, _, _ := newTestWeb(t)
	srv := httptest.NewServer(fe.handler())
	defer srv.Close()

	post := func(url string) *http.Response {
		resp, err := http.Post(url, "application/json", strings.NewReader(`{"text":"hi"}`))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	if resp := post(srv.URL + "/msg"); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("POST /msg without token = %d, want 401", resp.StatusCode)
	}
	if resp := post(srv.URL + "/msg?token=wrong"); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("POST /msg with wrong token = %d, want 401", resp.StatusCode)
	}
	if resp := post(srv.URL + "/msg?token=test-token-0123456789abcdef"); resp.StatusCode != http.StatusAccepted {
		t.Errorf("POST /msg with valid query token = %d, want 202", resp.StatusCode)
	}

	// The header path must work too (butler /today precedent: either).
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/msg", strings.NewReader(`{"text":"hi"}`))
	req.Header.Set("Authorization", "Bearer test-token-0123456789abcdef")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Errorf("POST /msg with Bearer header = %d, want 202", resp.StatusCode)
	}
}

func TestWeb_MsgPushesInbound(t *testing.T) {
	fe, in, _ := newTestWeb(t)
	srv := httptest.NewServer(fe.handler())
	defer srv.Close()

	resp, err := http.Post(srv.URL+"/msg?token=test-token-0123456789abcdef",
		"application/json", strings.NewReader(`{"text":"/bind ~/code/foo"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", resp.StatusCode)
	}

	select {
	case m := <-in:
		if want := webConvID(); m.Conv != want {
			t.Errorf("inbound conv = %q, want %q", m.Conv, want)
		}
		if m.Text != "/bind ~/code/foo" {
			t.Errorf("inbound text = %q, want the slash command passed through verbatim", m.Text)
		}
		if !m.DirectAt {
			t.Error("browser messages are always direct: DirectAt must be true")
		}
		if m.EventID != "" {
			t.Error("EventID must stay empty — distinct messages are never deduped")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no Inbound arrived on the plane channel")
	}
}

func TestWeb_MsgRejectsEmptyAndGarbage(t *testing.T) {
	fe, _, _ := newTestWeb(t)
	srv := httptest.NewServer(fe.handler())
	defer srv.Close()

	for name, body := range map[string]string{
		"empty text":  `{"text":"   "}`,
		"not json":    `hello`,
		"wrong shape": `[1,2,3]`,
	} {
		resp, err := http.Post(srv.URL+"/msg?token=test-token-0123456789abcdef", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, resp.StatusCode)
		}
	}
}

func TestWeb_SSEReceivesInjectedReply(t *testing.T) {
	fe, _, _ := newTestWeb(t)
	srv := httptest.NewServer(fe.handler())
	defer srv.Close()

	// Stream the SSE endpoint, then inject one reply through Send —
	// the port the router delivers replies through — and assert the
	// exact event-json arrives.
	resp, err := http.Get(srv.URL + "/events?token=test-token-0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /events status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("content-type = %q, want text/event-stream", ct)
	}

	type sseEvent struct {
		Conv string `json:"conv"`
		Text string `json:"text"`
	}
	got := make(chan sseEvent, 1)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			line := sc.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue // "retry:", heartbeat comments, blank lines
			}
			var ev sseEvent
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err == nil {
				got <- ev
			}
		}
	}()

	// The 200 implies the subscriber is registered (handleEvents
	// subscribes before its first flush); the retry loop is belt and braces.
	want := Reply{Text: "已绑定项目 /tmp/demo。\n第二行"}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if err := fe.Send(context.Background(), webConvID(), want); err != nil {
			t.Fatalf("Send: %v", err)
		}
		select {
		case ev := <-got:
			if ev.Text != want.Text {
				t.Errorf("sse text = %q, want %q (multi-line must survive as escaped JSON)", ev.Text, want.Text)
			}
			if ev.Conv != string(webConvID()) {
				t.Errorf("sse conv = %q, want %q", ev.Conv, webConvID())
			}
			return
		case <-time.After(100 * time.Millisecond):
			if time.Now().After(deadline) {
				t.Fatal("no SSE event arrived within 2s of Send")
			}
		}
	}
}

func TestWeb_SendWithoutSubscriberDrops(t *testing.T) {
	fe, _, _ := newTestWeb(t)
	if err := fe.Send(context.Background(), webConvID(), Reply{Text: "nobody home"}); err != nil {
		t.Errorf("Send with zero subscribers must be a no-op success, got %v", err)
	}
}

func TestWeb_StateReflectsBinding(t *testing.T) {
	fe, _, _ := newTestWeb(t)
	srv := httptest.NewServer(fe.handler())
	defer srv.Close()

	get := func() map[string]any {
		resp, err := http.Get(srv.URL + "/state?token=test-token-0123456789abcdef")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var m map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if m := get(); m["bound"] != false {
		t.Errorf("fresh conversation must be unbound, got %v", m)
	}
	fe.store.Put(Binding{ConvID: webConvID(), ProjectPath: "/tmp/demo"})
	m := get()
	if m["bound"] != true || m["project"] != "/tmp/demo" {
		t.Errorf("after Put, state = %v, want bound /tmp/demo", m)
	}

	// No token → 401 like every stateful route.
	resp, err := http.Get(srv.URL + "/state")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /state without token = %d, want 401", resp.StatusCode)
	}
}

func TestWeb_RunLifecycle(t *testing.T) {
	dir := t.TempDir()
	fe := NewWeb(WebConfig{
		Addr:      freeAddr(t),
		TokenPath: filepath.Join(dir, "web.token"),
		StorePath: filepath.Join(dir, "bindings.json"),
		Banner:    &strings.Builder{},
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	in := make(chan Inbound, 1)
	go func() { done <- fe.Run(ctx, in) }()

	// Wait for the listener by polling the token-less GET / — polling
	// the banner Builder instead would race Run's write. The token file
	// is written before the listener opens, so once / answers it exists.
	deadline := time.Now().Add(3 * time.Second)
	for {
		resp, err := http.Get("http://" + fe.cfg.Addr + "/")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("web frontend never came up")
		}
		time.Sleep(10 * time.Millisecond)
	}
	info, err := os.Stat(filepath.Join(dir, "web.token"))
	if err != nil {
		t.Fatalf("token file: %v", err)
	}
	// POSIX mode assertion is Unix-only: Windows chmod is advisory,
	// Go reports the default 0666 there (same convention as
	// bindings_test.go).
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("token file mode = %v, want 0600", info.Mode().Perm())
	}
	tokBytes, err := os.ReadFile(filepath.Join(dir, "web.token"))
	if err != nil || len(strings.TrimSpace(string(tokBytes))) < 16 {
		t.Errorf("token file content: %d bytes (%v), want ≥16", len(tokBytes), err)
	}

	resp, err := http.Post("http://"+fe.cfg.Addr+"/msg?token="+strings.TrimSpace(string(tokBytes)),
		"application/json", strings.NewReader(`{"text":"hi"}`))
	if err != nil {
		t.Fatalf("live POST: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Errorf("live POST status = %d, want 202", resp.StatusCode)
	}
	select {
	case m := <-in:
		if m.Conv != webConvID() {
			t.Errorf("live inbound conv = %q", m.Conv)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("live POST never reached the plane channel")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run on ctx cancel = %v, want nil (clean shutdown)", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after ctx cancel")
	}

	// Banner assertions AFTER Run returned: the done channel gives the
	// happens-before edge, so reading the Builder is race-free now.
	if s, ok := fe.cfg.Banner.(*strings.Builder); ok {
		line := strings.TrimSpace(s.String())
		if !strings.Contains(line, "http://"+fe.cfg.Addr+"/?token=") {
			t.Errorf("banner %q must be the loopback URL with the token", line)
		}
	} else {
		t.Error("test wiring: Banner must be a *strings.Builder")
	}
}

// TestWeb_PageAvoidsHTMLParsingSinks pins the XSS discipline (PRD §5.5,
// card c_iha3fr acceptance): model output reaches the DOM only via
// createElement/createTextNode/textContent — the embedded page AND its
// static assets (the markdown renderer is a resident since W5) must
// contain no HTML-string parsing sink, not even in a comment (a
// mention is a temptation; the static check is belt and braces).
func TestWeb_PageAvoidsHTMLParsingSinks(t *testing.T) {
	srcs := map[string]string{"page": string(webPage)}
	for _, e := range []string{"markdown.js"} {
		b, err := webStatic.ReadFile("static/" + e)
		if err != nil {
			t.Fatalf("static asset %s missing from embed: %v", e, err)
		}
		srcs[e] = string(b)
	}
	for name, src := range srcs {
		for _, sink := range []string{"innerHTML", "insertAdjacentHTML", "document.write"} {
			if strings.Contains(src, sink) {
				t.Errorf("%s references %q — text must reach the DOM via textContent/createTextNode only (§5.5)", name, sink)
			}
		}
	}
	// Positive pin: the W5 markdown renderer must exist as the first
	// static asset and build <pre> through the DOM API (regression
	// guard against a future "simpler" HTML-string rewrite).
	if !strings.Contains(srcs["markdown.js"], "document.createElement('pre')") {
		t.Error("static/markdown.js lost the fenced-code renderer (document.createElement('pre'))")
	}
}

// TestWeb_PageSessionsBrowser pins the W4.4 asset-plane UI contract: the
// embedded page consumes exactly the merged W4.2 method set over /rpc and
// walks messages by cursor. A method rename on either side strands the
// browser silently (a dead button, not a crash), so the names are pinned
// here against the page the same way the renderer is pinned above.
// (W5 c_txz6vz kept the data plane verbatim — only the chrome moved from
// a popup pane to the persistent sidebar, so these pins still hold.)
func TestWeb_PageSessionsBrowser(t *testing.T) {
	page := string(webPage)
	for _, need := range []string{
		"session/list",     // list pane
		"session/get",      // detail meta line
		"session/messages", // paginated message body
		"next_cursor",      // cursor pagination walked, not whole-file
		"加载更多",             // the load-more affordance exists
		"q('/rpc')",        // rides the same token'd /rpc route as chat
		"MSG_PAGE = 50",    // page size matches the server default (messagesDefaultLimit)
	} {
		if !strings.Contains(page, need) {
			t.Errorf("embedded page lost the sessions browser piece %q (W4.4)", need)
		}
	}
	// The chat plane must survive the browser's addition untouched: the
	// browse toggle hides chat by class, it never unmounts it.
	for _, keep := range []string{"id=\"form\"", "id=\"list\"", "addEventListener('submit'"} {
		if !strings.Contains(page, keep) {
			t.Errorf("embedded page lost the chat-plane piece %q — W4.4 must be additive", keep)
		}
	}
}

// TestWeb_PagePaneEntriesWired pins the five top-bar pane entries' click
// wiring. The audit entry lost its listener in a merge (the `panes.hooks`
// table kept the button, so every table-shaped pin stayed green) and only
// a real-browser hooksaudit run caught it — c_25d2ey. A string pin per
// entry is cheap; a missing line here is a dead entry.
func TestWeb_PagePaneEntriesWired(t *testing.T) {
	page := string(webPage)
	for _, need := range []string{
		"memBtn.addEventListener('click', () => togglePane('memory'))",
		"statBtn.addEventListener('click', () => togglePane('stats'))",
		"agentsBtn.addEventListener('click', () => togglePane('agents'))",
		// W6-6: the settings entry opens the MODAL, not a middle-pane face.
		"settingsBtn.addEventListener('click', toggleSettings)",
		"hkBtn.addEventListener('click', () => togglePane('hooks'))",
	} {
		if !strings.Contains(page, need) {
			t.Errorf("pane entry lost its click wiring: %q (a dead top-bar entry)", need)
		}
	}
}

// TestWeb_PageSessionSidebar pins the left rail: the W5 card (c_txz6vz)
// made it persistent, and the workspace-tree card turned it into a
// TWO-LEVEL tree (workspace headers over session rows). What survives
// verbatim from W5 is pinned here — the rail, the collapse affordance
// with its localStorage bit and narrow-viewport default, the search box,
// the row paging, and the transcript swap on row click. The ＋新建 that
// used to live in the header moved onto each workspace header (its wire
// text is pinned in TestWeb_PageCommandSurface). It also asserts the
// retired W4.4 popup left no dead references behind: no browse button,
// no sess-view class, no sessions entry in the pane switcher.
func TestWeb_PageSessionSidebar(t *testing.T) {
	page := string(webPage)
	for _, need := range []string{
		"id=\"side\"",                   // the rail itself
		"id=\"side-toggle\"",            // collapse affordance
		"id=\"side-search\"",            // title/workspace filter input
		"id=\"side-ws-new\"",            // 新建工作区 (the tree's complement)
		"seek-side-collapsed",           // the remembered bit's key
		"localStorage.setItem(SIDE_KEY", // ... written back on toggle
		"innerWidth < 1024",             // narrow viewport defaults to collapsed
		"SESS_PAGE = 30",                // row page size (filter+page are client-side)
		"viewing",                       // W6-5 history view body class (was sess-detail)
		// the tree itself: groups, collapsed-group memory, the two gestures
		"wsGroups", "ws-head", "WS_CLOSED_KEY", "treeBind", "treeNewSession",
		// W6-5: click-a-session enters the history view; lazy /resume keeps
		// the browse-vs-continue safety (see TestWeb_PageLazyResumeW65)
		"viewing", `id="hist"`,
	} {
		if !strings.Contains(page, need) {
			t.Errorf("embedded page lost the sidebar piece %q (W5 c_txz6vz / workspace tree)", need)
		}
	}
	// Acceptance ③ — the 📚 popup code is retired with no dead references.
	for _, gone := range []string{"browse-btn", "sess-view", "togglePane('sessions'"} {
		if strings.Contains(page, gone) {
			t.Errorf("embedded page still carries the retired W4.4 popup piece %q (W5 c_txz6vz must leave no dead reference)", gone)
		}
	}
	// The header ＋新建 that W5 shipped is retired in favour of per-header ＋
	// (a click on the old id would now be a no-op button — silently dead).
	// W6-2 (c_onxxge) reintroduces #side-new as the sidebar's full-width
	// primary action (dsh shape) — this time wired to /new · openDirPicker,
	// so the W5 prohibition is lifted; the per-workspace ＋ stays too.

}

// TestWeb_PageThemeSettings pins the W5 theme/settings card (c_ni7mzw):
// the two token blocks and the single-attribute switch, the head
// bootstrap that runs BEFORE the stylesheet (that ordering is the whole
// anti-FOUC mechanism — a <script> after <style> would flash), the
// three-state runtime, and the settings panel that consumes the
// `settings/get` snapshot and EDITS it through `settings/set`
// (c_o4v4h7 — every control writes on change, the model menu comes from
// `settings/models`). Also pins the no-naked-colour rule: the
// style block must not carry raw hex outside the two token blocks, or a
// new component would silently stop following the theme.
func TestWeb_PageThemeSettings(t *testing.T) {
	page := string(webPage)
	for _, need := range []string{
		":root[data-theme=\"light\"]",        // the light token block exists
		"--seek-inset",                       // semantic token names, not hex at call sites
		"localStorage.getItem('seek-theme')", // remembered choice
		"localStorage.setItem(THEME_KEY",     // ... written on toggle
		"localStorage.removeItem(THEME_KEY)", // system state = no remembered value
		"prefers-color-scheme: light",        // system follow
		"dataset.mode",                       // the three-state button group
		"settings/get",                       // the read-only snapshot method
		"id=\"set-body\"",                    // settings pane container
		"id=\"set-btn\"",                     // nav entry
	} {
		if !strings.Contains(page, need) {
			t.Errorf("embedded page lost the theme/settings piece %q (W5 c_ni7mzw)", need)
		}
	}
	// Anti-FOUC ordering: the bootstrap block must come BEFORE <style>.
	// Anything else means the first paint uses the default theme and the
	// attribute lands afterwards — exactly the flash this card removes.
	// (The "<style>" search starts at the tag itself: prose higher in the
	// <head> names the tag too.)
	style := strings.Index(page, "\n<style>\n")
	boot := strings.Index(page, "localStorage.getItem('seek-theme')")
	if boot < 0 || style < 0 {
		t.Fatalf("page shape changed: boot=%d style=%d", boot, style)
	}
	if boot > style {
		t.Errorf("theme bootstrap (%d) sits AFTER <style> (%d) — that is the FOUC this card must remove", boot, style)
	}
	// Two token blocks, and the light one flips color-scheme too (native
	// scrollbars/form controls follow it).
	if strings.Count(page, "color-scheme:") < 2 {
		t.Errorf("want a color-scheme declaration per theme (dark + light)")
	}
	// No naked colour outside the token blocks: component rules must all
	// go through var(--seek-*), or the next component silently ignores
	// the theme. The two palette blocks are the exemption (they ARE the
	// palette), so the check starts after the light block's last line.
	styleEnd := strings.Index(page, "</style>")
	palAnchor := strings.Index(page, "--seek-shadow:0 4px 14px rgba(0,0,0,.12);")
	if styleEnd < 0 || palAnchor < 0 {
		t.Fatalf("palette shape changed: styleEnd=%d palAnchor=%d", styleEnd, palAnchor)
	}
	palEnd := strings.Index(page[palAnchor:], "}")
	if palEnd < 0 {
		t.Fatal("light token block unterminated")
	}
	rest := page[palAnchor+palEnd : styleEnd]
	if m := hexColourRE.FindString(rest); m != "" {
		t.Errorf("component CSS carries a naked colour %q — use a var(--seek-*) token so both themes follow", m)
	}
}

// hexColourRE matches #rgb / #rrggbb literals in CSS.
var hexColourRE = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)

// TestWeb_PageStreamingBubble pins the W2.1 chat increment: the page
// folds the W1.4 named SSE events into a streaming bubble — deltas
// accumulate per run id, tool calls render as folded single-line
// status rows — and the run-bearing reply replaces the whole bubble
// with the authoritative final text. The event names are the §2.5
// wire contract: a rename on either side silently strands the bubble
// (an eternal caret, not a crash), so both ends are pinned to the
// page the same way the renderer and the sessions browser are above.
func TestWeb_PageStreamingBubble(t *testing.T) {
	page := string(webPage)
	for _, need := range []string{
		"addEventListener('delta'",     // fold text deltas by run id
		"addEventListener('tool'",      // fold tool status rows by run id
		"runs.get(m.run)",              // reply close-out keys the live run
		"classList.remove('streaming'", // caret stops at close-out
		"renderBody(r.el, m.text)",     // authoritative text replaces the preview
		"replaceChildren()",            // re-render path clears before rebuilding
	} {
		if !strings.Contains(page, need) {
			t.Errorf("embedded page lost the streaming-bubble piece %q (W2.1)", need)
		}
	}
	// The pre-W2.1 reply path must survive: run-less replies (command
	// acks, dropped-frame fallback) still render as plain messages.
	for _, keep := range []string{"addMsg('seek', m.text)", "addEventListener('submit'"} {
		if !strings.Contains(page, keep) {
			t.Errorf("embedded page lost the plain-reply piece %q — W2.1 must be additive", keep)
		}
	}
}

// TestWeb_PageStopButton pins the c_5m3fm6 dsh-InputBar alignment: while
// a streamed run is live the SEND key becomes the STOP key. The fork
// lives at the click layer — a submit event names #send as the
// submitter for Enter's implicit submission too, so click vs Enter
// cannot be told apart at submit — and the stop click sends the SAME
// /cancel command text as the top bar. The armed run's run-bearing ack
// closes the bubble WITHOUT the authoritative replace (on an
// interrupted run the accumulated deltas ARE the content): a cut
// marker is appended instead, stream state resets, and the key state
// follows the run table (first stream event flips it, close-out
// reverts it — no stop key when idle).
func TestWeb_PageStopButton(t *testing.T) {
	page := string(webPage)
	for _, need := range []string{
		"renderSend()",                  // key state is a function of the run table
		"runs.size > 0",                 // busy = a live streamed run
		"classList.toggle('stop'",       // the visual stop state
		"send.addEventListener('click'", // the fork sits at click, before submit
		"sendText('/cancel', false)",    // stop click = the /cancel command text
		"m.run === stopping",            // interrupted close keys the armed run
		"—— 已中断 ——",                     // the cut marker keeps the partial
	} {
		if !strings.Contains(page, need) {
			t.Errorf("embedded page lost the stop-button piece %q (c_5m3fm6)", need)
		}
	}
	// Additivity: the plain send/stream paths must survive — Enter with a
	// draft still submits (conv-gate queuing is prior semantics).
	for _, keep := range []string{"addEventListener('submit'", "renderBody(r.el, m.text)"} {
		if !strings.Contains(page, keep) {
			t.Errorf("embedded page lost the prior send/stream piece %q — c_5m3fm6 must be additive", keep)
		}
	}
}

// pageFuncBody returns the source of a top-level JS function in the
// embedded page: from its declaration line (sig, e.g. "function
// closePhantom(") to the first "\n}\n" — a closing brace at column 0,
// which inside this page means the end of a top-level function. Fails
// when the declaration is gone: a renamed/deleted function is exactly
// what the pins below exist to catch.
//
// Why scope the assertions instead of a page-wide Contains: a page-wide
// check passes as soon as ANY code in the file spells the token, so a
// moved or rewritten function keeps the test green while the behaviour
// it pinned is gone.
func pageFuncBody(t *testing.T, page, sig string) string {
	t.Helper()
	i := strings.Index(page, sig)
	if i < 0 {
		t.Fatalf("embedded page lost the %q declaration", sig)
	}
	rest := page[i:]
	if j := strings.Index(rest, "\n}\n"); j > 0 {
		return rest[:j+2]
	}
	t.Fatalf("%q has no closing brace at column 0 — page structure changed shape", sig)
	return "" // unreachable
}

// TestWeb_PagePhantomRunResetsStopKey pins c_6mbjfq: the stop key must
// not stay stuck at ⏹ when a run's close-out frame was lost.
//
// The bug: SSE replays nothing, so a run that ends while the page is
// disconnected leaves the client-side run table holding an entry whose
// close-out never arrives — renderSend keeps reading runs.size > 0 and
// the send key stays a stop key forever. Clicking it sends /cancel,
// which the server answers run-less ("当前没有正在运行的任务。") — and
// the pre-fix page dropped that answer on the plain-message path
// without touching the table, so the key never recovered.
//
// The fix is client-only and adds no mechanism: reuse the c_5m3fm6
// "armed run" slot. A /cancel that comes back run-less is proof the
// server had no run left to interrupt, i.e. the armed run is over and
// only its close-out is missing — so close that entry the way an
// interrupted run is closed (keep the partial, mark it) and let
// renderSend take its runs.size = 0 branch.
//
// Rejected alternative (recorded here because the shape recurs): clear
// the run table on every (re)connect. EventSource reconnects on ANY
// transient blip, so that would drop the bookkeeping of a genuinely
// live run mid-stream — its later deltas would open a second bubble and
// the half already on screen would be orphaned. Age-based pruning needs
// per-run timestamps plus a sweep, i.e. a new resident mechanism.
func TestWeb_PagePhantomRunResetsStopKey(t *testing.T) {
	page := string(webPage)

	// The close helper itself: leaves the table, disarms /cancel at it,
	// reuses the c_5m3fm6 preserving close, and lets renderSend follow.
	body := pageFuncBody(t, page, "function closePhantom(")
	for _, need := range []string{
		"runs.delete(id)",                  // the phantom leaves the run table
		"if (lastRun === id) lastRun = ''", // …and stops arming /cancel at it
		"r.el.classList.remove('streaming')",
		"—— 已中断 ——",    // a lost close-out is still an interrupted run
		"renderSend()", // key state follows the table → runs.size = 0 → 发送
	} {
		if !strings.Contains(body, need) {
			t.Errorf("closePhantom lost %q — the phantom run would never leave the table (c_6mbjfq)", need)
		}
	}

	// The trigger is the armed /cancel's run-less answer — and only when
	// a stop was actually armed. Resetting on every run-less reply would
	// flip the key back to 发送 under a genuinely live run whenever some
	// other command's ack (commands skip the executor gate) lands
	// mid-stream.
	i := strings.Index(page, "} else if (m.text) {")
	if i < 0 {
		t.Fatal("page lost the run-less reply branch — the fix has nowhere to fire")
	}
	rest := page[i:]
	j := strings.Index(rest, "if (m.session_id)")
	if j < 0 {
		t.Fatal("page lost the session_id fold after the reply branches")
	}
	branch := rest[:j]
	for _, need := range []string{
		"if (stopping)", // gated on an armed run, never blanket
		"closePhantom(", // the armed run is closed as a phantom
		"stopping = ''", // and the arming is spent either way
	} {
		if !strings.Contains(branch, need) {
			t.Errorf("run-less /cancel answer does not reset the key: branch lost %q (c_6mbjfq)", need)
		}
	}

	// The rejected fix must stay rejected: a blunt table clear on
	// (re)connect drops live runs, and the page must carry no such call.
	if strings.Contains(page, "runs.clear()") {
		t.Error("page clears the whole run table — EventSource reconnects on any blip, so this orphans genuinely live bubbles (c_6mbjfq)")
	}
	// Additivity: the plain message path and the c_5m3fm6 run-bearing
	// close-out both survive the new branch.
	for _, keep := range []string{"addMsg('seek', m.text)", "m.run === stopping", "runs.delete(m.run)"} {
		if !strings.Contains(page, keep) {
			t.Errorf("embedded page lost the prior close-out piece %q — c_6mbjfq must be additive", keep)
		}
	}
}

// TestWeb_PageMemoryStats pins the W4.5 asset-plane UI contract: the
// page consumes exactly the W4.3 method set (memory/projects|list|get,
// stats/cache — plus W4.2's session/list as the stats picker) over the
// same /rpc route. A rename on either side strands a dead button, so
// the names are pinned against the page like the sessions set above.
func TestWeb_PageMemoryStats(t *testing.T) {
	page := string(webPage)
	for _, need := range []string{
		"memory/projects", // project picker
		"memory/list",     // entry list pane
		"memory/get",      // entry detail
		"stats/cache",     // the cache/cost view
		"cost_usd",        // cost is read server-priced, never computed here
		"q('/rpc')",       // rides the same token'd /rpc route
		"id=\"mem-proj\"", // the two pickers exist
		"id=\"stat-sess\"",
		// 未选条目时元信息行与标签行是空的——不兜底会留下两条只有 padding
		// 与下边框的空带（2026-11-27 复核实录）。
		"#mem-meta:empty, #mem-tags:empty { display: none; }",
	} {
		if !strings.Contains(page, need) {
			t.Errorf("embedded page lost the memory/stats piece %q (W4.5)", need)
		}
	}
	// Additivity: chat plane AND the sessions browser both survive the
	// W4.5 panes (the pane switcher hides by class, never unmounts).
	// W5 c_txz6vz moved the sessions list into the persistent sidebar
	// (the 📚 popup button retired), so the pin rides the sidebar ids.
	for _, keep := range []string{
		"id=\"form\"", "addEventListener('submit'",
		"id=\"sess-list\"", "id=\"side-toggle\"", "session/messages", "加载更多",
	} {
		if !strings.Contains(page, keep) {
			t.Errorf("embedded page lost the prior-plane piece %q — W4.5 must be additive", keep)
		}
	}
	// The client-never-prices rule (§2.5): rate math must not creep into
	// the page — fmtUSD formats magnitude, it does not price.
	if strings.Contains(page, "PerMTok") || strings.Contains(page, "pricing") {
		t.Errorf("embedded page carries pricing vocabulary — rate cards live only in internal/pricing (§2.5)")
	}
}

// TestWeb_PageStatsTrend pins the cross-session trend card (c_6xktw4):
// the page consumes stats/trend over the same /rpc route, draws with
// hand-written SVG (document.createElementNS, zero vendor — §4.2), keeps
// the hover readout + window switcher, carries an empty-state hint, and
// still never prices anything itself (§2.5).
func TestWeb_PageStatsTrend(t *testing.T) {
	page := string(webPage)
	for _, need := range []string{
		"stats/trend",        // the aggregation method
		"createElementNS",    // hand-drawn SVG, no chart library
		"id=\"trend-plot\"",  // the plot host
		"id=\"trend-tools\"", // window switcher + legend live here
		"trend-tip",          // hover readout (built at render time)
		"pointermove",        // hover interaction
		"TREND_WINDOWS",      // time-window switching
		"还没有历史会话",            // empty-state copy
		"折线需要 ≥2 个点",         // one-point boundary copy
		// fmtUSD 自带 $：成本行的标签写成 '$' 会渲染成「$ $0.00xx」（行首
		// 标签与悬停读数共用它，2026-11-27 复核实录）。
		"label: '成本', v: p => p.cost_usd || 0, f: fmtUSD",
	} {
		if !strings.Contains(page, need) {
			t.Errorf("embedded page lost the trend-chart piece %q (c_6xktw4)", need)
		}
	}
	// Zero-vendor (§4.2): no chart library may sneak in as an asset.
	for _, gone := range []string{"chart.js", "d3.min", "echarts", "plotly"} {
		if strings.Contains(strings.ToLower(page), gone) {
			t.Errorf("page references a chart vendor %q — the trend line is hand-drawn SVG (zero build chain)", gone)
		}
	}
	// The sidebar row's per-session cost is formatted server-priced data,
	// never a rate. W6-2 moved it from a visible .t2c cell into the row's
	// title tooltip (single-line rows); the pin follows the carrier.
	if !strings.Contains(page, "fmtUSD(s.cost_usd)") {
		t.Error("sidebar row lost its per-session cost readout (c_6xktw4 → W6-2 title tip)")
	}
	if strings.Contains(page, "PerMTok") || strings.Contains(page, "pricing.") {
		t.Error("page carries pricing vocabulary — cost_usd is read server-priced (§2.5)")
	}
}

// freeAddr grabs an OS-assigned loopback port and gives it back. The
// classic listen-close-reuse race is accepted: test-only, retry-free,
// and collisions on loopback within one test binary are near-zero.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return fmt.Sprintf("127.0.0.1:%d", ln.Addr().(*net.TCPAddr).Port)
}

// TestWeb_DefaultAddrPinned: the zero WebConfig resolves to the
// loopback default and DefaultWebAddr keeps its shipped value — both
// are compat surfaces (configs that omit web_addr; scripts and
// tailscale forwards that point at 127.0.0.1:8790). Temp paths keep
// the serve dir out of the picture; only Addr resolution is exercised.
func TestWeb_DefaultAddrPinned(t *testing.T) {
	if DefaultWebAddr != "127.0.0.1:8790" {
		t.Errorf("DefaultWebAddr = %q, want 127.0.0.1:8790 (compat pin)", DefaultWebAddr)
	}
	dir := t.TempDir()
	fe := NewWeb(WebConfig{
		TokenPath: filepath.Join(dir, "web.token"),
		StorePath: filepath.Join(dir, "bindings.json"),
	})
	if fe.cfg.Addr != DefaultWebAddr {
		t.Errorf("zero WebConfig addr = %q, want DefaultWebAddr", fe.cfg.Addr)
	}
}

// TestWeb_RunBadAddr: a malformed address fails Run's listen with the
// address in the error. The listen owns syntax and port-in-use
// validation (scope is gated earlier — TestWeb_AddrScope) and there is
// never a silent fallback to the default address. Run returns the
// listen error synchronously, before the serve loop parks, so the call
// needs no goroutine.
func TestWeb_RunBadAddr(t *testing.T) {
	dir := t.TempDir()
	const bad = "127.0.0.1:no-port-digits"
	fe := NewWeb(WebConfig{
		Addr:      bad,
		TokenPath: filepath.Join(dir, "web.token"),
		StorePath: filepath.Join(dir, "bindings.json"),
	})
	err := fe.Run(context.Background(), make(chan Inbound, 1))
	if err == nil || !strings.Contains(err.Error(), bad) {
		t.Fatalf("bad addr must fail Run naming the address, got %v", err)
	}
}

// TestWeb_AddrScope: the three states of the web_addr allowlist
// (2026-11-15 decision, c_x7ehom rework) — loopback passes, tailnet
// CGNAT passes, everything else is refused with the address named.
// Boundary IPs pin the /10 mask: 100.63.x and 100.128.x are NOT
// tailnet. 127.0.0.2 documents that the whole 127/8 is loopback.
func TestWeb_AddrScope(t *testing.T) {
	for _, tc := range []struct {
		addr string
		ok   bool // want allowed
	}{
		// Loopback family.
		{"127.0.0.1:8790", true},
		{"127.0.0.2:8790", true},
		{"[::1]:8790", true},
		{"localhost:8790", true},
		{"LOCALHOST:8790", true},
		// Tailnet CGNAT 100.64.0.0/10, boundaries included.
		{"100.64.0.0:8790", true},
		{"100.80.25.74:8790", true},
		{"100.127.255.254:8790", true},
		// Everything else: all-interfaces, LAN, public, just outside
		// the CGNAT block, and arbitrary hostnames.
		{"0.0.0.0:8790", false},
		{"[::]:8790", false},
		{":8790", false}, // empty host = every interface
		{"192.168.1.5:8790", false},
		{"8.8.8.8:8790", false},
		{"100.63.255.254:8790", false}, // one below the CGNAT block
		{"100.128.0.1:8790", false},    // one above it
		{"example.com:8790", false},
	} {
		err := checkWebAddr(tc.addr)
		if tc.ok {
			if err != nil {
				t.Errorf("checkWebAddr(%q) = %v, want allowed", tc.addr, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("checkWebAddr(%q) = nil, want refusal", tc.addr)
			continue
		}
		if !strings.Contains(err.Error(), tc.addr) {
			t.Errorf("refusal must name the address %q, got %v", tc.addr, err)
		}
		if !strings.Contains(err.Error(), "100.64.0.0/10") {
			t.Errorf("refusal must state the allowlist for %q, got %v", tc.addr, err)
		}
	}
	// Syntax stays the listen's business (TestWeb_RunBadAddr): an
	// address SplitHostPort cannot cut is out of the scope check's
	// jurisdiction and must fall through untouched.
	if err := checkWebAddr("127.0.0.1:not-a-port"); err != nil {
		t.Errorf("scope check must not judge syntax, got %v", err)
	}
}

// TestWeb_RunForbiddenAddr: a well-formed but out-of-scope web_addr
// (0.0.0.0) never reaches a listener — NewWeb's deferred cfgErr
// surfaces synchronously from Run, naming the address and the
// allowlist (the servecli plane-level exit is TestServePlane_
// BadWebAddrFails in internal/servecli).
func TestWeb_RunForbiddenAddr(t *testing.T) {
	dir := t.TempDir()
	const bad = "0.0.0.0:8790"
	fe := NewWeb(WebConfig{
		Addr:      bad,
		TokenPath: filepath.Join(dir, "web.token"),
		StorePath: filepath.Join(dir, "bindings.json"),
	})
	err := fe.Run(context.Background(), make(chan Inbound, 1))
	if err == nil || !strings.Contains(err.Error(), bad) {
		t.Fatalf("out-of-scope addr must fail Run naming the address, got %v", err)
	}
	if !strings.Contains(err.Error(), "100.64.0.0/10") {
		t.Errorf("refusal must state the allowlist, got %v", err)
	}
}

// auditIndentREs read the two halves of the audit row's continuation indent
// off the breakpoint block: the row's padding-left, then the timestamp's
// negative margin-left. auditFontREs match a font shorthand/family/size
// declaration inside any .hk-row {…} / .hk-ts {…} rule — the properties that
// would make the two `ch` lengths resolve differently.
var auditIndentREs = []*regexp.Regexp{
	regexp.MustCompile(`\.hk-row \{[^{}]*\bpadding-left:\s*([^;}]+);`),
	regexp.MustCompile(`\.hk-row \.hk-ts \{ margin-left:\s*-([^;}]+);`),
}

var auditFontREs = []*regexp.Regexp{
	regexp.MustCompile(`\.hk-row \{[^{}]*\bfont(?:-family|-size)?\s*:`),
	regexp.MustCompile(`\.hk-ts \{[^{}]*\bfont(?:-family|-size)?\s*:`),
}

// cssRuleAt returns the first rule whose selector text matches `sel` up to
// its closing brace (used to pin one rule's properties without substring
// guessing across the whole page).
func cssRuleAt(page, sel string) string {
	i := strings.Index(page, sel)
	if i < 0 {
		return ""
	}
	end := strings.Index(page[i:], "}")
	if end < 0 {
		return ""
	}
	return page[i : i+end]
}

// cssBlockAt returns the body of the CSS block opening with `open` (the
// string up to and including its opening "{"), brace-matched so an assertion
// can say "inside the ≤480px breakpoint" instead of "somewhere in the page".
// Comments are left alone — the selectors asserted off it are inside rules.
func cssBlockAt(page, open string) (string, error) {
	i := strings.Index(page, open)
	if i < 0 {
		return "", fmt.Errorf("%q not found", open)
	}
	start := strings.Index(page[i:], "{")
	if start < 0 {
		return "", fmt.Errorf("%q has no opening brace", open)
	}
	depth := 0
	for j := i + start; j < len(page); j++ {
		switch page[j] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return page[i:j], nil
			}
		}
	}
	return "", fmt.Errorf("%q block unterminated", open)
}

var (
	cssCommentRE   = regexp.MustCompile(`/\*[\s\S]*?\*/`)
	reFontSize     = regexp.MustCompile(`font-size:\s*([\d.]+)px`)
	reFontWeight   = regexp.MustCompile(`font-weight:\s*([\w.]+)`)
	reBorderRadius = regexp.MustCompile(`border-radius:\s*([\d.]+)px`)
)

// TestWeb_PageLazyResumeW65 pins the W6-5 click-to-enter flow (c_mo7quv):
// the read-only browser (#browser/#sess-detail/#sess-back/#sess-continue) is
// GONE, the history renders into #hist with the same four-form renderer, and
// — the load-bearing safety — sending from a viewed session routes through
// ensureContext, which posts "/resume <sid>" (or the lazy /new · /bind)
// BEFORE the body and gives up (keeping the draft) on failure.
func TestWeb_PageLazyResumeW65(t *testing.T) {
	page := string(webPage)
	for _, gone := range []string{"sess-continue", "sess-back", "sess-detail", `id="browser"`, `id="sess-msgs"`} {
		if strings.Contains(page, gone) {
			t.Errorf("page still carries the retired read-only browser piece %q (W6-5 must delete, not stack)", gone)
		}
	}
	// 看历史是内容态（2026-11-27 返工）：实时列表空着时 chat-empty-on 还挂着，
	// 空态布局（会话头绝对化/内容居中/composer 上浮）不能跟进历史视图。
	// 提示可见 + 看历史闸（同日二次返工，验证 blocker ③）：看历史态 #list 是
	// display:none，懒收口的提示/错误必须落到 #hist、错误行用红字；当前会话
	// 生成中时发送钮禁用（停止去实时视图做）。W6-5 主提交还连带删了「面板打开
	// 时聊天面让位」的规则（32 张面板镜头全破没人看，web-subagents 一族红）——
	// 找回并钉住；面板从看历史态进入时会话头/高亮回实时口径。
	for _, need := range []string{
		"ensureContext",      // the lazy-context split lives in one function
		"'/resume ' + sid",   // the resume POST is built before the body
		"pendingFresh",       // lazy /new · /bind for the new-session buttons
		"body.viewing #list", // history view hides (not destroys) the live DOM
		`id="hist"`,          // history renders into #hist
		`id="fresh-hero"`,    // the lazy new-session empty state
		"草稿已保留",              // failure path keeps the draft
		"body.viewing.chat-empty-on #conv-head { position: static; }",
		"body.viewing.chat-empty-on #center { justify-content: flex-start; }",
		"body.viewing.chat-empty-on form { margin-bottom: 10px; }",
		"function ctxNotice(kind, text)",
		"ctxNotice('err', '（' + e.message + '——草稿已保留）')",
		".msg.err { color: var(--seek-err)",
		"if (runs.size > 0) { send.disabled = viewingOther(); return; }",
		"function gatedNow() { return runs.size > 0 && viewingOther(); }",
		"body.browsing #list, body.browsing #hist, body.browsing #hist-foot,",
		"body.browsing form, body.browsing #composer-meta { display: none; }",
		"body.browsing.chat-empty-on #conv-head { position: static; }",
		"if (wasViewing) markCur();",
	} {
		if !strings.Contains(page, need) {
			t.Errorf("embedded page lost the W6-5 lazy-resume piece %q (c_mo7quv)", need)
		}
	}
}

// TestWeb_PageHistFootExitsWithHist pins c_qy37cr: #hist-foot (the history
// pager — 「加载更多」/「— 已到末尾 —」) is an appendage of #hist, so every
// path that hides #hist must hide the foot in the same breath. Both exits
// (viewLive, closePanes) used to drop only the pane: back on the live face
// the previously viewed session's foot stayed on under the live list — under
// the empty-state Hero, where「已到末尾」reads as nonsense (390 and 1440
// alike; the mobile lens just photographed first).
//
// The CSS fallback is scoped to the empty state and MUST keep
// :not(.viewing): chat-empty-on keys off the live #list alone and stays on
// while a session is viewed, where the pager has to stay reachable — the
// unguarded selector would delete pagination from the most common viewing
// state (fresh load, live list empty). Same trap as the empty-state
// conv-head (c_mo7quv rework).
func TestWeb_PageHistFootExitsWithHist(t *testing.T) {
	page := string(webPage)
	for _, sig := range []string{"function viewLive() {", "function closePanes() {"} {
		body := pageFuncBody(t, page, sig)
		for _, need := range []string{"sessMsgs.hidden = true;", "sessFoot.hidden = true;"} {
			if !strings.Contains(body, need) {
				t.Errorf("%s hides #hist without its foot: lost %q (c_qy37cr)", sig, need)
			}
		}
	}
	// 将来新增的退场路径同理：#hist 退场语句与翻页脚退场语句必须一样多。
	if strings.Count(page, "sessMsgs.hidden = true;") != strings.Count(page, "sessFoot.hidden = true;") {
		t.Error("an #hist exit path hides the pane without its foot (c_qy37cr) — pair sessFoot.hidden = true with it")
	}
	if rule := cssRuleAt(page, "body.chat-empty-on:not(.viewing) #hist-foot"); !strings.Contains(rule, "display: none;") {
		t.Errorf("empty-state foot fallback lost its display:none (c_qy37cr): %q", rule)
	}
	if cssRuleAt(page, "body.chat-empty-on #hist-foot") != "" {
		t.Error("body.chat-empty-on #hist-foot must stay guarded with :not(.viewing) — unguarded it hides the pager while a session is viewed")
	}
}

// assertNoResidentGlobalKeydown pins the c_7lsngm discipline: the page keeps
// no resident document/window keydown listener, so Escape is never hijacked
// page-wide. The one sanctioned shape (W6-6 settings modal) arms a listener
// only while the modal is open, so a global keydown listener may exist only
// paired with its removal — an unpaired one is the page-wide hijack again.
func assertNoResidentGlobalKeydown(t *testing.T, page string) {
	t.Helper()
	for _, on := range []string{"document", "window"} {
		add := strings.Count(page, on+".addEventListener('keydown'")
		rm := strings.Count(page, on+".removeEventListener('keydown'")
		if add != rm {
			t.Errorf("global %s keydown listener must be paired with its removal (Esc must not be hijacked page-wide): add=%d remove=%d", on, add, rm)
		}
	}
}

// TestWeb_PageSettingsModalW66 pins the W6-6 shape: settings is a MODAL
// (role=dialog + aria-modal, scrim + centred box, three tabs), not the old
// middle-pane card stack. Pinned both sides: the modal pieces present, the
// retired .pane form absent, and the page free of dispatch-internal wording
// ("卡面口径" / "本卡配额") that only the card writer should ever read.
func TestWeb_PageSettingsModalW66(t *testing.T) {
	page := string(webPage)
	for _, need := range []string{
		`id="settings" role="dialog" aria-modal="true"`, // modal semantics
		`id="set-scrim"`,     // the overlay
		`id="set-close"`,     // ✕ close affordance
		`id="set-tabs"`,      // left tab rail
		`data-tab="general"`, // 通用
		`data-tab="serve"`,   // 服务配置
		`data-tab="about"`,   // 关于
		"body.settings-view #settings { display: flex; }",
		"body.settings-view #set-scrim { display: block; }",
		"width: min(800px, calc(100vw - 32px))",
		"height: min(800px, calc(100vh - 100px))",
		"border-radius: 24px; box-shadow: var(--seek-shadow-pop)",
		"function openSettings(opener)",
		"function closeSettings(opts)",
		// Esc + focus trap hang off document but only while the modal is
		// open (armed in openSettings, disarmed in closeSettings): aria-modal
		// does not stop Tab, and a click on blank space inside the box drops
		// focus to <body> — a listener on the box itself never sees that
		// Escape (real-input probe, 2026-11-28).
		"document.addEventListener('keydown', modalKeys)",
		"document.removeEventListener('keydown', modalKeys)",
		"function modalKeys(ev)",
		"if (ev.key !== 'Tab') return;",
		"(ev.shiftKey ? f[f.length - 1] : f[0]).focus();",
		"setScrim.addEventListener('click'", // overlay click closes
		"back.focus();",                     // focus returns to #set-btn
		"settings/get",                      // the snapshot the form is built from
		// Editable service tab (c_o4v4h7): per-control immediate write, the
		// model menu comes from settings/models, and the save result is
		// reported in TWO lines (live / restart) — never "改了就生效".
		"rpc('settings/set', patch)",
		"rpc('settings/models', {})",
		`id: 'set-provider'`,
		`id: 'set-model'`,
		`id: 'set-temp'`,
		`placeholder: '留空 = 车道默认，不发行该键'`,
		`id: 'set-conc'`,
		`id: 'set-yolo'`,
		`id: 'set-addr'`,
		`id: 'set-compact'`,
		`id: 'set-compact-mode'`,
		`id: 'set-compact-val'`,
		`id: 'set-proj-add'`,
		`live.id = 'set-live-note'`,
		`err.id = 'set-save-err'`,
		"setData = null;             // 快照作废",
		// The focus trap's focusable set must name only things that really
		// take focus: the form controls plus a[href]. A bare [href] also
		// matches the sprite's <use href="#i-x"> and those sort LAST, so
		// the "wrap at the end" edge never matches (headless 3c caught it;
		// forward Tab red, Shift+Tab falsely green — c_o4v4h7 rework 1).
		"textarea:not(:disabled), a[href]",

		// 「跟随系统」 is 52px wide; the inherited 16px button padding left
		// exactly 52px of content box and wrapped it onto two lines.
		"padding: 0 2px; white-space: nowrap;",
		// The theme note speaks user language, not "记忆位".
		"note.textContent = storedTheme() ? '当前：' + now : '跟随系统 · 当前为' + now;",
		// A late settings/get must still reach an already-rendered empty hero.
		"list.querySelector('.chat-empty .hero')",
		"{ className: 'hero-ver', textContent: sideVer.textContent }",
	} {
		if !strings.Contains(page, need) {
			t.Errorf("embedded page lost the W6-6 settings-modal piece %q (c_ekuuof)", need)
		}
	}
	// The retired middle-pane face: no settings entry in the pane switcher,
	// no card stack, no right-aligned label/value pair split — and no Esc
	// listener scoped to the box (superseded by the document-level one).
	for _, gone := range []string{
		"settings: { btn: settingsBtn",
		`.set-card {`,
		"togglePane('settings')",
		`<section id="settings" class="pane">`,
		"settingsModal.addEventListener('keydown'",
		"'记忆位：' + stored",
	} {
		if strings.Contains(page, gone) {
			t.Errorf("page still carries the retired settings-pane piece %q (W6-6 replaces, not stacks)", gone)
		}
	}
	// Dispatch-internal wording must never reach users.
	// W6-6's read-only panel is retired (c_o4v4h7): the old "these values
	// are read-only, edit config.json and restart" note must NOT survive —
	// it would tell the user the opposite of what the controls do.
	for _, banned := range []string{"卡面口径", "本卡配额", "这些值只读"} {
		if strings.Contains(page, banned) {
			t.Errorf("page exposes dispatch-internal or retired wording %q — user language, editable since c_o4v4h7", banned)
		}
	}
}

// TestWeb_PageInputEnhancements pins the c_7lsngm input contract: a
// multi-line input that sends on Enter and newlines on Shift+Enter, a
// registry-driven '/' command menu (↑↓ / Tab / Enter / Esc), and an '@'
// session reference fed by session/list. The keyboard paths are the
// acceptance surface, and every one of them is a string in the page — a
// rename or a "simpler" rewrite strands the feature silently, so they are
// pinned here the way W2.1/W4.4/W4.5 pin their own pieces.
func TestWeb_PageInputEnhancements(t *testing.T) {
	page := string(webPage)
	for _, need := range []string{
		// ① multi-line: textarea, Enter sends, Shift+Enter falls through
		`<textarea id="input"`,
		"ev.key === 'Enter' && !ev.shiftKey",
		"Shift+Enter",     // the comment stating the contract
		"function grow()", // height follows content
		// ② '/' command menu: registry + filter + keyboard navigation.
		// The registry is a RESIDUE list now: the workspace tree owns
		// project/session navigation, so only the two gestures the tree
		// has no equivalent for stay typeable (/resume, /cancel).
		"const CMDS = [",
		"'/resume'", "'/cancel'",
		"function slashHits()",
		"ev.key === 'ArrowDown'",
		"ev.key === 'ArrowUp'",
		"ev.key === 'Tab'",
		"ev.key === 'Escape'",
		"function pick(i)",
		// ③ '@' session reference: session/list source + resume semantics
		"function atToken()",
		"rpc('session/list', {})",
		"sendText('/resume ' + sid, false)",
		// the overlay itself, and its narrow-screen degradation
		`id="menu"`,
		"@media (max-width: 640px)",
	} {
		if !strings.Contains(page, need) {
			t.Errorf("embedded page lost the c_7lsngm input-enhancement piece %q", need)
		}
	}
	// The chat plane keeps its old entry points: the form still submits
	// through the ONE passthrough, and the quick buttons stay wired.
	// Enter does not grow a second send path — it calls form.requestSubmit(),
	// so the attachment gate / "/" argument rule stay single-sourced.
	// (The top-bar command buttons are retired — the workspace tree carries
	// project/session navigation, pinned in TestWeb_PageCommandSurface; this
	// guard keeps only the SHARED passthrough pieces.)
	for _, keep := range []string{
		`id="form"`, "sendText(typed, true, ready)", "form.requestSubmit()",
	} {
		if !strings.Contains(page, keep) {
			t.Errorf("input enhancement must be additive — lost %q", keep)
		}
	}
	// The overlay must never capture keys globally: every listener that
	// touches menu navigation hangs off the input element, and the page
	// keeps no resident document/window keydown listener.
	assertNoResidentGlobalKeydown(t, page)
}

// a11yBaselineProblems returns every way `page` falls short of the
// accessibility baseline the 2026-11-27 page review pinned (card c_jkyu7a),
// against accessibility-baseline.md + color.md. Empty = good.
//
// A page string goes in on purpose: the good state runs against the embedded
// page, and the paired TestWeb_A11yBaselineDetects feeds it corrupted
// transforms of that same string — two states per group, or the green could be
// vacuous (same shape as tagBalanceProblems / the c_lxe3lz structure guard).
//
// What the review found, and what this now pins:
//
//	① #input carried only a placeholder — a placeholder is not a label
//	   (1.3.1 / 3.3.2), and it disappears on the first keystroke;
//	② .sess-row / .ws-head were div[tabindex=0] with Enter/Space already
//	   wired but no role — the CSS comment said role=button while AT saw
//	   a bare div; the .cur row had no aria-current either. c_jkyu7a then
//	   added role=button to the containers, which hosted real buttons; c_3ygovq
//	   inverted that shape (native main button + bare container, see group ②);
//	③ the only <main> was #list, which display:none's in five of the six
//	   views — those views had no landmark at all;
//	④ the input classes swapped a 1px border colour on :focus with no
//	   ring (the composer had none at all: border 0 + outline none), and
//	   the focus colour missed 3:1 — dark vs the panel (2.38:1), light vs
//	   the unfocused border (2.50–2.92:1). Focus indicator vs adjacent
//	   colour AND vs the unfocused state needs 3:1; 2.4.13 wants a 2px
//	   area, so a 1px border never qualifies even at 3:1;
//	⑤ .ws-caret was 2px padding + a 13px icon = 17×17, inside a row that
//	   is itself clickable — AA is 24×24 (2.5.8) and the Spacing exception
//	   does not apply;
//	⑦ the selected/active state rode background --seek-sel alone
//	   (1.11:1 light / 1.34:1 dark against adjacent surfaces) with no
//	   non-colour cue.
//
// The numeric half is measured, not pinned to literals: the theme tokens
// are parsed out of the page and run through WCAG contrast, so a future
// re-tint is free to move the values as long as the ratios hold. The
// rendered half (computed style on a real page, screenshots) is the main
// session's headless probe — out/ evidence, not this test.
func a11yBaselineProblems(page string) []string {
	var probs []string
	bad := func(format string, args ...any) { probs = append(probs, fmt.Sprintf(format, args...)) }

	// ① the chat input has a real accessible name.
	if !strings.Contains(page, `aria-label="输入消息"`) {
		bad("#input carries no aria-label — a placeholder is not a label (1.3.1 / 3.3.2)")
	}
	if !strings.Contains(page, `<textarea id="input"`) {
		bad("#input is no longer the textarea — the a11y contract moved, re-anchor this guard")
		return probs
	}

	// ② native controls beat div[role=button] (references/accessibility-baseline.md
	// 「键盘可达与语义结构 → 原生控件优先」). Through c_jkyu7a the two tree rows were
	// div[tabindex=0][role=button] that ALSO hosted real buttons (the workspace
	// caret and ＋, the row's rename / archive): a button role with interactive
	// descendants is the nested-control shape AT need not announce at all, and it
	// is the one thing a static CSS/AT check cannot see. c_3ygovq inverted it —
	// the container is a bare layout div, the main action a real <button>
	// (.sess-open / .ws-name-btn), the action groups its SIBLINGS. This group
	// asserts the whole shape (③ nesting guard below is the DOM-level half):
	//   · the role / tabindex / keydown trio is gone from both containers, and
	//     Enter/Space now ride the native button's own click (no hand-written
	//     keydown, so no re-entry hazard against inner buttons);
	//   · the two main actions ARE createElement('button') at their one site;
	//   · .sess-acts / .ws-acts are appended to the CONTAINER, never into the
	//     main button — a rename button inside the row button is the regression
	//     this group exists for.
	probs = append(probs, nestedInteractiveProblems(page)...)
	for _, gone := range []string{
		`row.setAttribute('role', 'button');`,
		`head.setAttribute('role', 'button');`,
		`row.tabIndex = 0;`,
		`head.tabIndex = 0;`,
		// The hand-written Enter/Space guards (c_jkyu7a). A native button gets
		// them from the browser; keeping the handler would re-enter on the
		// inner buttons' own Enter.
		`if (ev.target !== row || (ev.key !== 'Enter' && ev.key !== ' ')) return;`,
		`if (ev.target !== head || (ev.key !== 'Enter' && ev.key !== ' ')) return;`,
		// Action groups nested inside the main button = the retired shape again.
		`open.appendChild(acts)`,
		`nameBtn.appendChild(acts)`,
	} {
		if strings.Contains(page, gone) {
			bad("embedded page still carries %q — the tree rows are native buttons now, the container is a bare layout div (c_3ygovq)", gone)
		}
	}
	for _, need := range []string{
		`const open = document.createElement('button');`,
		`open.className = 'sess-open';`,
		`row.appendChild(open);`,
		`const acts = document.createElement('span');`,
		`row.appendChild(acts);`,
		`const nameBtn = document.createElement('button');`,
		`nameBtn.className = 'ws-name-btn';`,
		`head.appendChild(nameBtn);`,
		`head.appendChild(acts);`,
		// Accessible names stay explicit: the head's content now starts at the
		// folder icon (the caret is a SIBLING), but a content-derived name would
		// still read「proj 3」without the verb, and the row's name would pick up
		// the hovered action buttons. Same reading as c_jkyu7a measured, one
		// element further in.
		`nameBtn.setAttribute('aria-label', (g.noBind ? '工作区 ' : '切换到工作区 ') + g.name`,
		`open.setAttribute('aria-label', (s.archived ? '已归档，' : '') + (s.title || '（无标题）')`,
	} {
		if !strings.Contains(page, need) {
			bad("embedded page lost the native-row piece %q (c_3ygovq)", need)
		}
	}
	// .cur and aria-current have ONE writer. The box carries .cur (the CSS and
	// the headless scripts read the container), the button carries aria-current;
	// both writes live in setCur, so the AT state cannot drift behind the visual
	// one. A bare classList write on 'cur' anywhere else is that drift starting.
	if !strings.Contains(page, "function setCur(el, on) {") ||
		!strings.Contains(page, "const box = el.closest('.sess-row, .ws-head') || el;") ||
		!strings.Contains(page, "box.classList.toggle('cur', !!on);") ||
		!strings.Contains(page, "if (on) el.setAttribute('aria-current', 'true'); else el.removeAttribute('aria-current');") {
		bad("setCur — the single writer of .cur + aria-current — is gone or no longer mirrors the state (c_jkyu7a / c_3ygovq)")
	} else if !strings.Contains(page, "sessList.querySelectorAll('.sess-open')") ||
		!strings.Contains(page, "sessList.querySelectorAll('.ws-name-btn')") {
		bad("markCur no longer walks the native main buttons — aria-current would land on nothing (c_3ygovq)")
	}
	for _, w := range []struct {
		literal string
		want    int
	}{
		{`classList.toggle('cur'`, 1}, // setCur itself
		{`classList.add('cur'`, 0},
		{`classList.remove('cur'`, 0},
	} {
		if got := strings.Count(page, w.literal); got != w.want {
			bad("page carries %d× %q, want %d — .cur is only written through setCur so aria-current follows (c_jkyu7a)", got, w.literal, w.want)
		}
	}
	for _, need := range []string{
		`setCur(row, row.dataset.sid === sid);`,   // agents list
		`setCur(row, row.dataset.name === name);`, // memory list
	} {
		if !strings.Contains(page, need) {
			bad("asset-pane row selection bypasses setCur: %q missing (c_jkyu7a)", need)
		}
	}

	// aria-pressed on the four toggle families: the initial markup where the
	// control exists statically, the runtime write where it is built/updated.
	for _, need := range []string{
		`id="side-arch" class="btn-icon" type="button" title="显示归档会话" aria-label="显示归档会话" aria-pressed="false"`,
		`sideArch.setAttribute('aria-pressed', String(showArchived));`,
		`id="hk-pause" type="button"`,
		`hkPauseBtn.setAttribute('aria-pressed', 'true');`,
		`hkPauseBtn.setAttribute('aria-pressed', 'false');`,
		`b.setAttribute('aria-pressed', String(w === trend.win));`, // trend window buttons (.tbtn)
		`b.setAttribute('aria-pressed', String(on));`,              // #set-theme three-way
	} {
		if !strings.Contains(page, need) {
			bad("embedded page lost the toggle-state piece %q (c_jkyu7a)", need)
		}
	}

	// ③ one main landmark that every view lives inside: the centre column is
	// <main id="center">, and the four asset panes plus the composer are
	// inside it. #list is a plain div now (it was the landmark that
	// display:none'd away).
	centerStart := strings.Index(page, `<main id="center">`)
	if centerStart < 0 {
		bad("#center is not the page's <main> landmark (c_jkyu7a) — five of six views would be landmark-less")
	} else {
		harnessEnd := strings.Index(page[centerStart:], "</main>")
		if harnessEnd < 0 {
			bad("main landmark shape changed: <main id=\"center\"> never closes")
		} else {
			centerBlock := page[centerStart : centerStart+harnessEnd]
			for _, id := range []string{"agents", "memory", "stats", "hooks"} {
				if strings.Index(centerBlock, `<section id="`+id+`"`) < 0 {
					bad("pane %q is outside the main landmark — that view would have no landmark", id)
				}
			}
			for _, id := range []string{"list", "hist", "fresh-hero", "form"} {
				if !strings.Contains(centerBlock, `id="`+id+`"`) {
					bad("#%s escaped the main landmark — the conversation / history views lose their landmark", id)
				}
			}
		}
	}
	if strings.Contains(page, `<main id="list">`) {
		bad("#list is still a <main> — the centre column owns the landmark now (two mains would both hide in turn)")
	}
	// Exactly one landmark, never nested: a second <main> inside #center is
	// the #list shape again.
	if opens, closes := strings.Count(page, "<main"), strings.Count(page, "</main>"); opens != 1 || closes != 1 {
		bad("page carries %d <main> / %d </main>, want 1/1 — one landmark, no nesting (c_jkyu7a)", opens, closes)
	}
	// Each pane carries an accessible name: <section> + aria-label = region.
	for _, need := range []string{
		`<section id="agents" class="pane" aria-label="后台子代理">`,
		`<section id="memory" class="pane" aria-label="记忆浏览">`,
		`<section id="stats" class="pane" aria-label="会话统计">`,
		`<section id="hooks" class="pane" aria-label="hooks 审计日志">`,
	} {
		if !strings.Contains(page, need) {
			bad("embedded page lost the pane label %q (c_jkyu7a: named sections are regions)", need)
		}
	}

	// ④ inputs get a 2px :focus-visible ring, and no rule may leave a
	// 1px border swap as the only focus affordance.
	for _, need := range []string{
		`body:not(.dropping) form:has(#input:focus-visible) { outline: 2px solid var(--seek-line-focus); outline-offset: 1px; }`,
		`#side-search:focus-visible, #menu .dirfilter:focus-visible, .sess-edit:focus-visible {`,
		// The tree rows' main actions are native buttons now, so they take this
		// page-wide rule — no per-selector rule is needed (and none is written:
		// a second ring rule for the same elements would be a second writer).
		`button:focus-visible { outline: 2px solid var(--seek-line-focus); outline-offset: 1px; }`,
		// The drag-drop cue the composer ring must yield to (see below).
		`body.dropping form { outline: 2px dashed var(--seek-line-focus); outline-offset: -4px; }`,
	} {
		if !strings.Contains(page, need) {
			bad("embedded page lost the focus-ring piece %q (c_jkyu7a)", need)
		}
	}
	// :has() arguments count toward specificity. An unprefixed
	// form:has(#input:focus-visible) is (1,1,1) and outranks body.dropping
	// form's (0,1,1): with the textarea focused (its normal state — it is
	// autofocused) the 2px dashed drop target is replaced by the solid ring.
	// Measured on the first cut of this card: outline "2px solid", offset 1px,
	// under body.dropping. The body:not(.dropping) prefix is what restores it.
	if strings.Contains(page, "\n  form:has(#input:focus-visible) {") {
		bad("composer focus ring is not scoped past body.dropping — it outranks the drag-drop cue and hides the drop target while the input holds focus (c_jkyu7a)")
	}
	for _, gone := range []string{
		"#input:focus { border-color: var(--seek-line-focus); }",
		"#side-search:focus { border-color: var(--seek-line-focus); }",
		".sess-row:focus-visible { outline: 1px",
		"outline: 1px solid var(--seek-line-focus)",
	} {
		if strings.Contains(page, gone) {
			bad("page still carries the retired focus affordance %q — a 1px border swap fails 2.4.13 and the >=3:1 indicator rule", gone)
		}
	}
	// .sess-edit's resting border is --seek-line, not the ring's own token:
	// the ring has to contrast with the UNFOCUSED state, and a border painted
	// in the ring colour makes that pair 1:1 by construction.
	if edit := cssRuleAt(page, "\n  .sess-edit {"); !strings.Contains(edit, "border: 1px solid var(--seek-line);") || strings.Contains(edit, "--seek-line-focus") {
		bad(".sess-edit resting border must be --seek-line (c_jkyu7a: ring vs unfocused >= 3:1) — rule reads %q", edit)
	}

	// ⑤ the workspace caret is a full 24×24 target (2.5.8 AA). It sits inside
	// an itself-clickable row, so Spacing cannot excuse a smaller box.
	caret := cssRuleAt(page, "\n  .ws-head .ws-caret {")
	if caret == "" {
		bad(".ws-caret rule not found — the touch-target guard cannot run")
	}
	for _, need := range []string{"width: 24px", "height: 24px"} {
		if !strings.Contains(caret, need) {
			bad(".ws-caret is no longer a 24×24 target (%q missing) — AA floor is 24×24 (2.5.8, c_jkyu7a)", need)
		}
	}

	// ⑦ the selected/active state carries a non-colour cue for every family
	// the review named: rows get a left bar (the W6 skeleton's「▌当前会话」,
	// same as .ws-head.cur), borderless toggle buttons a brand ring, and the
	// theme picker — which owns a 1px --seek-line border already — swaps that
	// border for the brand colour (an inset ring there would double the line).
	for _, need := range []string{
		`.sess-row.cur, .mem-row.cur, .ag-row.cur { box-shadow: inset 2px 0 0 var(--seek-brand); }`,
		`#side-arch.on, #side-find.on { background: var(--seek-sel); box-shadow: inset 0 0 0 1px var(--seek-brand); }`,
		`.tbtn.on { color: var(--seek-fg); background: var(--seek-sel); box-shadow: inset 0 0 0 1px var(--seek-brand); }`,
	} {
		if !strings.Contains(page, need) {
			bad("embedded page lost the selected-state cue %q (c_jkyu7a: --seek-sel alone is 1.11:1 light / 1.34:1 dark)", need)
		}
	}
	if setTheme := cssRuleAt(page, "\n  #set-theme button.on {"); !strings.Contains(setTheme, "border-color: var(--seek-brand);") {
		bad("#set-theme .on lost its brand border — the three-way theme choice would be background-only again (rule: %q)", setTheme)
	}
	// #hk-pause.held needs no CSS on purpose: its state is carried by icon
	// shape (pause→play) and label (暂停→恢复) — non-colour already, at every
	// width (≤480px hides the label, the icon shape stays). What it lacked
	// was the AT state, pinned above via aria-pressed.

	// Numeric half: the focus ring and the selection cue must clear 3:1
	// against every surface they can land on (color.md「UI 组件对其相邻
	// 表面 / 焦点指示器对相邻色与未聚焦态 3:1」). Ratios are COMPUTED from
	// the page's tokens, so a re-tint passes as long as the floor holds.
	for _, theme := range []struct {
		name   string
		anchor string
	}{
		{"dark", `  :root {`},
		{"light", `  :root[data-theme="light"] {`},
	} {
		block, err := cssBlockAt(page, theme.anchor)
		if err != nil {
			bad("%s token block: %v", theme.name, err)
			continue
		}
		focus, ok := cssToken(block, "--seek-line-focus")
		if !ok {
			bad("%s: --seek-line-focus missing from the token block", theme.name)
			continue
		}
		brand, ok := cssToken(block, "--seek-brand")
		if !ok {
			bad("%s: --seek-brand missing from the token block", theme.name)
			continue
		}
		sel, ok := cssToken(block, "--seek-sel")
		if !ok {
			bad("%s: --seek-sel missing from the token block", theme.name)
			continue
		}
		surfaceHex := func(name string) string {
			hex, ok := cssToken(block, name)
			if !ok || !strings.HasPrefix(hex, "#") {
				bad("%s: %s is not an opaque hex token (%q)", theme.name, name, hex)
				return ""
			}
			return hex
		}
		for _, surface := range []string{"--seek-panel", "--seek-inset", "--seek-soft"} {
			if hex := surfaceHex(surface); hex != "" {
				if r := wcagContrast(focus, hex); r < 3 {
					bad("%s: focus ring %s vs %s %s = %.2f:1, want >= 3:1 (focus indicator vs adjacent surface)",
						theme.name, focus, surface, hex, r)
				}
				// The brand cue rides the same surfaces when the row is selected…
				if r := wcagContrast(brand, hex); r < 3 {
					bad("%s: selection cue %s vs %s %s = %.2f:1, want >= 3:1 (UI component vs adjacent surface)",
						theme.name, brand, surface, hex, r)
				}
			}
		}
		// …and against the UNFOCUSED state — the 1px border each input wears at
		// rest (--seek-line over the inset field for #side-search / .dirfilter /
		// .sess-edit, --seek-line-2 over the panel card for the composer). This
		// is the pair the old light token failed (2.50–2.92:1) while passing
		// every surface pair: "vs unfocused" is a separate axis, not implied.
		for _, rest := range []struct{ line, under string }{
			{"--seek-line", "--seek-inset"},
			{"--seek-line-2", "--seek-panel"},
		} {
			lineTok, ok := cssToken(block, rest.line)
			under := surfaceHex(rest.under)
			if !ok || under == "" {
				bad("%s: %s / %s missing from the token block", theme.name, rest.line, rest.under)
				continue
			}
			border, err := blendOver(lineTok, under)
			if err != nil {
				bad("%s: %s %q does not parse: %v", theme.name, rest.line, lineTok, err)
				continue
			}
			if r := wcagContrast(focus, border); r < 3 {
				bad("%s: focus ring %s vs unfocused border %s (%s on %s) = %.2f:1, want >= 3:1 (focus indicator vs unfocused state)",
					theme.name, focus, border, rest.line, rest.under, r)
			}
		}
		// …and over the selected control's own composite fill, which is the
		// tighter pair (--seek-sel is a translucent overlay). Rows sit on the
		// sidebar panel and the asset panes' inset; the window buttons ride a
		// soft card — the light soft pair is the tightest on the page (3.29:1).
		for _, under := range []string{"--seek-panel", "--seek-inset", "--seek-soft"} {
			if hex := surfaceHex(under); hex != "" {
				composite, err := blendOver(sel, hex)
				if err != nil {
					bad("%s: --seek-sel %q does not parse: %v", theme.name, sel, err)
					continue
				}
				if r := wcagContrast(brand, composite); r < 3 {
					bad("%s: selection cue %s vs selected fill %s (sel on %s) = %.2f:1, want >= 3:1 (state indicator on its own surface)",
						theme.name, brand, composite, under, r)
				}
			}
		}
	}
	return probs
}

// nestedInteractiveProblems is the structural half of group ② (c_3ygovq): an
// element that carries button semantics must not host interactive descendants.
//
// Why a DOM walk and not a string test: the retired shape was
// div[role=button] wrapping the row's rename / archive buttons and the head's
// caret / ＋. Reading that off the source text needs the tree, and reading it
// off the rendered page needs a browser — neither `grep role=button` nor a
// CSS rule can see containment.
//
// Two scopes, because the two rows are built at runtime:
//   - static markup: the page is parsed and every element with role="button"
//     (or a native-but-shrunk role set later) is checked for a button / a /
//     input / select / textarea descendant;
//   - JS-built tree: the row and head exist only after mount, so a static
//     parse can never see them. What it CAN see is whether any code injects
//     role="button" at all — that is the single way the container shape
//     returns (both sites were setAttribute('role', 'button')). Zero is the
//     invariant.
func nestedInteractiveProblems(page string) []string {
	var probs []string
	bad := func(format string, args ...any) { probs = append(probs, fmt.Sprintf(format, args...)) }

	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		bad("page does not parse as HTML (%v) — the nested-control guard cannot run", err)
		return probs
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && attrOf(n, "role") == "button" {
			if d := interactiveDescendant(n); d != "" {
				bad(`markup element <%s%s> carries role="button" and hosts a <%s> descendant — button semantics must not wrap interactive controls; give the container no role and put the action on a real <button> (原生控件优先, c_3ygovq)`,
					n.Data, attrID(n), d)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	if n := len(jsRoleButtonRE.FindAllStringIndex(page, -1)); n > 0 {
		bad(`page injects role="button" from JS %d× — the tree rows are built at runtime, so this is exactly the shape the static walk cannot see; the container is a bare layout div and the main action is a real <button> (c_3ygovq)`, n)
	}

	// The runtime half, read off the two builders: the main action is a real
	// <button>, appended to the container, and the action group is appended
	// to the container as its SIBLING. Anything appended into the main button
	// is the retired nesting again.
	//
	// `order` pins the DOM order of the container's appends, because DOM order
	// IS the tab order here — the two rows carry no CSS `order` (that would
	// reorder Tab against the visual sequence), and the retired div-with-
	// keydown could be re-entered from any inner button. caret → workspace
	// main button → ＋ is the head; main button → rename → archive is the row
	// (c_3ygovq acceptance ③). A builder that reaches for insertBefore /
	// prepend reorders without tripping the literals below, so those are
	// refused outright, and so is a hand-written keydown (acceptance ④:
	// Enter / Space ride the native button's own click).
	for _, b := range []struct {
		sig, main, mainAppend, container, acts, what string
		order                                        []string
		inner                                        []string
	}{
		{"function buildSessRow(s) {", "open.className = 'sess-open'", "row.appendChild(open)", "row", "row.appendChild(acts)", ".sess-row",
			[]string{"row.appendChild(open)", "row.appendChild(acts)"},
			[]string{"open.appendChild(ren)", "open.appendChild(arc)", "open.appendChild(acts)"}},
		{"function buildWsHead(g) {", "nameBtn.className = 'ws-name-btn'", "head.appendChild(nameBtn)", "head", "head.appendChild(acts)", ".ws-head",
			[]string{"head.appendChild(caret)", "head.appendChild(nameBtn)", "head.appendChild(acts)"},
			[]string{"nameBtn.appendChild(addBtn)", "nameBtn.appendChild(caret)", "nameBtn.appendChild(acts)"}},
	} {
		body, ok := funcBodyOf(page, b.sig)
		if !ok {
			bad("%s builder not found — the nested-control guard cannot run on %s (c_3ygovq)", b.sig, b.what)
			continue
		}
		if got := strings.Count(body, b.main); got != 1 {
			bad("%s builder creates the main button %d× (%q), want exactly 1 — every %s row/head needs one native main action (c_3ygovq)", b.what, got, b.main, b.what)
		}
		for _, need := range []string{`createElement('button')`, b.main + ";", b.mainAppend + ";", b.acts + ";"} {
			if !strings.Contains(body, need) {
				bad("%s builder lost %q — the row's action group must be the main button's sibling, not its descendant (c_3ygovq)", b.what, need)
			}
		}
		for _, inner := range b.inner {
			if strings.Contains(body, inner) {
				bad("%s builder nests %q — an interactive control inside the main button is the retired shape (c_3ygovq)", b.what, inner)
			}
		}
		for i := 1; i < len(b.order); i++ {
			prev, cur := strings.Index(body, b.order[i-1]), strings.Index(body, b.order[i])
			if prev < 0 || cur < 0 || cur < prev {
				bad("%s builder appends %q before %q — DOM order is the tab order, and it must stay (c_3ygovq ③); got %d/%d",
					b.what, b.order[i], b.order[i-1], cur, prev)
			}
		}
		for _, reorder := range []string{b.container + ".insertBefore", b.container + ".prepend"} {
			if strings.Contains(body, reorder) {
				bad("%s builder reorders children with %q — that moves a control out of the tab order the source literals promise, without changing them (c_3ygovq ③)", b.what, reorder)
			}
		}
		if strings.Contains(body, "addEventListener('keydown'") {
			bad("%s builder hand-writes a keydown — Enter / Space come from the native <button>; a hand-written handler fires again on an inner button's own Enter (c_3ygovq ④)", b.what)
		}
	}
	return probs
}

var jsRoleButtonRE = regexp.MustCompile(`setAttribute\('role', 'button'\)`)

func attrOf(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func attrID(n *html.Node) string {
	if id := attrOf(n, "id"); id != "" {
		return "#" + id
	}
	return ""
}

// interactiveDescendant names the first button / a / input / select / textarea
// below n (depth-first), or "" when n hosts none.
func interactiveDescendant(n *html.Node) string {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			switch c.Data {
			case "button", "a", "input", "select", "textarea":
				return c.Data
			}
		}
		if got := interactiveDescendant(c); got != "" {
			return got
		}
	}
	return ""
}

// funcBodyOf returns the source of the function starting at sig, up to the
// closing brace at column 0 (the page's top-level function shape).
func funcBodyOf(page, sig string) (string, bool) {
	i := strings.Index(page, sig)
	if i < 0 {
		return "", false
	}
	rest := page[i:]
	if j := strings.Index(rest, "\n}\n"); j > 0 {
		return rest[:j+2], true
	}
	return "", false
}

// TestWeb_PageA11yBaseline is the GOOD state: the embedded page as shipped
// clears every group.
func TestWeb_PageA11yBaseline(t *testing.T) {
	if probs := a11yBaselineProblems(string(webPage)); len(probs) > 0 {
		t.Errorf("accessibility baseline reports %d problem(s) on the shipped page (good sample must be clean):\n%s",
			len(probs), strings.Join(probs, "\n"))
	}
}

// TestWeb_A11yBaselineDetects proves the guard goes red on constructed
// regressions of the real page — one transform per group, so a check that
// silently stopped matching cannot hide behind the others' green. Each case
// also requires the RIGHT group to fire (a problem naming its subject).
func TestWeb_A11yBaselineDetects(t *testing.T) {
	page := string(webPage)
	for _, g := range []struct {
		name    string
		from    string
		to      string
		mustSay []string // at least one problem has to carry one of these
	}{
		{"composer ring outranks the drag-drop cue",
			"body:not(.dropping) form:has(#input:focus-visible) {", "form:has(#input:focus-visible) {",
			[]string{"dropping"}},
		{"a second main landmark",
			`<div id="list"></div>`, `<main id="list"></main>`,
			[]string{"<main>"}},
		{"session row left to name-from-content",
			"open.setAttribute('aria-label', (s.archived", "open.dataset.label = (s.archived",
			[]string{"native-row piece"}},
		{"workspace head left to name-from-content",
			"nameBtn.setAttribute('aria-label', (g.noBind", "nameBtn.dataset.label = (g.noBind",
			[]string{"native-row piece"}},
		// The nested-control shape the card retired, injected back on the
		// STATIC markup: a role=button container wrapping a real button. This
		// is what the DOM walk exists for — no string test sees containment.
		{"button role wrapping a real button (static markup)",
			`<div id="sess-list"></div>`,
			`<div id="sess-list"><div role="button" tabindex="0"><span>行</span><button type="button">重命名</button></div></div>`,
			[]string{"interactive"}},
		{"button role wrapping a link (static markup)",
			`<div id="sess-list"></div>`,
			`<div id="sess-list"><span role="button"><a href="#x">打开</a></span></div>`,
			[]string{"interactive"}},
		// …and back on the RUNTIME shape: the component tree is built in JS, so
		// the one way the container semantics can return is an injected role.
		{"runtime container given role=button",
			"row.className = 'sess-row' + (s.archived ? ' arch' : '');",
			"row.className = 'sess-row' + (s.archived ? ' arch' : '');\n  row.setAttribute('role', 'button');",
			[]string{"injects"}},
		{"rename / archive nested inside the row button",
			`  acts.appendChild(ren);`,
			`  open.appendChild(ren);`,
			[]string{"nests"}},
		{"caret nested inside the head's main button",
			`  head.appendChild(caret);`,
			`  nameBtn.appendChild(caret);`,
			[]string{"nests"}},
		// Tab order (acceptance ③): the action group reaching the row through
		// insertBefore reorders the DOM without touching any appendChild
		// literal — the very oversight the order guard exists for.
		{"row actions moved in front of the main button",
			`  row.appendChild(acts);`,
			`  row.insertBefore(acts, open);`,
			[]string{"reorders"}},
		// Enter / Space (acceptance ④): a hand-written keydown on the row is
		// the retired div behaviour, and it fires again on an inner button's
		// own Enter.
		{"hand-written Enter/Space guard back on the row",
			`  open.addEventListener('click', () => openSession(s.sid));`,
			`  open.addEventListener('click', () => openSession(s.sid));
  row.addEventListener('keydown', ev => { if (ev.key === 'Enter') openSession(s.sid); });`,
			[]string{"keydown"}},
		{"selection written around setCur",
			"setCur(row, row.dataset.name === name);", "row.classList.toggle('cur', row.dataset.name === name);",
			[]string{"setCur"}},
		{"focus token back under the floor",
			"--seek-line-focus:#828fa3;", "--seek-line-focus:#4b586b;",
			[]string{"focus ring"}},
		{"caret back under 24px",
			"width: 24px; height: 24px; padding: 0;", "padding: 2px;",
			[]string{".ws-caret"}},
		{"toggle state left colour-only",
			"#side-arch.on, #side-find.on { background: var(--seek-sel); box-shadow: inset 0 0 0 1px var(--seek-brand); }",
			"#side-arch.on, #side-find.on { background: var(--seek-sel); }",
			[]string{"selected-state cue"}},
	} {
		t.Run(g.name, func(t *testing.T) {
			if !strings.Contains(page, g.from) {
				t.Fatalf("sample anchor drifted — %q no longer on the page; re-anchor this guard", g.from)
			}
			probs := a11yBaselineProblems(strings.Replace(page, g.from, g.to, 1))
			if len(probs) == 0 {
				t.Fatalf("regression not detected — this guard is vacuous for the shape %q → %q", g.from, g.to)
			}
			var hit bool
			for _, p := range probs {
				for _, want := range g.mustSay {
					if strings.Contains(p, want) {
						hit = true
					}
				}
			}
			if !hit {
				t.Errorf("detected, but no problem names the broken guard (want one of %v); got:\n%s", g.mustSay, strings.Join(probs, "\n"))
			}
		})
	}
}

// TestWeb_A11yContrastHelpersBite: the numeric half is only worth anything if
// its floor can fail. The helpers are checked against WCAG's published
// reference pairs, then the tokens this card retired go through the same
// floor and have to come out red on exactly the pairs the review named.
func TestWeb_A11yContrastHelpersBite(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want float64
	}{
		{"#000000", "#ffffff", 21.0},
		{"#ffffff", "#000000", 21.0}, // symmetric
		{"#767676", "#ffffff", 4.54}, // WCAG 1.4.3 understanding: the AA gray
		{"#808080", "#808080", 1.0},
	} {
		if got := wcagContrast(c.a, c.b); math.Abs(got-c.want) > 0.005 {
			t.Errorf("wcagContrast(%s, %s) = %.3f, want %.2f (WCAG reference pair)", c.a, c.b, got, c.want)
		}
	}
	for _, c := range []struct {
		fg, bg, want string
	}{
		{"#1b1b1c", "#ffffff", "#1b1b1c"},               // opaque fg passes through
		{"rgba(255,255,255,0)", "#1b1b1c", "#1b1b1c"},   // alpha 0 = the backdrop
		{"rgba(255,255,255,.10)", "#1b1b1c", "#323233"}, // the probe's measured dark selected fill
		{"rgba(38,49,72,.06)", "#f9fafb", "#eceef0"},    // …and the light one
	} {
		if got, err := blendOver(c.fg, c.bg); err != nil || got != c.want {
			t.Errorf("blendOver(%s, %s) = %q, %v; want %q", c.fg, c.bg, got, err, c.want)
		}
	}
	// The retired focus tokens miss the floor on the pairs that justified
	// the re-tint: dark vs the panel, light vs the unfocused input border.
	if r := wcagContrast("#4b586b", "#1b1b1c"); r >= 3 {
		t.Errorf("floor does not bite: the retired dark focus token clears the panel (%.2f:1)", r)
	}
	border, err := blendOver("rgba(0,0,0,.10)", "#ffffff")
	if err != nil {
		t.Fatal(err)
	}
	if r := wcagContrast("#7b8798", border); r >= 3 {
		t.Errorf("floor does not bite: the retired light focus token clears the unfocused border %s (%.2f:1)", border, r)
	}
	// …while clearing every surface pair — which is why "vs unfocused" is
	// its own axis in a11yBaselineProblems and not implied by the others.
	if r := wcagContrast("#7b8798", "#f9fafb"); r < 3 {
		t.Errorf("premise broke: the retired light focus token was supposed to pass the panel (%.2f:1)", r)
	}
}

// cssToken reads a `--name: value;` declaration out of a CSS block.
func cssToken(block, name string) (string, bool) {
	i := strings.Index(block, name+":")
	if i < 0 {
		return "", false
	}
	rest := block[i+len(name)+1:]
	end := strings.IndexAny(rest, ";}")
	if end < 0 {
		end = len(rest)
	}
	return strings.TrimSpace(rest[:end]), true
}

// blendOver composites a `#rrggbb` or `rgba(r,g,b,a)` token over an opaque
// `#rrggbb` surface, so a translucent selection fill can be measured.
func blendOver(fg, bg string) (string, error) {
	br, bgc, bb, err := hexRGB(bg)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(fg, "#") {
		return fg, nil
	}
	if !strings.HasPrefix(fg, "rgba(") && !strings.HasPrefix(fg, "rgb(") {
		return "", fmt.Errorf("unsupported colour form %q", fg)
	}
	inner := fg[strings.Index(fg, "(")+1 : strings.Index(fg, ")")]
	parts := strings.Split(inner, ",")
	if len(parts) < 3 {
		return "", fmt.Errorf("rgb needs three channels: %q", fg)
	}
	var ch [3]int
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(strings.TrimSpace(parts[i]))
		if err != nil || n < 0 || n > 255 {
			return "", fmt.Errorf("bad channel in %q", fg)
		}
		ch[i] = n
	}
	a := 1.0
	if len(parts) == 4 {
		if a, err = strconv.ParseFloat(strings.TrimSpace(parts[3]), 64); err != nil {
			return "", fmt.Errorf("bad alpha in %q", fg)
		}
	}
	mix := func(c int, base int) int { return int(float64(c)*a + float64(base)*(1-a) + 0.5) }
	return fmt.Sprintf("#%02x%02x%02x", mix(ch[0], br), mix(ch[1], bgc), mix(ch[2], bb)), nil
}

func hexRGB(h string) (int, int, int, error) {
	if len(h) != 7 || !strings.HasPrefix(h, "#") {
		return 0, 0, 0, fmt.Errorf("want #rrggbb, got %q", h)
	}
	var v [3]int
	for i := 0; i < 3; i++ {
		n, err := strconv.ParseUint(h[1+2*i:3+2*i], 16, 8)
		if err != nil {
			return 0, 0, 0, fmt.Errorf("bad hex %q", h)
		}
		v[i] = int(n)
	}
	return v[0], v[1], v[2], nil
}

// wcagContrast is the WCAG 2.x ratio between two opaque #rrggbb colours.
func wcagContrast(a, b string) float64 {
	la, lb := wcagLuminance(a), wcagLuminance(b)
	hi, lo := math.Max(la, lb), math.Min(la, lb)
	return (hi + 0.05) / (lo + 0.05)
}

func wcagLuminance(h string) float64 {
	r, g, b, err := hexRGB(h)
	if err != nil {
		return 0
	}
	lin := func(v int) float64 {
		s := float64(v) / 255
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}
