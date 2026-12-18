package main

// Unit tests for the ACP ask lane's pure halves (acp_askuser.go): the
// form builder, the answer mapper, and — since card c_7bqiq5 — the
// session/request_permission fallback (popup shape + per-question answer
// collection). The transport round-trip is covered end to end in
// acp_askuser_e2e_test.go; here we pin the mapping decisions that would
// otherwise be invisible — which answer a given reply becomes, and what
// the emitted wire shape looks like.

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/askuser"
)

func singleChoiceQuestion() askuser.Question {
	return askuser.Question{
		Question: "Which scope?",
		Options: []askuser.Option{
			{ID: "user", Label: "user", Description: "private"},
			{ID: "project", Label: "project"},
		},
	}
}

func multiChoiceQuestion() askuser.Question {
	return askuser.Question{
		Question:    "Which features?",
		MultiSelect: true,
		Options: []askuser.Option{
			{ID: "a", Label: "Alpha"},
			{ID: "b", Label: "Beta"},
			{ID: "c", Label: "Gamma"},
		},
	}
}

// TestBuildElicitationParams_SingleChoice pins the single-select shape:
// one `string` property using oneOf (so the client renders labels, not
// ids) plus the free-text twin, and NO required list (the twin is an
// alternative, so requiring either would make the other unanswerable).
func TestBuildElicitationParams_SingleChoice(t *testing.T) {
	b := askuser.Batch{Questions: []askuser.Question{singleChoiceQuestion()}}
	p := buildElicitationParams("sess-1", 1, b)

	if p.SessionID != "sess-1" || p.Mode != acp.ElicitationModeForm {
		t.Fatalf("params = %+v, want session sess-1 / mode form", p)
	}
	if p.RequestedSchema.Type != "object" {
		t.Errorf("schema type = %q, want object", p.RequestedSchema.Type)
	}
	if len(p.RequestedSchema.Required) != 0 {
		t.Errorf("required = %v, want empty (free text is the alternative)", p.RequestedSchema.Required)
	}

	q1, ok := p.RequestedSchema.Properties["q1"]
	if !ok {
		t.Fatalf("missing q1; props = %v", keysOf(p.RequestedSchema.Properties))
	}
	if q1.Type != "string" {
		t.Errorf("q1.type = %q, want string", q1.Type)
	}
	if len(q1.OneOf) != 2 || q1.OneOf[0].Const != "user" || q1.OneOf[0].Title != "user" {
		t.Errorf("q1.oneOf = %+v, want the two options as consts", q1.OneOf)
	}
	if q1.OneOf[0].Description != "private" {
		t.Errorf("q1.oneOf[0].description = %q, want private (the option description)", q1.OneOf[0].Description)
	}
	if q1.Enum != nil {
		t.Errorf("q1.enum = %v, want nil (oneOf is the titled form)", q1.Enum)
	}

	other, ok := p.RequestedSchema.Properties["q1_other"]
	if !ok {
		t.Fatalf("missing q1_other; props = %v", keysOf(p.RequestedSchema.Properties))
	}
	if other.Type != "string" || other.Title == "" {
		t.Errorf("q1_other = %+v, want a titled string field", other)
	}
}

// TestBuildElicitationParams_MultiChoice pins the array shape: the TITLED
// items branch (`anyOf` of const/title options), bounded by
// minItems/maxItems, with NO field description. The untitled branch
// (`items:{type:"string",enum:…}`) must NOT come back — it is a mutually
// exclusive variant, and without per-item titles every row renders as a bare
// id (card c_w5afz4).
//
// The empty Description is an assertion with a job, not an absence: the
// original "ids alone are unreadable" concern is now carried by the per-item
// titles, and the field description must stay free so the question text owns
// that slot (a client that prefers `description` over `title` would otherwise
// render the folded label list as the question).
func TestBuildElicitationParams_MultiChoice(t *testing.T) {
	b := askuser.Batch{Questions: []askuser.Question{multiChoiceQuestion()}}
	p := buildElicitationParams("sess-1", 1, b)

	q1 := p.RequestedSchema.Properties["q1"]
	if q1.Type != "array" {
		t.Fatalf("q1.type = %q, want array", q1.Type)
	}
	if q1.OneOf != nil {
		t.Errorf("q1.oneOf = %v, want nil for a multi-select", q1.OneOf)
	}
	if q1.Items == nil {
		t.Fatalf("q1.items = nil, want the titled items")
	}
	if q1.Items.Type != "" || len(q1.Items.Enum) != 0 {
		t.Errorf("q1.items = %+v, want the titled branch only (no type, no enum)", q1.Items)
	}
	if len(q1.Items.AnyOf) != 3 {
		t.Fatalf("q1.items.anyOf = %+v, want one entry per option", q1.Items.AnyOf)
	}
	// (a) the question text keeps the card's question slot
	if q1.Description != "" {
		t.Errorf("q1.description = %q, want empty (the title carries the question; a description would displace it)", q1.Description)
	}
	// (b) the labels the description used to carry live on each row now
	for i, want := range []struct{ constID, title string }{{"a", "Alpha"}, {"b", "Beta"}, {"c", "Gamma"}} {
		got := q1.Items.AnyOf[i]
		if got.Const == "" || got.Title == "" {
			t.Errorf("anyOf[%d] = %+v, want non-empty const AND title (ids alone are unreadable)", i, got)
		}
		if got.Const != want.constID || got.Title != want.title {
			t.Errorf("anyOf[%d] = %+v, want {%s, %s}", i, got, want.constID, want.title)
		}
	}
	if q1.MinItems != 1 || q1.MaxItems != 3 {
		t.Errorf("bounds = %d..%d, want 1..3", q1.MinItems, q1.MaxItems)
	}
}

// TestBuildElicitationParams_MultiChoiceLabelFallback pins the label→ID
// fallback as load-bearing. EnumOption.Title is a REQUIRED non-empty string:
// on the wire a blank title is either rejected outright or silently degraded
// to the raw id by a client that reads `title ?? const`. An option with an
// empty Label must therefore still emit a non-empty Title equal to its ID.
func TestBuildElicitationParams_MultiChoiceLabelFallback(t *testing.T) {
	q := multiChoiceQuestion()
	q.Options[1] = askuser.Option{ID: "b"} // no label at all
	p := buildElicitationParams("sess-1", 1, askuser.Batch{Questions: []askuser.Question{q}})

	q1 := p.RequestedSchema.Properties["q1"]
	if q1.Items == nil || len(q1.Items.AnyOf) != 3 {
		t.Fatalf("q1.items = %+v, want three titled options", q1.Items)
	}
	for i, opt := range q1.Items.AnyOf {
		if opt.Title == "" {
			t.Fatalf("anyOf[%d] = %+v, want a non-empty title (blank degrades to a raw id)", i, opt)
		}
	}
	if got := q1.Items.AnyOf[1]; got.Title != got.Const || got.Title != "b" {
		t.Errorf("label-less anyOf[1] = %+v, want title == const == \"b\"", got)
	}
}

// TestBuildElicitationParams_MultiChoiceWire pins the emitted JSON, not just
// the Go struct: a multi-select field must carry `items.anyOf` (the client's
// TitledMultiSelectItems branch) and MUST NOT carry `items.type` / `items.enum`
// (that is the other, incompatible branch), while every option's const and
// title are non-empty — a blank title would render as an empty row.
func TestBuildElicitationParams_MultiChoiceWire(t *testing.T) {
	q := multiChoiceQuestion()
	q.Options = append(q.Options, askuser.Option{ID: "d"}) // label-less option: title falls back to the id
	b := askuser.Batch{Questions: []askuser.Question{q}}
	raw, err := json.Marshal(buildElicitationParams("s", 1, b))
	if err != nil {
		t.Fatal(err)
	}

	var wire struct {
		Schema struct {
			Properties map[string]struct {
				Type  string `json:"type"`
				Items struct {
					Type  *string  `json:"type"`
					Enum  []string `json:"enum"`
					AnyOf []struct {
						Const       string `json:"const"`
						Title       string `json:"title"`
						Description string `json:"description"`
					} `json:"anyOf"`
				} `json:"items"`
			} `json:"properties"`
		} `json:"requestedSchema"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("wire shape: %v (%s)", err, raw)
	}

	q1, ok := wire.Schema.Properties["q1"]
	if !ok {
		t.Fatalf("no q1 on the wire: %s", raw)
	}
	if q1.Type != "array" {
		t.Errorf("q1.type = %q, want array", q1.Type)
	}
	if q1.Items.Type != nil {
		t.Errorf("q1.items.type = %q, want it absent (the titled branch has no type)", *q1.Items.Type)
	}
	if len(q1.Items.Enum) != 0 {
		t.Errorf("q1.items.enum = %v, want absent (untitled branch is incompatible)", q1.Items.Enum)
	}
	if len(q1.Items.AnyOf) != 4 {
		t.Fatalf("q1.items.anyOf = %+v, want one entry per option", q1.Items.AnyOf)
	}
	for i, opt := range q1.Items.AnyOf {
		if opt.Const == "" || opt.Title == "" {
			t.Errorf("anyOf[%d] = %+v, want non-empty const AND title", i, opt)
		}
	}
	if last := q1.Items.AnyOf[3]; last.Title != last.Const {
		t.Errorf("label-less option title = %q, want the id %q", last.Title, last.Const)
	}
}

// TestBuildElicitationParams_Batch pins the batch → one-form mapping:
// every question gets its own q<i> pair, indices are 1-based, and the
// header (when present) is folded into the field title.
func TestBuildElicitationParams_Batch(t *testing.T) {
	q2 := singleChoiceQuestion()
	q2.Header = "Storage"
	b := askuser.Batch{Questions: []askuser.Question{singleChoiceQuestion(), q2}}
	p := buildElicitationParams("sess-1", 1, b)

	for _, k := range []string{"q1", "q1_other", "q2", "q2_other"} {
		if _, ok := p.RequestedSchema.Properties[k]; !ok {
			t.Errorf("missing %s; props = %v", k, keysOf(p.RequestedSchema.Properties))
		}
	}
	if len(p.RequestedSchema.Properties) != 4 {
		t.Errorf("props = %v, want exactly 4 (2 questions × 2 fields)", keysOf(p.RequestedSchema.Properties))
	}
	if title := p.RequestedSchema.Properties["q2"].Title; title != "Storage — Which scope?" {
		t.Errorf("q2 title = %q, want the header prefix", title)
	}
}

// TestAnswersFromElicitation maps every reply shape onto the
// per-question Answer contract. The rows that matter:
//   - select → ChosenIDs
//   - free text → FreeText
//   - both → both (the client can send them together)
//   - untouched field → Cancelled for THAT question only
//   - declined / cancelled / malformed → every question Cancelled
//   - an id outside the offered set → dropped, not invented
func TestAnswersFromElicitation(t *testing.T) {
	b := askuser.Batch{Questions: []askuser.Question{singleChoiceQuestion(), multiChoiceQuestion()}}

	cases := []struct {
		name string
		raw  string
		want []askuser.Answer
	}{
		{
			name: "select + multi-select",
			raw:  `{"action":"accept","content":{"q1":"project","q2":["a","c"]}}`,
			want: []askuser.Answer{
				{ChosenIDs: []string{"project"}},
				{ChosenIDs: []string{"a", "c"}},
			},
		},
		{
			name: "free text only",
			raw:  `{"action":"accept","content":{"q1_other":"  something else  "}}`,
			want: []askuser.Answer{
				{FreeText: "something else"},
				{Cancelled: true},
			},
		},
		{
			name: "free text wins over a simultaneous pick (TUI exclusivity)",
			raw:  `{"action":"accept","content":{"q1":"user","q1_other":"but also this","q2":["b"]}}`,
			want: []askuser.Answer{
				{FreeText: "but also this"},
				{ChosenIDs: []string{"b"}},
			},
		},
		{
			name: "untouched field cancels only itself",
			raw:  `{"action":"accept","content":{"q2":["a"]}}`,
			want: []askuser.Answer{
				{Cancelled: true},
				{ChosenIDs: []string{"a"}},
			},
		},
		{
			name: "unknown id is dropped (closed menu)",
			raw:  `{"action":"accept","content":{"q1":"nosuch","q2":["a","zzz"]}}`,
			want: []askuser.Answer{
				{Cancelled: true},
				{ChosenIDs: []string{"a"}},
			},
		},
		{
			name: "decline cancels everything",
			raw:  `{"action":"decline"}`,
			want: []askuser.Answer{{Cancelled: true}, {Cancelled: true}},
		},
		{
			name: "cancel cancels everything",
			raw:  `{"action":"cancel"}`,
			want: []askuser.Answer{{Cancelled: true}, {Cancelled: true}},
		},
		{
			name: "malformed body cancels everything",
			raw:  `garbage`,
			want: []askuser.Answer{{Cancelled: true}, {Cancelled: true}},
		},
	}

	for _, c := range cases {
		got := answersFromElicitation(b, acp.ParseElicitationResponse([]byte(c.raw)))
		if len(got) != len(c.want) {
			t.Fatalf("%s: len = %d, want %d", c.name, len(got), len(c.want))
		}
		for i := range c.want {
			if !sameAnswer(got[i], c.want[i]) {
				t.Errorf("%s: answer %d = %+v, want %+v", c.name, i, got[i], c.want[i])
			}
		}
	}
}

// TestAnswersFromElicitation_AlwaysFullLength pins the length contract
// the tool layer relies on (it indexes answers by question).
func TestAnswersFromElicitation_AlwaysFullLength(t *testing.T) {
	b := askuser.Batch{Questions: []askuser.Question{
		singleChoiceQuestion(), singleChoiceQuestion(), singleChoiceQuestion(),
	}}
	for _, raw := range []string{`{}`, `{"action":"decline"}`, `{"action":"accept","content":{"q2":"user"}}`} {
		got := answersFromElicitation(b, acp.ParseElicitationResponse([]byte(raw)))
		if len(got) != 3 {
			t.Fatalf("%s: len = %d, want 3", raw, len(got))
		}
	}
}

// TestAcpAskTimeoutFromEnv pins the env resolution (override / bogus /
// absent) — the bound that stops a client which ignores the request from
// hanging the turn.
func TestAcpAskTimeoutFromEnv(t *testing.T) {
	cases := []struct {
		val  string
		want time.Duration
	}{
		{"", acpAskTimeoutDefault},
		{"5", 5 * time.Second},
		{"  7  ", 7 * time.Second},
		{"bogus", acpAskTimeoutDefault},
		{"0", acpAskTimeoutDefault},
		{"-3", acpAskTimeoutDefault},
	}
	for _, c := range cases {
		got := acpAskTimeoutFromEnv(func(string) string { return c.val })
		if got != c.want {
			t.Errorf("acpAskTimeoutFromEnv(%q) = %v, want %v", c.val, got, c.want)
		}
	}
}

// TestACPAskUser_NoTurnCancels pins the "asked outside a turn" ending:
// the callback must return a full-length cancelled slice rather than
// block or panic — a tool can only be reached inside a turn, but a
// future caller might not be, and hanging is the worst answer.
func TestACPAskUser_NoTurnCancels(t *testing.T) {
	a := newACPAskUser(nil, time.Second)
	got := a.askBatch(askuser.Batch{Questions: []askuser.Question{singleChoiceQuestion(), multiChoiceQuestion()}})
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	for i, ans := range got {
		if !ans.Cancelled {
			t.Errorf("answer %d = %+v, want Cancelled (no active turn)", i, ans)
		}
	}
	// v1 path delegates to the batch form, so it cancels identically.
	if ans := a.ask(singleChoiceQuestion()); !ans.Cancelled {
		t.Errorf("v1 ask = %+v, want Cancelled", ans)
	}
}

// TestACPAskUser_CancelledCtxCancels pins the ctx ending: a turn that is
// already cancelled must not send a request at all.
func TestACPAskUser_CancelledCtxCancels(t *testing.T) {
	a := newACPAskUser(nil, time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled: the turn died before asking
	defer cancel()
	a.beginTurn(ctx, "sess-1")
	defer a.endTurn()

	got := a.askBatch(askuser.Batch{Questions: []askuser.Question{singleChoiceQuestion()}})
	if len(got) != 1 || !got[0].Cancelled {
		t.Fatalf("answers = %+v, want one Cancelled", got)
	}
}

// TestElicitationParams_MarshalRoundTrip guards the schema against a
// field rename: what we build must decode back into the same shape the
// SDK validates (mode/message/requestedSchema with object type).
func TestElicitationParams_MarshalRoundTrip(t *testing.T) {
	b := askuser.Batch{Questions: []askuser.Question{singleChoiceQuestion(), multiChoiceQuestion()}}
	raw, err := json.Marshal(buildElicitationParams("s", 1, b))
	if err != nil {
		t.Fatal(err)
	}
	var back acp.CreateElicitationParams
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("round trip: %v", err)
	}
	if back.Mode != acp.ElicitationModeForm || back.RequestedSchema.Type != "object" {
		t.Fatalf("round trip lost shape: %+v", back)
	}
	if len(back.RequestedSchema.Properties) != 4 {
		t.Fatalf("round trip props = %v, want 4", keysOf(back.RequestedSchema.Properties))
	}
	if got := back.RequestedSchema.Properties["q2"].Items; got == nil || len(got.AnyOf) != 3 {
		t.Fatalf("round trip q2 items = %+v, want 3 titled options", got)
	}
}

// --- request_permission fallback (card c_7bqiq5) -------------------

// TestBuildAskPermissionParams pins the popup shape the fallback sends.
// The rows that carry real weight:
//   - every question option is allow_once, so a client's "chooser"
//     detection (repeated allow kinds) fires and auto-accept stays off;
//   - a trailing reject_once is the Skip row;
//   - the question text is in BOTH title and content (title is all some
//     overlays draw; content is what detail-capable clients show).
func TestBuildAskPermissionParams(t *testing.T) {
	q := singleChoiceQuestion()
	q.Header = "Scope"
	p := buildAskPermissionParams("sess-1", 0, q)

	if p.SessionID != "sess-1" {
		t.Errorf("sessionId = %q, want sess-1", p.SessionID)
	}
	if p.ToolCall.Kind != "other" {
		t.Errorf("toolCall.kind = %q, want other (a question is not execute/edit)", p.ToolCall.Kind)
	}
	if p.ToolCall.ToolCallID == "" {
		t.Error("toolCallId is required by the schema")
	}
	if want := "Scope — Which scope?"; p.ToolCall.Title != want {
		t.Errorf("title = %q, want %q", p.ToolCall.Title, want)
	}
	if len(p.ToolCall.Content) == 0 {
		t.Fatal("content is missing; detail-capable clients would show an empty prompt")
	}

	// Options: one per question row (all allow_once) + Skip (reject_once).
	if len(p.Options) != 3 {
		t.Fatalf("options = %+v, want 2 rows + Skip", p.Options)
	}
	if p.Options[0].OptionID != "user" || p.Options[0].Kind != acp.OptionAllowOnce {
		t.Errorf("option 0 = %+v, want user/allow_once", p.Options[0])
	}
	if p.Options[0].Name != "user — private" {
		t.Errorf("option 0 name = %q, want the label with its description folded in", p.Options[0].Name)
	}
	if p.Options[1].OptionID != "project" || p.Options[1].Kind != acp.OptionAllowOnce {
		t.Errorf("option 1 = %+v, want project/allow_once", p.Options[1])
	}
	last := p.Options[2]
	if last.OptionID != askSkipOptionID || last.Kind != acp.OptionRejectOnce {
		t.Errorf("last option = %+v, want the Skip row as reject_once", last)
	}

	// The chooser signal Paseo keys on: ≥2 allow options of the same kind.
	allows := 0
	for _, o := range p.Options {
		if o.Kind == acp.OptionAllowOnce {
			allows++
		}
	}
	if allows < 2 {
		t.Errorf("allow_once count = %d, want ≥2 so a client reads this as a question, not an approval", allows)
	}

	// Ids must be unique per question in a batch.
	if a, b := buildAskPermissionParams("s", 0, q).ToolCall.ToolCallID, buildAskPermissionParams("s", 1, q).ToolCall.ToolCallID; a == b {
		t.Errorf("toolCallId repeats across a batch (%q); the schema wants distinct ids", a)
	}
}

// askFallbackHarness drives acpAskUser's request_permission path against a
// scripted client over pipes — the same posture as acpApprovalHarness.
type askFallbackHarness struct {
	srv *acp.Server
	enc *json.Encoder
	dec *json.Decoder
	ask *acpAskUser
}

func newAskFallbackHarness(t *testing.T, timeout time.Duration) *askFallbackHarness {
	t.Helper()
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	srv := acp.NewServer(c2sR, s2cW, nopBackend{})
	ctx, cancel := context.WithCancel(context.Background())
	go srv.Serve(ctx)
	t.Cleanup(func() { cancel(); c2sW.Close(); s2cW.Close() })

	ask := newACPAskUser(srv, timeout)
	ask.arm(false) // no elicitation.form → fallback
	ask.beginTurn(ctx, "sess-1")
	t.Cleanup(ask.endTurn)

	return &askFallbackHarness{srv: srv, enc: json.NewEncoder(c2sW), dec: json.NewDecoder(s2cR), ask: ask}
}

// answerSequence runs askBatch in the background and answers each popup
// with the given option ids in order. Returns the answers.
func (h *askFallbackHarness) answerSequence(t *testing.T, b askuser.Batch, ids ...string) []askuser.Answer {
	t.Helper()
	type result struct{ ans []askuser.Answer }
	done := make(chan result, 1)
	go func() { done <- result{h.ask.askBatch(b)} }()

	for _, id := range ids {
		var frame struct {
			Method string          `json:"method"`
			ID     json.RawMessage `json:"id"`
			Params struct {
				Options []struct {
					OptionID string `json:"optionId"`
					Kind     string `json:"kind"`
				} `json:"options"`
			} `json:"params"`
		}
		if err := h.dec.Decode(&frame); err != nil {
			t.Fatalf("read agent→client frame: %v", err)
		}
		if frame.Method != acp.MethodRequestPermission {
			t.Fatalf("method = %q, want %s", frame.Method, acp.MethodRequestPermission)
		}
		// The id we were told to answer must be one we actually offered.
		offered := false
		for _, o := range frame.Params.Options {
			if o.OptionID == id {
				offered = true
			}
		}
		if !offered {
			t.Fatalf("answer %q was not among the offered options", id)
		}
		if err := h.enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      json.RawMessage(frame.ID),
			"result": map[string]any{
				"outcome": map[string]any{"outcome": "selected", "optionId": id},
			},
		}); err != nil {
			t.Fatalf("write answer: %v", err)
		}
	}
	select {
	case r := <-done:
		return r.ans
	case <-time.After(10 * time.Second):
		t.Fatal("askBatch did not return")
		return nil
	}
}

// TestACPAskUser_FallbackSingleChoice: one question, one popup, the picked
// row arrives as ChosenIDs. This is the whole point of the fallback — the
// model gets a real answer on a client that has no elicitation handler.
func TestACPAskUser_FallbackSingleChoice(t *testing.T) {
	h := newAskFallbackHarness(t, 5*time.Second)
	got := h.answerSequence(t,
		askuser.Batch{Questions: []askuser.Question{singleChoiceQuestion()}},
		"project")

	if len(got) != 1 || !sameAnswer(got[0], askuser.Answer{ChosenIDs: []string{"project"}}) {
		t.Fatalf("answers = %+v, want one ChosenIDs=[project]", got)
	}
}

// TestACPAskUser_FallbackSkipKeepsAsking: Skip on question 1 cancels only
// question 1 — the batch still pops for question 2, because the channel is
// alive and the questions are independent.
func TestACPAskUser_FallbackSkipKeepsAsking(t *testing.T) {
	h := newAskFallbackHarness(t, 5*time.Second)
	got := h.answerSequence(t,
		askuser.Batch{Questions: []askuser.Question{singleChoiceQuestion(), singleChoiceQuestion()}},
		askSkipOptionID, "user")

	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if !got[0].Cancelled {
		t.Errorf("answer 0 = %+v, want Cancelled (skipped)", got[0])
	}
	if !sameAnswer(got[1], askuser.Answer{ChosenIDs: []string{"user"}}) {
		t.Errorf("answer 1 = %+v, want ChosenIDs=[user] (skip must not abandon the batch)", got[1])
	}
}

// TestACPAskUser_FallbackMultiSelectCancelled pins the deliberate gap: a
// multi-select question is NOT carried over request_permission (the
// per-row fan-out zcode uses would look like a plain approval pair to an
// auto-accepting host). It answers cancelled without ever sending a frame
// — the assertion is that no prompt reaches the client at all.
func TestACPAskUser_FallbackMultiSelectCancelled(t *testing.T) {
	h := newAskFallbackHarness(t, 2*time.Second)

	done := make(chan []askuser.Answer, 1)
	go func() {
		done <- h.ask.askBatch(askuser.Batch{Questions: []askuser.Question{multiChoiceQuestion()}})
	}()
	select {
	case got := <-done:
		if len(got) != 1 || !got[0].Cancelled {
			t.Fatalf("answers = %+v, want one Cancelled", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("askBatch hung on a multi-select instead of cancelling")
	}
}

// TestACPAskUser_FallbackCancelledOutcomeStops: a protocol-level cancelled
// outcome ends the batch (no channel left) — questions after it stay
// cancelled and no further prompt is sent.
func TestACPAskUser_FallbackCancelledOutcomeStops(t *testing.T) {
	h := newAskFallbackHarness(t, 5*time.Second)

	type result struct{ ans []askuser.Answer }
	done := make(chan result, 1)
	go func() {
		done <- result{h.ask.askBatch(askuser.Batch{Questions: []askuser.Question{singleChoiceQuestion(), singleChoiceQuestion()}})}
	}()

	var frame struct {
		ID json.RawMessage `json:"id"`
	}
	if err := h.dec.Decode(&frame); err != nil {
		t.Fatalf("read frame: %v", err)
	}
	if err := h.enc.Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage(frame.ID),
		"result":  map[string]any{"outcome": map[string]any{"outcome": "cancelled"}},
	}); err != nil {
		t.Fatalf("write cancel: %v", err)
	}

	select {
	case r := <-done:
		if len(r.ans) != 2 {
			t.Fatalf("len = %d, want 2 (contract: one answer per question)", len(r.ans))
		}
		for i, a := range r.ans {
			if !a.Cancelled {
				t.Errorf("answer %d = %+v, want Cancelled", i, a)
			}
		}
	case <-time.After(10 * time.Second):
		t.Fatal("askBatch hung after a cancelled outcome")
	}
}

// TestACPAskUser_FallbackUnknownEchoCancels: an optionId we never offered
// is a client bug, not a new answer — that question stays cancelled.
func TestACPAskUser_FallbackUnknownEchoCancels(t *testing.T) {
	h := newAskFallbackHarness(t, 5*time.Second)

	type result struct{ ans []askuser.Answer }
	done := make(chan result, 1)
	go func() {
		done <- result{h.ask.askBatch(askuser.Batch{Questions: []askuser.Question{singleChoiceQuestion()}})}
	}()

	var frame struct {
		ID json.RawMessage `json:"id"`
	}
	if err := h.dec.Decode(&frame); err != nil {
		t.Fatalf("read frame: %v", err)
	}
	if err := h.enc.Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage(frame.ID),
		"result": map[string]any{
			"outcome": map[string]any{"outcome": "selected", "optionId": "nosuch"},
		},
	}); err != nil {
		t.Fatalf("write answer: %v", err)
	}

	select {
	case r := <-done:
		if len(r.ans) != 1 || !r.ans[0].Cancelled {
			t.Fatalf("answers = %+v, want one Cancelled", r.ans)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("askBatch hung on an unknown echo")
	}
}

// --- helpers -------------------------------------------------------

func sameAnswer(a, b askuser.Answer) bool {
	if a.Cancelled != b.Cancelled || a.FreeText != b.FreeText {
		return false
	}
	if len(a.ChosenIDs) != len(b.ChosenIDs) {
		return false
	}
	for i := range a.ChosenIDs {
		if a.ChosenIDs[i] != b.ChosenIDs[i] {
			return false
		}
	}
	return true
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
