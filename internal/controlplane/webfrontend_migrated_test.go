package controlplane

// Model retirement on the web plane (card: HTTP 410 ModelDeprecated).
//
// The run's model is an agent_start value the plane caches for pricing
// (turn_end's $ and the ContextMeter's lane/ctx_limit). A mid-run
// migration makes that value stale — every later turn would be priced as
// the retired id. SendStream re-points it on `model_migrated` and
// broadcasts a notice frame.

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestWeb_ModelMigratedRepointsRun(t *testing.T) {
	fe, _, tok := newTestWeb(t)
	srv := httptest.NewServer(fe.handler())
	t.Cleanup(srv.Close)
	tap, resp := openSSEFrames(t, srv, tok)
	defer resp.Body.Close()
	conv := webConvID()

	// The run starts on the retired id.
	fe.SendStream(nil, conv, RunEvent{Type: "agent_start", Model: "longcat-2.5-free"})
	// ...and the gateway retires it mid-run.
	fe.SendStream(nil, conv, RunEvent{
		Type: "model_migrated", Model: "longcat-2.5",
		FromModel: "longcat-2.5-free", Reason: "deprecated",
	})
	fr := wantFrame(t, tap, "model_migrated", `"from":"longcat-2.5-free"`,
		`"to":"longcat-2.5"`, `"reason":"deprecated"`)
	var notice struct{ Run, From, To string }
	if err := json.Unmarshal([]byte(fr.data), &notice); err != nil || notice.Run == "" {
		t.Fatalf("notice frame lacks a run id: %s (%v)", fr.data, err)
	}

	// The next usage row prices the NEW model: run.model was re-pointed,
	// and the meter's lane/ctx_limit are resolved from it. Assert on the
	// model field the frame carries (the pricing key), not on a $ figure —
	// the point is WHICH id the plane believes it is running.
	fe.SendStream(nil, conv, RunEvent{Type: "turn_end", PromptTokens: 10, CompletionTokens: 2})
	ufr := wantFrame(t, tap, "usage", `"model":"longcat-2.5"`)
	if len(ufr.data) == 0 {
		t.Fatal("empty usage frame")
	}
}

// TestWeb_ModelMigratedEmptyModelIgnored: a frame without a `to` is not
// allowed to blank the run's pricing key (the pre-migration value is the
// only honest one left).
func TestWeb_ModelMigratedEmptyModelIgnored(t *testing.T) {
	fe, _, tok := newTestWeb(t)
	srv := httptest.NewServer(fe.handler())
	t.Cleanup(srv.Close)
	tap, resp := openSSEFrames(t, srv, tok)
	defer resp.Body.Close()
	conv := webConvID()

	fe.SendStream(nil, conv, RunEvent{Type: "agent_start", Model: "deepseek-v4.1-flash"})
	fe.SendStream(nil, conv, RunEvent{Type: "model_migrated", FromModel: "x"})
	wantFrame(t, tap, "model_migrated")
	fe.SendStream(nil, conv, RunEvent{Type: "turn_end", PromptTokens: 1})
	wantFrame(t, tap, "usage", `"model":"deepseek-v4.1-flash"`)
}
