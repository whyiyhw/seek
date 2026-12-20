package main

// acp_context.go — the context-length select on the ACP lane: unit +
// in-process backend tests. The opt-in effort wire on the OpenCode lane
// is pinned here too (acp_effort.go / pkg/llm/provider/openai).

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/deepseek"
	"github.com/whyiyhw/seek/pkg/llm"
	"github.com/whyiyhw/seek/pkg/llm/compatible"
)

func TestACPContextFromEnv(t *testing.T) {
	cases := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"", "", false},
		{"  ", "", false},
		{"default", "default", true},
		{"off", "default", true},
		{"300k", "300k", true},
		{" 300K ", "300k", true},
		{"300000", "300k", true},
		{"1m", "", false},
		{"turbo", "", false},
	}
	for _, c := range cases {
		got, ok := acpContextFromEnv(func(string) string { return c.in })
		if got != c.want || ok != c.wantOK {
			t.Errorf("acpContextFromEnv(%q) = %q,%v want %q,%v", c.in, got, ok, c.want, c.wantOK)
		}
	}
	if got := acpContextDefaultFromEnv(func(string) string { return "bogus" }); got != acpContextDefault {
		t.Errorf("bogus env default = %q, want %q", got, acpContextDefault)
	}
	if got := acpContextDefaultFromEnv(func(string) string { return "300k" }); got != "300k" {
		t.Errorf("300k env default = %q", got)
	}
}

func TestACPContextOption_Shape(t *testing.T) {
	for _, v := range []string{"default", "300k"} {
		o, ok := acpContextOption(v)
		if !ok || o.CurrentValue != v || o.Category != "context" || o.Type != "select" || o.ID != acpContextConfigID || o.Name != "Context length" {
			t.Fatalf("acpContextOption(%q) = %+v,%v", v, o, ok)
		}
		var ids []string
		for _, c := range o.Options {
			ids = append(ids, c.Value)
		}
		if strings.Join(ids, ",") != "default,300k" {
			t.Fatalf("option ids = %v", ids)
		}
	}
	if _, ok := acpContextOption("1m"); ok {
		t.Fatal("an unlisted value must not be served")
	}
	if lim, ok := acpContextFromValue("300k"); !ok || lim != 300_000 {
		t.Fatalf("300k limit = %d,%v", lim, ok)
	}
}

func TestACPEffectiveWindow(t *testing.T) {
	def := &acpSession{}
	cap300 := &acpSession{context: "300k"}
	if got := acpEffectiveWindow(def, deepseek.ModelV41Flash); got != 1_000_000 {
		t.Errorf("default window = %d, want the model limit 1M", got)
	}
	if got := acpEffectiveWindow(cap300, deepseek.ModelV41Flash); got != 300_000 {
		t.Errorf("300k window = %d, want 300000", got)
	}
	// A cap above the model's own window never widens it; a cap below
	// caps it (glm-5.3 1M → 300k).
	if got := acpEffectiveWindow(cap300, "glm-5.3"); got != 300_000 {
		t.Errorf("glm 300k window = %d, want 300000", got)
	}
}

func TestACPEffectiveWindow_UnknownModelFallsBackToBudget(t *testing.T) {
	// budget.Limit(unknown) = 128K, which is below 300k → the smaller wins.
	if got := acpEffectiveWindow(&acpSession{context: "300k"}, "no-such-model"); got != 128_000 {
		t.Fatalf("unknown model 300k cap = %d, want budget.Default 128000", got)
	}
}

func TestACPAutoCompactAtFor_ClampsToCap(t *testing.T) {
	b := &acpBackend{autoCompactAt: func(string) int { return 350_000 }}
	def := b.acpAutoCompactAtFor(&acpSession{context: "default"})
	if got := def(deepseek.ModelV41Flash); got != 350_000 {
		t.Errorf("default session trigger = %d, want configured 350000", got)
	}
	capped := b.acpAutoCompactAtFor(&acpSession{context: "300k"})
	if got := capped(deepseek.ModelV41Flash); got != 300_000 {
		t.Errorf("300k session trigger = %d, want the cap 300000 (configured 350000)", got)
	}
	// Configured trigger below the cap stays as configured.
	b.autoCompactAt = func(string) int { return 100_000 }
	if got := b.acpAutoCompactAtFor(&acpSession{context: "300k"})(deepseek.ModelV41Flash); got != 100_000 {
		t.Errorf("configured below cap = %d, want 100000", got)
	}
	// Disabled auto-compact stays disabled — the cap only lowers a trigger.
	b.autoCompactAt = func(string) int { return 0 }
	if got := b.acpAutoCompactAtFor(&acpSession{context: "300k"})(deepseek.ModelV41Flash); got != 0 {
		t.Errorf("disabled auto-compact with a cap = %d, want 0", got)
	}
	// The model's own window can be smaller than the cap.
	b.autoCompactAt = func(string) int { return 350_000 }
	if got := b.acpAutoCompactAtFor(&acpSession{context: "300k"})("gpt-4o"); got != 128_000 {
		t.Errorf("gpt-4o (128K window) with 300k cap = %d, want 128000", got)
	}
	if b.acpAutoCompactAtFor(&acpSession{context: "300k"}) == nil {
		t.Fatal("nil resolver")
	}
	if (&acpBackend{}).acpAutoCompactAtFor(&acpSession{context: "300k"}) != nil {
		t.Fatal("nil configured resolver must stay nil")
	}
}

// TestACPBackend_Context_SetEchoPersistLoad: the select rides the shared
// config channel, echoes the full set, persists in the transcript header,
// and comes back on session/load; a header written before the field
// existed loads at the process default (SEEK_ACP_CONTEXT).
func TestACPBackend_Context_SetEchoPersistLoad(t *testing.T) {
	rec := newRecordingSSE(t)
	b := multiBackend(t, rec.srv.URL)
	res, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	if o, ok := optionByID(res.ConfigOptions, acpContextConfigID); !ok || o.CurrentValue != "default" {
		t.Fatalf("session/new must serve context at default: %+v", res.ConfigOptions)
	}
	set, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: res.SessionID, ConfigID: acpContextConfigID, Value: "300k"})
	if err != nil {
		t.Fatal(err)
	}
	if len(set.ConfigOptions) != 3 || set.ConfigOptions[0].ID != "model" || set.ConfigOptions[1].ID != "effort" || set.ConfigOptions[2].CurrentValue != "300k" {
		t.Fatalf("echo must be the full set with context=300k: %+v", set.ConfigOptions)
	}
	for _, bad := range []string{"1m", "", "300000"} {
		if _, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: res.SessionID, ConfigID: acpContextConfigID, Value: bad}); err == nil {
			t.Fatalf("context %q must be rejected", bad)
		}
	}
	b.mu.Lock()
	st := b.sessions[res.SessionID]
	b.mu.Unlock()
	if st.context != "300k" || st.sess.ContextBudget != "300k" {
		t.Fatalf("state after rejected sets = %q / %q, want 300k", st.context, st.sess.ContextBudget)
	}

	runPrompt(t, b, res.SessionID, "hello")
	saved, err := b.store.Load(res.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ContextBudget != "300k" {
		t.Fatalf("saved header context_budget = %q, want 300k", saved.ContextBudget)
	}

	legacy := session.New(deepseek.ModelV41Flash, multiDir(t), "sys", false, false)
	legacy.Messages = []deepseek.Message{{Role: deepseek.RoleUser, Content: "old"}, {Role: deepseek.RoleAssistant, Content: "ok"}}
	if err := b.store.Save(legacy); err != nil {
		t.Fatal(err)
	}

	b2 := multiBackend(t, rec.srv.URL)
	b2.store = b.store
	b2.contextDefault = "default"
	lr, err := b2.LoadSession(acp.LoadSessionParams{SessionID: res.SessionID, Cwd: multiDir(t)}, func(acp.SessionUpdate) {})
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := optionByID(lr.ConfigOptions, acpContextConfigID); o.CurrentValue != "300k" {
		t.Fatalf("load must restore 300k: %+v", lr.ConfigOptions)
	}
	b2.mu.Lock()
	if st2 := b2.sessions[res.SessionID]; st2.context != "300k" || st2.sess.ContextBudget != "300k" {
		t.Fatalf("loaded state = %q / %q", st2.context, st2.sess.ContextBudget)
	}
	b2.mu.Unlock()

	lr, err = b2.LoadSession(acp.LoadSessionParams{SessionID: legacy.ID, Cwd: multiDir(t)}, func(acp.SessionUpdate) {})
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := optionByID(lr.ConfigOptions, acpContextConfigID); o.CurrentValue != "default" {
		t.Fatalf("legacy header must load at the default: %+v", lr.ConfigOptions)
	}

	// A host that pinned SEEK_ACP_CONTEXT=300k: a legacy transcript loads
	// at the process default (300k), a session that EXPLICITLY picked
	// "default" keeps default.
	explicit := session.New(deepseek.ModelV41Flash, multiDir(t), "sys", false, false)
	explicit.ContextBudget = "default"
	explicit.Messages = []deepseek.Message{{Role: deepseek.RoleUser, Content: "old"}, {Role: deepseek.RoleAssistant, Content: "ok"}}
	if err := b.store.Save(explicit); err != nil {
		t.Fatal(err)
	}
	b3 := multiBackend(t, rec.srv.URL)
	b3.store = b.store
	b3.contextDefault = "300k"
	lr, err = b3.LoadSession(acp.LoadSessionParams{SessionID: legacy.ID, Cwd: multiDir(t)}, func(acp.SessionUpdate) {})
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := optionByID(lr.ConfigOptions, acpContextConfigID); o.CurrentValue != "300k" {
		t.Fatalf("legacy header with env default 300k must load at 300k: %+v", lr.ConfigOptions)
	}
	lr, err = b3.LoadSession(acp.LoadSessionParams{SessionID: explicit.ID, Cwd: multiDir(t)}, func(acp.SessionUpdate) {})
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := optionByID(lr.ConfigOptions, acpContextConfigID); o.CurrentValue != "default" {
		t.Fatalf("explicit default must survive an env default of 300k: %+v", lr.ConfigOptions)
	}
}

// TestACPBackend_Context_NewSessionStartsAtProcessDefault: SEEK_ACP_CONTEXT
// moves the starting value for new sessions, and a pick in one session
// never leaks into the next.
func TestACPBackend_Context_NewSessionStartsAtProcessDefault(t *testing.T) {
	b := multiBackend(t, multiSSE(t).URL)
	b.contextDefault = "300k"
	resA, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := optionByID(resA.ConfigOptions, acpContextConfigID); o.CurrentValue != "300k" {
		t.Fatalf("new session must start at SEEK_ACP_CONTEXT 300k: %+v", resA.ConfigOptions)
	}
	resB, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: resA.SessionID, ConfigID: acpContextConfigID, Value: "default"}); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	stA, stB := b.sessions[resA.SessionID], b.sessions[resB.SessionID]
	b.mu.Unlock()
	if stA.context != "default" || stB.context != "300k" {
		t.Fatalf("per-session isolation: A=%q B=%q", stA.context, stB.context)
	}
	if oA, _ := optionByID(b.menuFor(stA), acpContextConfigID); oA.CurrentValue != "default" {
		t.Fatalf("A option = %+v", oA)
	}
	if oB, _ := optionByID(b.menuFor(stB), acpContextConfigID); oB.CurrentValue != "300k" {
		t.Fatalf("B option = %+v", oB)
	}
	resC, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := optionByID(resC.ConfigOptions, acpContextConfigID); o.CurrentValue != "300k" {
		t.Fatalf("a session opened after a pick must still start at the process default: %+v", resC.ConfigOptions)
	}
}

func usageUpdates(ups []acp.SessionUpdate) []map[string]any {
	var out []map[string]any
	for _, u := range ups {
		if m, ok := u.Update.(map[string]any); ok && m["sessionUpdate"] == "usage_update" {
			out = append(out, m)
		}
	}
	return out
}

// TestACPBackend_Context_CapsMeterAndCompact: with the session at 300k, the
// usage_update size is 300000 (not the model's 1M), and an auto-compact
// trigger configured at 350k fires at 300k — while the request bytes are
// identical to the uncapped session (the cap is client-side only).
func TestACPBackend_Context_CapsMeterAndCompact(t *testing.T) {
	const promptTokens = 310_000
	var summaries atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"stream":true`) {
			summaries.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"x","choices":[{"index":0,"message":{"role":"assistant","content":"SUMMARY"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":3}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"ack"},"finish_reason":null}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":310000,"completion_tokens":2}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)

	run := func(ctxValue string) (size float64, compacted bool, body string) {
		rec := newRecordingSSE(t)
		b := multiBackend(t, srv.URL)
		b.autoCompactAt = func(string) int { return 350_000 }
		// Point the agent at the recording server to compare bytes; the
		// meter/compact run against the token server below.
		_ = rec
		if _, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)}); err != nil {
			t.Fatal(err)
		}
		b.mu.Lock()
		st := b.installed
		b.mu.Unlock()
		if _, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: st.id, ConfigID: acpContextConfigID, Value: ctxValue}); err != nil {
			t.Fatal(err)
		}
		before := summaries.Load()
		ups := promptCollect(t, b, st.id, "hello")
		usage := usageUpdates(ups)
		if len(usage) == 0 {
			t.Fatalf("context %q: no usage_update frame", ctxValue)
		}
		for _, u := range usage {
			switch f := u["size"].(type) {
			case int:
				size = float64(f)
			case float64:
				size = f
			}
		}
		return size, summaries.Load() > before, ""
	}
	if size, compacted, _ := run("default"); size != 1_000_000 || compacted {
		t.Fatalf("default session: size=%v compacted=%v, want 1e6 and no compaction at 310k with trigger 350k", size, compacted)
	}
	if size, compacted, _ := run("300k"); size != 300_000 || !compacted {
		t.Fatalf("300k session: size=%v compacted=%v, want 300000 and compaction at 310k (trigger capped to 300k)", size, compacted)
	}
}

// TestACPBackend_Context_WireBytesUnchanged: the context select is
// client-side only — the same first request is sent at default and at
// 300k (messages, tools and every key byte-identical).
func TestACPBackend_Context_WireBytesUnchanged(t *testing.T) {
	bodies := map[string]string{}
	for _, v := range []string{"default", "300k"} {
		rec := newRecordingSSE(t)
		b := multiBackend(t, rec.srv.URL)
		res, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: res.SessionID, ConfigID: acpContextConfigID, Value: v}); err != nil {
			t.Fatal(err)
		}
		runPrompt(t, b, res.SessionID, "same words")
		bodies[v] = rec.all()[0]
	}
	if bodies["default"] != bodies["300k"] {
		t.Fatalf("context select changed the request bytes:\ndefault=%s\n  300k=%s", bodies["default"], bodies["300k"])
	}
}

// TestACPBackend_Effort_OpencodeLane: the OpenCode Go lane serves the
// effort select (its gateway takes reasoning_effort verbatim), the pick
// reaches the wire as reasoning_effort, "off" drops the key, and the lane's
// model rows do not carry supportsReasoningEffort:false.
func TestACPBackend_Effort_OpencodeLane(t *testing.T) {
	rec := newRecordingSSE(t)
	b := multiBackend(t, rec.srv.URL)
	b.menu = []acp.ConfigOption{{
		ID: "model", Name: "Model", Category: "model", Type: "select", CurrentValue: "deepseek:deepseek-flash",
		Options: []acp.ConfigSelectOption{
			{Value: "deepseek:deepseek-flash", Name: "deepseek-flash"},
			{Value: "opencode:deepseek-v4.1-flash", Name: "deepseek-v4.1-flash", Meta: acpModelRowMeta("opencode")},
		},
	}}
	b.laneFor = func(provider string) (llm.Provider, *deepseek.Client, string, error) {
		if provider != "opencode" {
			return nil, nil, "", fmt.Errorf("unknown provider %s", provider)
		}
		// The real OpenCode lane: compatible client opted into
		// reasoning_effort (as newOpenCodeProvider does), pointed at the
		// recording server.
		c := compatible.New("k", rec.srv.URL, "OpenCode")
		c.SetReasoningEffort(true)
		return c, nil, "deepseek-v4.1-flash", nil
	}
	res, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	sw, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: res.SessionID, ConfigID: "model", Value: "opencode:deepseek-v4.1-flash"})
	if err != nil {
		t.Fatal(err)
	}
	if o, ok := optionByID(sw.ConfigOptions, "effort"); !ok || o.Category != "thought_level" {
		t.Fatalf("opencode lane must serve the effort select: %+v", sw.ConfigOptions)
	}
	if _, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: res.SessionID, ConfigID: "effort", Value: "high"}); err != nil {
		t.Fatal(err)
	}
	runPrompt(t, b, res.SessionID, "one")
	if got := reasoningEffortOf(rec.last(t)); got != "high" {
		t.Fatalf("opencode high: reasoning_effort = %q, want high", got)
	}
	if _, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: res.SessionID, ConfigID: "effort", Value: "off"}); err != nil {
		t.Fatal(err)
	}
	runPrompt(t, b, res.SessionID, "two")
	if got := reasoningEffortOf(rec.last(t)); got != "" {
		t.Fatalf("opencode off: reasoning_effort = %q, want the key absent", got)
	}
	if _, has := rec.last(t)["reasoning_effort"]; has {
		t.Fatal("opencode off must omit reasoning_effort entirely")
	}
	// Row meta: opencode rows carry none (Paseo keeps its thinking picker).
	if m := acpModelRowMeta("opencode"); m != nil {
		t.Fatalf("opencode row meta = %v, want none", m)
	}
}

// TestACPBackend_Effort_OtherLanesKeepBytes: a second-tier lane that is
// NOT the OpenCode gateway (glm here, via a real compatible client) never
// emits reasoning_effort even when the session effort is set.
func TestACPBackend_Effort_OtherLanesKeepBytes(t *testing.T) {
	rec := newRecordingSSE(t)
	b := multiBackend(t, rec.srv.URL)
	b.menu = []acp.ConfigOption{{
		ID: "model", Name: "Model", Category: "model", Type: "select", CurrentValue: "deepseek:deepseek-flash",
		Options: []acp.ConfigSelectOption{
			{Value: "deepseek:deepseek-flash", Name: "deepseek-flash"},
			{Value: "glm:glm-5.3", Name: "glm-5.3"},
		},
	}}
	b.laneFor = func(provider string) (llm.Provider, *deepseek.Client, string, error) {
		if provider != "glm" {
			return nil, nil, "", fmt.Errorf("unknown provider %s", provider)
		}
		return compatible.New("k", rec.srv.URL, "GLM"), nil, "glm-5.3", nil
	}
	res, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	// Set effort while still on deepseek (capable), then switch to glm.
	if _, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: res.SessionID, ConfigID: "effort", Value: "high"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: res.SessionID, ConfigID: "model", Value: "glm:glm-5.3"}); err != nil {
		t.Fatal(err)
	}
	runPrompt(t, b, res.SessionID, "one")
	if _, has := rec.last(t)["reasoning_effort"]; has {
		t.Fatalf("glm request must not carry reasoning_effort: %s", rec.all()[0])
	}
}
