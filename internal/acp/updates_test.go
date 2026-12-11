package acp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// TestUpdates_WireShapes pins the three wire-only variants against the
// @agentclientprotocol/sdk schema field names: plan{entries[{content,
// priority,status}]}, available_commands_update{availableCommands[{name,
// description,input{hint}}]}, session_info_update{title}. Required arrays
// are [] — never null — when empty.
func TestUpdates_WireShapes(t *testing.T) {
	cases := []struct {
		name string
		v    any
		want string
	}{
		{"plan", NewPlanUpdate([]PlanEntry{{Content: "a", Priority: "medium", Status: PlanInProgress}}),
			`{"sessionUpdate":"plan","entries":[{"content":"a","priority":"medium","status":"in_progress"}]}`},
		{"plan cleared", NewPlanUpdate(nil), `{"sessionUpdate":"plan","entries":[]}`},
		{"commands", NewAvailableCommandsUpdate([]AvailableCommand{{Name: "x", Description: "d", Input: &AvailableCommandInput{Hint: "h"}}}),
			`{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"x","description":"d","input":{"hint":"h"}}]}`},
		{"commands none", NewAvailableCommandsUpdate(nil), `{"sessionUpdate":"available_commands_update","availableCommands":[]}`},
		{"commands no input", NewAvailableCommandsUpdate([]AvailableCommand{{Name: "x", Description: "d"}}),
			`{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"x","description":"d"}]}`},
		{"title", NewSessionInfoUpdate("t"), `{"sessionUpdate":"session_info_update","title":"t"}`},
	}
	for _, c := range cases {
		b, err := json.Marshal(c.v)
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, b, c.want)
		}
	}
}

// TestConfigOption_OptionalFieldsOmitted: the new description / _meta
// fields are omitempty, so a model select that sets neither keeps the
// exact pre-c_zbxkgu bytes.
func TestConfigOption_OptionalFieldsOmitted(t *testing.T) {
	b, _ := json.Marshal(ConfigOption{ID: "model", Name: "Model", Category: "model", Type: "select", CurrentValue: "a",
		Options: []ConfigSelectOption{{Value: "a", Name: "A"}}})
	want := `{"id":"model","name":"Model","category":"model","type":"select","currentValue":"a","options":[{"value":"a","name":"A"}]}`
	if string(b) != want {
		t.Fatalf("got %s\nwant %s", b, want)
	}
	b, _ = json.Marshal(ConfigSelectOption{Value: "g", Name: "G", Meta: map[string]any{"supportsReasoningEffort": false}})
	if string(b) != `{"value":"g","name":"G","_meta":{"supportsReasoningEffort":false}}` {
		t.Fatalf("meta row = %s", b)
	}
}

// starterBackend records SessionStarted calls and emits one update each.
type starterBackend struct {
	fakeBackend
	started chan string
}

func (s starterBackend) SessionStarted(id string, send func(SessionUpdate)) {
	s.started <- id
	send(SessionUpdate{SessionID: id, Update: NewAvailableCommandsUpdate(nil)})
}

// TestServer_SessionStarter_AfterResponse: the hook runs only after a
// SUCCESSFUL session/new or session/load, and its notifications land
// strictly AFTER the response frame that introduced the session id.
func TestServer_SessionStarter_AfterResponse(t *testing.T) {
	b := starterBackend{started: make(chan string, 4)}
	enc, dec := startServer(t, b)

	send(t, enc, 1, "session/new", NewSessionParams{Cwd: "/p"})
	if m := readMsg(t, dec); string(m["id"]) != "1" {
		t.Fatalf("first frame must be the session/new response, got %v", m)
	}
	m := readMsg(t, dec)
	if !strings.Contains(string(m["params"]), `"available_commands_update"`) || !strings.Contains(string(m["params"]), `"sessionId":"sess-1"`) {
		t.Fatalf("second frame must be the hook's update for sess-1, got %v", m)
	}

	send(t, enc, 2, "session/load", LoadSessionParams{SessionID: "old", Cwd: "/p"})
	if m := readMsg(t, dec); string(m["id"]) != "2" {
		t.Fatalf("load: response first, got %v", m)
	}
	if m := readMsg(t, dec); !strings.Contains(string(m["params"]), `"sessionId":"old"`) {
		t.Fatalf("load: hook update must carry the loaded id, got %v", m)
	}
	if got := []string{<-b.started, <-b.started}; got[0] != "sess-1" || got[1] != "old" {
		t.Fatalf("hook calls = %v", got)
	}
}

// TestServer_SessionStarter_NotOnFailure: a failed new/load never calls
// the hook (no notification for a session the client was refused).
func TestServer_SessionStarter_NotOnFailure(t *testing.T) {
	b := starterBackend{started: make(chan string, 4)}
	b.newSession = func(NewSessionParams) (NewSessionResult, error) { return NewSessionResult{}, errString("nope") }
	b.load = func(LoadSessionParams, func(SessionUpdate)) (LoadSessionResult, error) {
		return LoadSessionResult{}, errString("nope")
	}
	enc, dec := startServer(t, b)
	// Pipes are synchronous: read each reply before the next request.
	send(t, enc, 1, "session/new", NewSessionParams{})
	if m := readMsg(t, dec); m["error"] == nil {
		t.Fatalf("want an error frame, got %v", m)
	}
	send(t, enc, 2, "session/load", LoadSessionParams{SessionID: "x"})
	if m := readMsg(t, dec); m["error"] == nil {
		t.Fatalf("want an error frame, got %v", m)
	}
	// A third request proves the read loop moved on with no hook frame
	// queued in between.
	send(t, enc, 3, "session/list", ListSessionsParams{})
	if m := readMsg(t, dec); string(m["id"]) != "3" {
		t.Fatalf("unexpected frame after failures: %v", m)
	}
	if len(b.started) != 0 {
		t.Fatalf("hook called %d time(s) on failure", len(b.started))
	}
}

type errString string

func (e errString) Error() string { return string(e) }

// TestServer_SetConfigOption_EffortRejectedMidTurn: the between-turns rule
// covers every config id, not just the model — an effort flip mid-turn
// would race the turn's request building.
func TestServer_SetConfigOption_EffortRejectedMidTurn(t *testing.T) {
	started := make(chan struct{})
	b := fakeBackend{
		prompt: func(ctx context.Context, p PromptParams, send func(SessionUpdate)) (PromptResult, error) {
			close(started)
			<-ctx.Done()
			return PromptResult{}, ctx.Err()
		},
		setConfig: func(p SetConfigOptionParams) (SetConfigOptionResult, error) {
			t.Error("SetConfigOption reached the backend mid-turn")
			return SetConfigOptionResult{}, nil
		},
	}
	enc, dec := startServer(t, b)
	send(t, enc, 1, "session/prompt", PromptParams{SessionID: "s"})
	<-started
	send(t, enc, 2, "session/set_config_option", SetConfigOptionParams{SessionID: "s", ConfigID: "effort", Value: "high"})
	var e rpcError
	if err := json.Unmarshal(readMsg(t, dec)["error"], &e); err != nil || e.Code != -32000 || !strings.Contains(e.Message, "between turns") {
		t.Fatalf("want -32000 between-turns rejection, got %+v (%v)", e, err)
	}
	send(t, enc, -1, "session/cancel", map[string]string{"sessionId": "s"})
	readMsg(t, dec)
}
