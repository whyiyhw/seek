package controlplane

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newCmdE2E(t *testing.T, projects []string) (*WebFrontend, *httptest.Server, string) {
	t.Helper()
	fe, in, tok := newTestWeb(t)
	ex, _ := newStubExecutor(t, nil)
	t.Setenv("CP_STUB_MODE", "happy")
	r := NewRouter([]Frontend{fe}, OpenBindingStoreAt(fe.cfg.StorePath), ex, RouterConfig{Projects: projects})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		for m := range in {
			go r.Handle(ctx, m) // Serve's shape: one goroutine per inbound
		}
	}()
	t.Cleanup(func() { close(in) })
	srv := httptest.NewServer(fe.handler())
	t.Cleanup(srv.Close)
	return fe, srv, tok
}

// getState reads GET /state for the conv a header-less client addresses
// (the legacy web:default — the conv this whole e2e rides).
func getState(t *testing.T, srv *httptest.Server, tok string) map[string]any {
	t.Helper()
	resp, err := http.Get(srv.URL + "/state?token=" + tok)
	if err != nil {
		t.Fatalf("GET /state: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /state = %d, want 200", resp.StatusCode)
	}
	var m map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		t.Fatalf("decode /state: %v", err)
	}
	return m
}

func wantDefaultFrame(t *testing.T, tap <-chan wireFrame, substrs ...string) wireFrame {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case fr, ok := <-tap:
			if !ok {
				t.Fatalf("stream closed while waiting for a default frame containing %v", substrs)
			}
			if fr.name != "" {
				continue // delta/tool/usage of an interleaved run
			}
			for _, s := range substrs {
				if !containsFrameText(fr.data, s) {
					t.Fatalf("default frame %s lacks %q", fr.data, s)
				}
			}
			return fr
		case <-deadline:
			t.Fatalf("no default frame containing %v arrived within 5s", substrs)
		}
	}
}

// A needle rides that wire in two spellings: verbatim (CJK, plain ASCII —
// json.Marshal leaves them untouched) or JSON-escaped (backslashes doubled, <
// > & as \u003c-class escapes). Windows temp paths (`C:\Users\…`, doubled on
// the wire) and angle-bracket text can ONLY match the escaped spelling, so
// both are tried.
func containsFrameText(data, s string) bool {
	if strings.Contains(data, s) {
		return true
	}
	b, err := json.Marshal(s)
	if err != nil {
		return false // unmarshalable needle can't ride the wire anyway
	}
	return strings.Contains(data, string(b[1:len(b)-1])) // strip outer quotes
}

func TestContainsFrameText(t *testing.T) {
	payload := map[string]string{"text": "bound to " + `C:\Users\runner\proj` + " <here>, 已绑定"}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	frame := string(b)
	for _, s := range []string{
		"bound",                // plain ASCII: verbatim spelling
		`C:\Users\runner\proj`, // Windows path: escaped-only spelling
		"<here>",               // angle brackets: \u003c-escaped on the wire
		"已绑定",                  // CJK: verbatim
	} {
		if !containsFrameText(frame, s) {
			t.Errorf("containsFrameText(windows frame, %q) = false, want true", s)
		}
	}
	if containsFrameText(frame, "absent-needle") {
		t.Error("containsFrameText must not match absent needles")
	}
}

// Each step waits for the command's SSE reply BEFORE asserting /state — the
// router Puts the binding before it replies, so the observed reply is the
// happens-before edge (this is also what the page's post-command refreshState
// relies on: whichever of the two refreshes lands last sees the settled
// state).
func TestWeb_CommandE2E(t *testing.T) {
	projA, projB := t.TempDir(), t.TempDir()
	fe, srv, tok := newCmdE2E(t, []string{projA, projB})
	tap, resp := openSSEFrames(t, srv, tok)
	defer resp.Body.Close()
	waitSubs(t, fe, webConvID(), 1)

	// /projects while unbound: both candidates listed, none marked.
	postMsg(t, srv, tok, "/projects")
	wantDefaultFrame(t, tap, "候选项目", projA, projB, "当前未绑定")

	// /new before any binding: the shared unbound hint, not a crash.
	postMsg(t, srv, tok, "/new")
	wantDefaultFrame(t, tap, "该会话还没绑定项目")

	postMsg(t, srv, tok, "/bind")
	wantDefaultFrame(t, tap, "用法：/bind", "目录必须存在")
	if m := getState(t, srv, tok); m["bound"] != false {
		t.Fatalf("state after bare /bind = %v, want still unbound", m)
	}

	postMsg(t, srv, tok, "/bind "+projA)
	wantDefaultFrame(t, tap, "已绑定项目")
	if m := getState(t, srv, tok); m["bound"] != true || m["project"] != projA || m["session"] != "" {
		t.Fatalf("state after /bind = %v, want bound %s with empty session", m, projA)
	}

	// One real run (stub seek): the close-out reply carries a run id
	// (W1.4 envelope) and the session writeback lands in /state — the
	// state leg the /new button then resets.
	postMsg(t, srv, tok, "hello")
	fr := wantDefaultFrame(t, tap, "Hello hello")
	if !strings.Contains(fr.data, `"run":"`) {
		t.Errorf("prompt close-out must carry a run id: %s", fr.data)
	}
	sess := getState(t, srv, tok)["session"]
	if sess == nil || sess == "" {
		t.Fatalf("state after the run = %v, want the written-back session id", sess)
	}

	// /projects again: the bound candidate now carries the ← 当前 mark.
	postMsg(t, srv, tok, "/projects")
	wantDefaultFrame(t, tap, projA+"  ← 当前")

	// /new: project kept, session dropped.
	postMsg(t, srv, tok, "/new")
	wantDefaultFrame(t, tap, "已开新会话")
	if m := getState(t, srv, tok); m["project"] != projA || m["session"] != "" {
		t.Fatalf("state after /new = %v, want %s with the session cleared (was %v)", m, projA, sess)
	}

	// /switch projB: rebind, session stays fresh.
	postMsg(t, srv, tok, "/switch "+projB)
	wantDefaultFrame(t, tap, "已切换项目")
	if m := getState(t, srv, tok); m["project"] != projB || m["session"] != "" {
		t.Fatalf("state after /switch = %v, want %s with empty session", m, projB)
	}

	// /cancel with nothing live: the honest ack, binding untouched
	// (the live-run half is TestWeb_StreamCancelClosesRun, W1.4).
	postMsg(t, srv, tok, "/cancel")
	wantDefaultFrame(t, tap, "当前没有正在运行的任务")
	if m := getState(t, srv, tok); m["project"] != projB {
		t.Fatalf("state after /cancel = %v, want binding untouched", m)
	}
}

func TestWeb_PageCommandSurface(t *testing.T) {
	page := string(webPage)
	for _, need := range []string{
		"sendText(typed, true, ready)", // the form still rides the shared passthrough
		"sendText('/cancel', false)",   // …and so do the tree's / stop-key gestures
		// Workspace headers come from the SAME two read-only rpc sources
		// c_lnsdvu's picker used (no new method, no new write path)…
		"rpc('project/list', {})",
		"rpc('settings/get', {})",
		// …a header click binds by sending the same wire a hand-typed
		// /bind would; a session row's continue control resumes…
		"sendText('/bind ' + root, false)",
		"sendText('/resume ' + sid, false)",
		// …and a header's ＋ resets the session inside the project.
		"pendingFresh = here === root ? { kind: 'new' } : { kind: 'bind', root };", // W6-5 lazy: first message fires the /new · /bind
		"typed.startsWith('/')", // command POST → immediate /state refresh
		"body.startsWith('/')",
		"es.onopen = () => { connSet(true); refreshState(); apResync(); };", // reconnect restores the binding display + the approval card stack (W5 c_n37tnr) + the conn light (W5 c_oyp2qf)
	} {
		if !strings.Contains(page, need) {
			t.Errorf("embedded page lost the command-surface piece %q", need)
		}
	}
	// The retired top-bar buttons and their wireCmd helper, pinned ABSENT:
	// with the tree in place these would be a second, unlabelled way into
	// the binding store.
	for _, banned := range []string{
		`id="cmd-bind"`, `id="cmd-projects"`, `id="cmd-switch"`,
		`id="cmd-new"`, `id="cmd-cancel"`,
		"function wireCmd(",
		"openBindPicker",
	} {
		if strings.Contains(page, banned) {
			t.Errorf("embedded page still carries the retired command button %q — the workspace tree owns project selection now", banned)
		}
	}
}

// Also pins the no-new-global-keydown discipline: the picker's nav keys live
// on the filter input, never on document/window.
func TestWeb_PageDirPicker(t *testing.T) {
	page := string(webPage)
	for _, need := range []string{
		"rpc('fs/list'",                    // the ONE read-only method the picker rides
		`id="side-ws-new"`,                 // the entry point (sidebar header, not an input trigger)
		"openDirPicker();",                 // …wired from that button
		"sendText('/bind ' + path, false)", // 选这个目录 → the /bind passthrough, zero new write path
		"setBtn(up, 'arrow-up', '上一级')",    // c_25d2ey：↑ 字符换成 sprite 图标
		"选这个目录",
		"目录名过滤",
		"label: '（' + dm.err + '）'",       // 失败在弹层内一行提示，不外抛不白屏
		"if (dirMode) return;",            // 目录模式独占弹层
		"menu.contains(ev.relatedTarget)", // 焦点进弹层（过滤框）不关层
		"leftEllipsis",                    // 层头路径过长从左侧省略
	} {
		if !strings.Contains(page, need) {
			t.Errorf("embedded page lost the dir-picker piece %q", need)
		}
	}
	// The retired input-context entry, pinned ABSENT: with the sidebar
	// header owning it, a '/bind ' trigger would be a second way to open
	// the same layer from a command the page no longer advertises.
	for _, banned := range []string{
		"/^\\/bind\\s/", // the old args-context regex
		"function bindArgHits(",
	} {
		if strings.Contains(page, banned) {
			t.Errorf("embedded page still carries the retired '/bind ' args entry %q", banned)
		}
	}
	assertNoResidentGlobalKeydown(t, page) // 不新增常驻全局键盘监听（c_7lsngm 纪律）
}
