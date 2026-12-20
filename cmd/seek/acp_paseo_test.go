package main

// c_zbxkgu — the Paseo-facing ACP surfaces: the effort select (item 3)
// and the wire-only plan / available_commands / session_info updates
// (item 4). Unit + in-process backend tests; the real-binary fixture is
// acp_paseo_e2e_test.go.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/internal/skill"
	plantool "github.com/whyiyhw/seek/internal/tools/plan"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// recordingSSE is multiSSE plus a body log: every request answers "ack",
// and the raw request bodies are kept for wire assertions.
type recordingSSE struct {
	srv    *httptest.Server
	mu     sync.Mutex
	bodies []string
}

func newRecordingSSE(t *testing.T) *recordingSSE {
	t.Helper()
	r := &recordingSSE{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.bodies = append(r.bodies, string(raw))
		r.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"ack"},"finish_reason":null}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *recordingSSE) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.bodies...)
}

func (r *recordingSSE) last(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	b := r.all()
	if len(b) == 0 {
		t.Fatal("no request recorded")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(b[len(b)-1]), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// reasoningEffortOf is the request's reasoning_effort ("" when absent).
func reasoningEffortOf(m map[string]json.RawMessage) string {
	var s string
	_ = json.Unmarshal(m["reasoning_effort"], &s)
	return s
}

// promptCollect runs one turn and returns every session/update it sent.
func promptCollect(t *testing.T, b *acpBackend, sid, text string) []acp.SessionUpdate {
	t.Helper()
	var out []acp.SessionUpdate
	var mu sync.Mutex
	res, err := b.Prompt(context.Background(), acp.PromptParams{
		SessionID: sid, Prompt: []acp.ContentBlock{{Type: "text", Text: text}},
	}, func(u acp.SessionUpdate) { mu.Lock(); out = append(out, u); mu.Unlock() })
	if err != nil || res.StopReason != acp.StopEndTurn {
		t.Fatalf("prompt %q: %v / %q", text, err, res.StopReason)
	}
	return out
}

func optionByID(opts []acp.ConfigOption, id string) (acp.ConfigOption, bool) {
	for _, o := range opts {
		if o.ID == id {
			return o, true
		}
	}
	return acp.ConfigOption{}, false
}

// --- item 3: effort ------------------------------------------------------

func TestACPEffortFromEnv(t *testing.T) {
	cases := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"", "", false},
		{"  ", "", false},
		{"off", "", true},
		{"NONE", "", true},
		{" High ", "high", true},
		{"max", "max", true},
		{"low", "", false}, // CLI-only rung; the select does not list it
		{"turbo", "", false},
	}
	for _, c := range cases {
		got, ok := acpEffortFromEnv(func(string) string { return c.in })
		if got != c.want || ok != c.wantOK {
			t.Errorf("acpEffortFromEnv(%q) = %q,%v want %q,%v", c.in, got, ok, c.want, c.wantOK)
		}
	}
}

// TestACPEffortOption_Shape pins the wire: thought_level category (the
// key Paseo's thinking picker reads), off/high/max ids, currentValue from
// the agent vocabulary, and no option at all for a value it can't list.
func TestACPEffortOption_Shape(t *testing.T) {
	for effort, want := range map[string]string{"": "off", "high": "high", "max": "max"} {
		o, ok := acpEffortOption(effort)
		if !ok || o.CurrentValue != want || o.Category != "thought_level" || o.Type != "select" || o.ID != "effort" {
			t.Fatalf("acpEffortOption(%q) = %+v,%v", effort, o, ok)
		}
		var ids []string
		for _, v := range o.Options {
			ids = append(ids, v.Value)
		}
		if !reflect.DeepEqual(ids, []string{"off", "high", "max"}) {
			t.Fatalf("option ids = %v", ids)
		}
	}
	if _, ok := acpEffortOption("low"); ok {
		t.Fatal(`"low" must not be served: currentValue would be missing from its own options`)
	}
}

// TestACPBackend_Effort_SetEchoAndLanes: set/echo on the DeepSeek lane,
// invalid values rejected with state untouched, the option hidden (and a
// set refused) once the session moves to a second-tier lane, and back —
// the pick survives the round trip.
func TestACPBackend_Effort_SetEchoAndLanes(t *testing.T) {
	b := newSwitchTestBackend(t)
	st := b.sessions["sess-1"]
	if o, ok := optionByID(b.menuFor(st), "effort"); !ok || o.CurrentValue != "off" {
		t.Fatalf("deepseek lane must serve effort (current off): %+v", b.menuFor(st))
	}

	res, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: "sess-1", ConfigID: "effort", Value: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if b.ag.Effort() != "high" {
		t.Fatalf("agent effort = %q, want high", b.ag.Effort())
	}
	if len(res.ConfigOptions) != 3 || res.ConfigOptions[0].CurrentValue != "deepseek:deepseek-flash" || res.ConfigOptions[1].CurrentValue != "high" || res.ConfigOptions[2].ID != acpContextConfigID {
		t.Fatalf("echo must be the FULL set with the new value: %+v", res.ConfigOptions)
	}

	for _, bad := range []string{"turbo", "low", ""} {
		if _, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: "sess-1", ConfigID: "effort", Value: bad}); err == nil {
			t.Fatalf("effort %q must be rejected", bad)
		}
	}
	if b.ag.Effort() != "high" || st.effort != "high" {
		t.Fatalf("a rejected set must not move state: agent=%q st=%q", b.ag.Effort(), st.effort)
	}

	res, err = b.SetConfigOption(acp.SetConfigOptionParams{SessionID: "sess-1", ConfigID: "model", Value: "glm:glm-5.3"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := optionByID(res.ConfigOptions, "effort"); ok || len(res.ConfigOptions) != 2 {
		t.Fatalf("glm lane must not serve effort (only model + context): %+v", res.ConfigOptions)
	}
	if _, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: "sess-1", ConfigID: "effort", Value: "max"}); err == nil || !strings.Contains(err.Error(), "lane") {
		t.Fatalf("effort on glm must be refused naming the lane, got %v", err)
	}

	res, err = b.SetConfigOption(acp.SetConfigOptionParams{SessionID: "sess-1", ConfigID: "model", Value: "deepseek:deepseek-flash"})
	if err != nil {
		t.Fatal(err)
	}
	if o, ok := optionByID(res.ConfigOptions, "effort"); !ok || o.CurrentValue != "high" {
		t.Fatalf("back on deepseek the pick must survive: %+v", res.ConfigOptions)
	}
}

// TestACPModelMenu_RowMeta: lanes without a reasoning parameter say "no
// reasoning effort" in _meta (Paseo hides its per-model thinking picker on
// them); rows on the effort-capable lanes (deepseek, opencode) carry none
// and inherit the session's thought_level option.
func TestACPModelMenu_RowMeta(t *testing.T) {
	for _, lane := range []string{"deepseek", "opencode"} {
		if m := acpModelRowMeta(lane); m != nil {
			t.Fatalf("%s row meta = %v, want none", lane, m)
		}
	}
	for _, lane := range []string{"glm", "anthropic", "opendesign"} {
		if m := acpModelRowMeta(lane); m["supportsReasoningEffort"] != false {
			t.Fatalf("%s row meta = %v", lane, m)
		}
	}
}

// TestACPBackend_Effort_PerSessionIsolation: two sessions, one process.
// An effort pick in A reaches A's requests only; B keeps the process
// default; a session opened AFTER the pick still starts at the default.
func TestACPBackend_Effort_PerSessionIsolation(t *testing.T) {
	rec := newRecordingSSE(t)
	b := multiBackend(t, rec.srv.URL)
	b.ag.SetEffort("max")
	b.effortDefault = "max"
	resA, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	resB, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: resA.SessionID, ConfigID: "effort", Value: "high"}); err != nil {
		t.Fatal(err)
	}

	runPrompt(t, b, resB.SessionID, "b1")
	if got := reasoningEffortOf(rec.last(t)); got != "max" {
		t.Fatalf("B request reasoning_effort = %q, want the default max", got)
	}
	runPrompt(t, b, resA.SessionID, "a1")
	if got := reasoningEffortOf(rec.last(t)); got != "high" {
		t.Fatalf("A request reasoning_effort = %q, want high", got)
	}
	runPrompt(t, b, resB.SessionID, "b2")
	if got := reasoningEffortOf(rec.last(t)); got != "max" {
		t.Fatalf("B after A's turn = %q, want max (no leak through the shared agent)", got)
	}

	resC, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := optionByID(resC.ConfigOptions, "effort"); o.CurrentValue != "max" {
		t.Fatalf("a new session must start at the default, got %+v", resC.ConfigOptions)
	}
	// B's own option still reads max; A's reads high.
	b.mu.Lock()
	stA, stB := b.sessions[resA.SessionID], b.sessions[resB.SessionID]
	b.mu.Unlock()
	if a, _ := optionByID(b.menuFor(stA), "effort"); a.CurrentValue != "high" {
		t.Fatalf("A option = %+v", a)
	}
	if bo, _ := optionByID(b.menuFor(stB), "effort"); bo.CurrentValue != "max" {
		t.Fatalf("B option = %+v", bo)
	}
}

// TestACPBackend_Effort_PersistAndLoad: the pick rides the transcript
// header and comes back on session/load; a header with "" (every ACP
// transcript written before this lane persisted effort) loads at the
// process default, NOT as "off".
func TestACPBackend_Effort_PersistAndLoad(t *testing.T) {
	rec := newRecordingSSE(t)
	b := multiBackend(t, rec.srv.URL)
	b.effortDefault = "max"
	b.ag.SetEffort("max")
	res, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: res.SessionID, ConfigID: "effort", Value: "high"}); err != nil {
		t.Fatal(err)
	}
	runPrompt(t, b, res.SessionID, "hello")
	saved, err := b.store.Load(res.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Effort != "high" {
		t.Fatalf("saved effort = %q, want high", saved.Effort)
	}

	legacy := session.New(deepseek.ModelV41Flash, multiDir(t), "sys", false, false)
	legacy.Messages = []deepseek.Message{{Role: deepseek.RoleUser, Content: "old"}, {Role: deepseek.RoleAssistant, Content: "ok"}}
	if err := b.store.Save(legacy); err != nil {
		t.Fatal(err)
	}

	b2 := multiBackend(t, rec.srv.URL)
	b2.store = b.store
	b2.effortDefault = "max"
	lr, err := b2.LoadSession(acp.LoadSessionParams{SessionID: res.SessionID, Cwd: multiDir(t)}, func(acp.SessionUpdate) {})
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := optionByID(lr.ConfigOptions, "effort"); o.CurrentValue != "high" || b2.ag.Effort() != "high" {
		t.Fatalf("load must restore high: option %+v agent %q", o, b2.ag.Effort())
	}
	lr, err = b2.LoadSession(acp.LoadSessionParams{SessionID: legacy.ID, Cwd: multiDir(t)}, func(acp.SessionUpdate) {})
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := optionByID(lr.ConfigOptions, "effort"); o.CurrentValue != "max" || b2.ag.Effort() != "max" {
		t.Fatalf("legacy \"\" header must load at the default max: option %+v agent %q", o, b2.ag.Effort())
	}
}

// TestACPBackend_Effort_OnlyRequestParamsMove is the byte test: the same
// conversation sent at effort off and at effort high differs ONLY in the
// request params effort owns — messages, tools and every other key are
// byte-identical (prefix cache intact; history never rewritten).
func TestACPBackend_Effort_OnlyRequestParamsMove(t *testing.T) {
	bodies := map[string]map[string]json.RawMessage{}
	for _, v := range []string{"off", "high"} {
		rec := newRecordingSSE(t)
		b := newSwitchTestBackend(t)
		b.ag = mustAgentAt(t, rec.srv.URL)
		if _, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: "sess-1", ConfigID: "effort", Value: v}); err != nil {
			t.Fatal(err)
		}
		promptCollect(t, b, "sess-1", "same words")
		bodies[v] = rec.last(t)
	}
	owned := map[string]bool{"reasoning_effort": true, "thinking": true, "max_tokens": true}
	keys := map[string]bool{}
	for _, m := range bodies {
		for k := range m {
			keys[k] = true
		}
	}
	moved := 0
	for k := range keys {
		if string(bodies["off"][k]) == string(bodies["high"][k]) {
			continue
		}
		if !owned[k] {
			t.Errorf("key %q differs between off and high:\n off=%s\nhigh=%s", k, bodies["off"][k], bodies["high"][k])
		}
		moved++
	}
	if moved == 0 {
		t.Fatal("effort high must change the request (reasoning_effort)")
	}
	if string(bodies["off"]["messages"]) != string(bodies["high"]["messages"]) {
		t.Fatal("messages bytes must be identical across efforts")
	}
}

func mustAgentAt(t *testing.T, url string) *agent.Agent {
	t.Helper()
	ag, err := agent.New(agent.Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(url)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: "sys",
	})
	if err != nil {
		t.Fatal(err)
	}
	return ag
}

// --- item 4: plan --------------------------------------------------------

func TestACPPlanUpdate_Mapping(t *testing.T) {
	u := acpPlanUpdate([]agent.PlanStep{
		{Text: "a", Status: "completed"},
		{Text: "b", Status: "in_progress"},
		{Text: "c", Status: "pending"},
		{Text: "d", Status: "skipped"},
		{Text: "e", Status: "weird"}, // unknown → pending, never dropped
	})
	b, _ := json.Marshal(u)
	want := `{"sessionUpdate":"plan","entries":[` +
		`{"content":"a","priority":"medium","status":"completed"},` +
		`{"content":"b","priority":"medium","status":"in_progress"},` +
		`{"content":"c","priority":"medium","status":"pending"},` +
		`{"content":"d (skipped)","priority":"medium","status":"completed"},` +
		`{"content":"e","priority":"medium","status":"pending"}]}`
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
	if b, _ := json.Marshal(acpPlanUpdate(nil)); string(b) != `{"sessionUpdate":"plan","entries":[]}` {
		t.Fatalf("cleared plan = %s", b)
	}
}

func TestACPUpdate_PlanStepUpdated(t *testing.T) {
	u, ok := acpUpdate("s1", "/p", agent.PlanStepUpdated{Steps: []agent.PlanStep{{Text: "x", Status: "in_progress"}}, CurrentIdx: 0}, nil)
	if !ok || u.SessionID != "s1" {
		t.Fatalf("PlanStepUpdated must surface: %+v %v", u, ok)
	}
	pu, isPlan := u.Update.(acp.PlanUpdate)
	if !isPlan || pu.SessionUpdate != "plan" || len(pu.Entries) != 1 || pu.Entries[0].Status != "in_progress" {
		t.Fatalf("update = %+v", u.Update)
	}
}

// planTranscript is a propose approval followed by plan(start 1),
// plan(complete 1), plan(start 2) — the real persisted shape (tool rows
// carry no Name; the fold recovers it from the assistant call).
func planTranscript() []deepseek.Message {
	call := func(id, name, args string) deepseek.Message {
		return deepseek.Message{Role: deepseek.RoleAssistant, ToolCalls: []deepseek.ToolCall{{ID: id, Type: "function",
			Function: deepseek.ToolCallFunc{Name: name, Arguments: args}}}}
	}
	res := func(id, content string) deepseek.Message {
		return deepseek.Message{Role: deepseek.RoleTool, ToolCallID: id, Content: content}
	}
	return []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "do it"},
		call("p1", "propose", `{"problem":"x","steps":["one","two","three"]}`),
		res("p1", "[plan: approved]"),
		call("s1", "plan", `{"action":"start","index":1}`),
		res("s1", "ok"),
		call("s2", "plan", `{"action":"complete","index":1}`),
		res("s2", "ok"),
		call("s3", "plan", `{"action":"start","index":2}`),
		res("s3", "ok"),
	}
}

func TestACPReplayPlan(t *testing.T) {
	u, ok := acpReplayPlan("sid", planTranscript())
	if !ok || u.SessionID != "sid" {
		t.Fatalf("replay plan missing: %+v %v", u, ok)
	}
	pu := u.Update.(acp.PlanUpdate)
	var got []string
	for _, e := range pu.Entries {
		got = append(got, e.Content+"="+e.Status)
	}
	if !reflect.DeepEqual(got, []string{"one=completed", "two=in_progress", "three=pending"}) {
		t.Fatalf("folded plan = %v", got)
	}
	if _, ok := acpReplayPlan("sid", []deepseek.Message{{Role: deepseek.RoleUser, Content: "hi"}}); ok {
		t.Fatal("no approved plan → no update (a blank todo row helps nobody)")
	}
}

// TestACPBackend_LoadSession_ReplaysPlanAndRestoresTool: load replays the
// history THEN one plan snapshot, and reseeds the plan tool from the same
// transcript (so a plan(start) after the reload acts on this plan).
func TestACPBackend_LoadSession_ReplaysPlanAndRestoresTool(t *testing.T) {
	b, store := loadTestBackend(t)
	pt := plantool.New(nil)
	b.restorePlan = func(msgs []deepseek.Message) {
		steps, cur, _ := plantool.ReconstructFromTranscript(msgs)
		pt.Restore(steps, cur)
	}
	stored := session.New(deepseek.ModelV41Flash, mustGetwd(t), "sys", false, false)
	stored.Messages = planTranscript()
	if err := store.Save(stored); err != nil {
		t.Fatal(err)
	}
	var replayed []acp.SessionUpdate
	if _, err := b.LoadSession(acp.LoadSessionParams{SessionID: stored.ID}, func(u acp.SessionUpdate) { replayed = append(replayed, u) }); err != nil {
		t.Fatal(err)
	}
	last := replayed[len(replayed)-1]
	if pu, ok := last.Update.(acp.PlanUpdate); !ok || len(pu.Entries) != 3 {
		t.Fatalf("last replayed update must be the plan snapshot, got %+v", last.Update)
	}
	steps, cur := pt.Snapshot()
	if len(steps) != 3 || cur != 1 {
		t.Fatalf("plan tool not reseeded from the transcript: %+v cur=%d", steps, cur)
	}
}

// TestACPBackend_SwitchRestoresPlanPerSession: the process-level plan tool
// is reseeded from the switched-in session's own transcript.
func TestACPBackend_SwitchRestoresPlanPerSession(t *testing.T) {
	b := multiBackend(t, multiSSE(t).URL)
	var seen [][]deepseek.Message
	b.restorePlan = func(msgs []deepseek.Message) { seen = append(seen, msgs) }
	resA, _ := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	resB, _ := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	runPrompt(t, b, resA.SessionID, "a")
	runPrompt(t, b, resB.SessionID, "b")
	runPrompt(t, b, resA.SessionID, "a2")
	if len(seen) != 2 {
		t.Fatalf("restorePlan calls = %d, want 2 (one per switch)", len(seen))
	}
	if len(seen[0]) != 0 || !hasUserMsg(seen[1], "a") {
		t.Fatalf("each switch must fold THAT session's history: %v", seen)
	}
}

func hasUserMsg(msgs []deepseek.Message, prefix string) bool {
	for _, m := range msgs {
		if m.Role == deepseek.RoleUser && strings.HasPrefix(m.Content, prefix) {
			return true
		}
	}
	return false
}

// --- item 4: commands ----------------------------------------------------

func testSkills() *skill.Set {
	s := skill.NewSet()
	s.Add(&skill.Skill{Name: "review-pr", Description: "Review a pull request.\nSecond line is dropped."})
	s.Add(&skill.Skill{Name: "long", Description: strings.Repeat("x", 300)})
	return s
}

func TestACPSkillCommands(t *testing.T) {
	cmds := acpSkillCommands(testSkills())
	if len(cmds) != 2 || cmds[0].Name != "review-pr" || cmds[0].Description != "Review a pull request." ||
		cmds[0].Input == nil || cmds[0].Input.Hint == "" {
		t.Fatalf("commands = %+v", cmds)
	}
	if n := len([]rune(cmds[1].Description)); n != acpCommandDescMaxRunes+1 { // + ellipsis
		t.Fatalf("long description not capped: %d runes", n)
	}
	b, _ := json.Marshal(acp.NewAvailableCommandsUpdate(acpSkillCommands(nil)))
	if !strings.Contains(string(b), `"availableCommands":[]`) {
		t.Fatalf("no skills must still send an empty list: %s", b)
	}
}

func TestACPExpandSkillCommand(t *testing.T) {
	sk := testSkills()
	cases := []struct{ in, want string }{
		{"/review-pr fix the race", skill.UsePrompt("review-pr", "fix the race")},
		{"/review-pr", skill.UsePrompt("review-pr", "")},
		{"/review-pr   \n", skill.UsePrompt("review-pr", "")},
		{"/review-pr line1\n\nline2", skill.UsePrompt("review-pr", "line1\n\nline2")},
		{"/review-prs x", "/review-prs x"},                         // prefix of a longer word: not the command
		{"/unknown do", "/unknown do"},                             // not advertised
		{"/Users/me/file.go explain", "/Users/me/file.go explain"}, // a path
		{"please /review-pr", "please /review-pr"},                 // not at the start
		{"/", "/"},
		{"", ""},
	}
	for _, c := range cases {
		if got := acpExpandSkillCommand(c.in, sk); got != c.want {
			t.Errorf("expand(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := acpExpandSkillCommand("/review-pr x", nil); got != "/review-pr x" {
		t.Fatalf("nil skills must pass through: %q", got)
	}
}

// TestSkillUsePrompt_TUIBytes pins the shared rendering to the bytes the
// TUI's /skill use has always submitted.
func TestSkillUsePrompt_TUIBytes(t *testing.T) {
	if got := skill.UsePrompt("x", ""); got != `Please use the "x" skill.` {
		t.Fatal(got)
	}
	if got := skill.UsePrompt("x", "t"); got != "Please use the \"x\" skill for the following task:\n\nt" {
		t.Fatal(got)
	}
}

// TestACPBackend_SkillCommandReachesModelAsUsePrompt: end to end through
// Prompt — the request's user message is the TUI text, not the slash; a
// non-command prompt reaches the model byte-for-byte.
func TestACPBackend_SkillCommandReachesModelAsUsePrompt(t *testing.T) {
	rec := newRecordingSSE(t)
	b := multiBackend(t, rec.srv.URL)
	b.skills = testSkills()
	res, _ := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	runPrompt(t, b, res.SessionID, "/review-pr check main.go")
	if got := lastUserContent([]byte(rec.all()[0])); !strings.HasPrefix(got, skill.UsePrompt("review-pr", "check main.go")) {
		t.Fatalf("model saw %q", got)
	}
	runPrompt(t, b, res.SessionID, "/unknown keep me")
	if got := lastUserContent([]byte(rec.all()[1])); !strings.HasPrefix(got, "/unknown keep me") {
		t.Fatalf("non-command must pass through, model saw %q", got)
	}
}

// --- item 4: SessionStarted + title ---------------------------------------

func TestACPBackend_SessionStarted_CommandsThenNoTitleForNew(t *testing.T) {
	b := multiBackend(t, multiSSE(t).URL)
	b.skills = testSkills()
	res, _ := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	var got []acp.SessionUpdate
	b.SessionStarted(res.SessionID, func(u acp.SessionUpdate) { got = append(got, u) })
	if len(got) != 1 {
		t.Fatalf("new session: want only the command inventory, got %+v", got)
	}
	cu, ok := got[0].Update.(acp.AvailableCommandsUpdate)
	if !ok || len(cu.AvailableCommands) != 2 || got[0].SessionID != res.SessionID {
		t.Fatalf("inventory = %+v", got[0])
	}
}

func titleUpdates(us []acp.SessionUpdate) []string {
	var out []string
	for _, u := range us {
		if t, ok := u.Update.(acp.SessionInfoUpdate); ok {
			out = append(out, t.Title)
		}
	}
	return out
}

// TestACPBackend_Title_OnceAfterFirstTurn: the title (session/list's
// derivation: first line, 80-rune cut) goes out after the first saved
// turn, never again while it does not change, and comes back on load.
func TestACPBackend_Title_OnceAfterFirstTurn(t *testing.T) {
	b := multiBackend(t, multiSSE(t).URL)
	res, _ := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	long := strings.Repeat("长", 100)
	first := promptCollect(t, b, res.SessionID, long+"\nsecond line")
	want := strings.Repeat("长", session.TitleMaxRunes) + "…"
	if got := titleUpdates(first); !reflect.DeepEqual(got, []string{want}) {
		t.Fatalf("first turn titles = %q, want [%q]", got, want)
	}
	// The title frame precedes the termination frame (frame-then-response).
	var sawTitle bool
	for _, u := range first {
		if _, ok := u.Update.(acp.SessionInfoUpdate); ok {
			sawTitle = true
		}
		if m, ok := u.Update.(map[string]any); ok && m["sessionUpdate"] == "_seek_turn_stop" && !sawTitle {
			t.Fatal("title must be sent before the turn-stop frame")
		}
	}
	if got := titleUpdates(promptCollect(t, b, res.SessionID, "again")); len(got) != 0 {
		t.Fatalf("unchanged title re-sent: %q", got)
	}

	b2 := multiBackend(t, multiSSE(t).URL)
	b2.store = b.store
	if _, err := b2.LoadSession(acp.LoadSessionParams{SessionID: res.SessionID, Cwd: multiDir(t)}, func(acp.SessionUpdate) {}); err != nil {
		t.Fatal(err)
	}
	var got []acp.SessionUpdate
	b2.SessionStarted(res.SessionID, func(u acp.SessionUpdate) { got = append(got, u) })
	if titles := titleUpdates(got); !reflect.DeepEqual(titles, []string{want}) {
		t.Fatalf("load must announce the stored title, got %q", titles)
	}
}

func TestACPBackend_Title_NoStoreNoTitle(t *testing.T) {
	b := multiBackend(t, multiSSE(t).URL)
	b.store, b.sess = nil, nil
	res, _ := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if got := titleUpdates(promptCollect(t, b, res.SessionID, "hello")); len(got) != 0 {
		t.Fatalf("--no-save has no transcript to derive from: %q", got)
	}
}

// TestACPBackend_WireOnlyUpdatesKeepRequestBytes is the item-4 byte test:
// the same two-turn conversation, with every new wire-only surface live
// (skills advertised, SessionStarted run, plan restore wired, titles
// announced) and without any of it, puts byte-identical bodies on the
// wire.
func TestACPBackend_WireOnlyUpdatesKeepRequestBytes(t *testing.T) {
	run := func(withSurfaces bool) []string {
		rec := newRecordingSSE(t)
		b := multiBackend(t, rec.srv.URL)
		if withSurfaces {
			b.skills = testSkills()
			b.restorePlan = func([]deepseek.Message) {}
		}
		res, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
		if err != nil {
			t.Fatal(err)
		}
		if withSurfaces {
			b.SessionStarted(res.SessionID, func(acp.SessionUpdate) {})
		}
		runPrompt(t, b, res.SessionID, "first question")
		runPrompt(t, b, res.SessionID, "second question")
		return rec.all()
	}
	plain, live := run(false), run(true)
	if len(plain) != 2 || !reflect.DeepEqual(plain, live) {
		t.Fatalf("request bytes moved:\nplain=%q\nlive =%q", plain, live)
	}
}
