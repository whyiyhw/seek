// Model-retirement migration: a 410 ModelDeprecated used to kill the whole
// turn.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/whyiyhw/seek/pkg/llm"
	"github.com/whyiyhw/seek/pkg/llm/provider/openai"
)

type retiredThenLive struct {
	mu      sync.Mutex
	models  []string
	retired string
}

func (s *retiredThenLive) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model string `json:"model"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	s.mu.Lock()
	s.models = append(s.models, body.Model)
	first := len(s.models) == 1
	s.mu.Unlock()

	if first && body.Model == s.retired {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusGone)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"ModelDeprecated",` +
			`"message":"Model ` + s.retired + ` has been deprecated. Use longcat-2.5 instead."},` +
			`"metadata":{"model":"` + s.retired + `","replacement":"longcat-2.5"}}`))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"recovered\"},\"finish_reason\":null}]}\n\n"))
	_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"))
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
}

func (s *retiredThenLive) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.models...)
}

// migrationDrain aggregates the stream shapes this file asserts on —
// drainAgent (agent_test.go) predates ModelMigrated and folds only the
// pre-existing event types, so this case gets its own collector.
type migrationDrain struct {
	events   []string
	errors   []error
	text     strings.Builder
	migrated []ModelMigrated
}

func drainMigration(stream <-chan Event) migrationDrain {
	var r migrationDrain
	for ev := range stream {
		switch e := ev.(type) {
		case MessageDelta:
			if !e.Reasoning {
				r.text.WriteString(e.Delta)
			}
			r.events = append(r.events, "MessageDelta")
		case ModelMigrated:
			r.migrated = append(r.migrated, e)
			r.events = append(r.events, "ModelMigrated")
		case ErrorEvent:
			r.errors = append(r.errors, e.Err)
			r.events = append(r.events, "ErrorEvent")
		default:
			r.events = append(r.events, "other")
		}
	}
	return r
}

func TestPrompt_ModelRetired_MigratesAndReissues(t *testing.T) {
	srv := &retiredThenLive{retired: "longcat-2.5-free"}
	ts := httptest.NewServer(srv)
	defer ts.Close()

	a, err := New(Config{
		Provider: openai.NewCompatible("k", ts.URL),
		Model:    "longcat-2.5-free",
	})
	if err != nil {
		t.Fatal(err)
	}
	res := drainMigration(a.Prompt(context.Background(), "hello"))

	if len(res.errors) != 0 {
		t.Fatalf("a retired model must be migrated, not surfaced as an error: %v", res.errors)
	}
	if got := a.Model(); got != "longcat-2.5" {
		t.Errorf("agent model after migration = %q, want longcat-2.5", got)
	}
	seen := srv.seen()
	if len(seen) != 2 || seen[0] != "longcat-2.5-free" || seen[1] != "longcat-2.5" {
		t.Fatalf("requests = %v, want the retired id then the vendor's replacement", seen)
	}
	if len(res.migrated) != 1 {
		t.Fatalf("migration events = %d, want exactly 1 (%v)", len(res.migrated), res.events)
	}
	if m := res.migrated[0]; m.From != "longcat-2.5-free" || m.To != "longcat-2.5" {
		t.Errorf("migration event = %+v, want longcat-2.5-free → longcat-2.5", m)
	}
	if !strings.Contains(res.migrated[0].Reason, "deprecated") {
		t.Errorf("migration reason = %q, want the provider's own wording", res.migrated[0].Reason)
	}
	// The turn itself completed normally on the replacement.
	if got := res.text.String(); got != "recovered" {
		t.Errorf("text = %q, want the replacement model's answer", got)
	}
}

// TestPrompt_ModelRetired_NoReplacementIsAnError: a 410 that does not
// name a replacement must NOT be guessed at. The user gets the typed
// error (one readable line, no raw JSON) and the model is left alone.
func TestPrompt_ModelRetired_NoReplacementIsAnError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
		_, _ = w.Write([]byte(`{"error":{"type":"ModelDeprecated","message":"gone, no successor named"}}`))
	}))
	defer ts.Close()

	a, err := New(Config{Provider: openai.NewCompatible("k", ts.URL), Model: "longcat-2.0"})
	if err != nil {
		t.Fatal(err)
	}
	res := drainMigration(a.Prompt(context.Background(), "hello"))

	if len(res.errors) != 1 {
		t.Fatalf("errors = %v, want exactly the typed retirement error", res.errors)
	}
	msg := res.errors[0].Error()
	if !strings.Contains(msg, "retired") || strings.Contains(msg, "metadata") {
		t.Errorf("error text = %q, want one readable sentence, no raw envelope", msg)
	}
	var dep *llm.ModelDeprecatedError
	if !errors.As(res.errors[0], &dep) {
		t.Fatalf("error is %T, want *llm.ModelDeprecatedError", res.errors[0])
	}
	if dep.Model != "longcat-2.0" {
		t.Errorf("deprecated error names %q, want the id the provider reported", dep.Model)
	}
	if got := a.Model(); got != "longcat-2.0" {
		t.Errorf("model = %q, want it unchanged when no replacement was named", got)
	}
	if len(res.migrated) != 0 {
		t.Errorf("migrations = %+v, want none without a named replacement", res.migrated)
	}
}

func TestPrompt_ModelRetired_BoundedToOneMigration(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		w.WriteHeader(http.StatusGone)
		next := "longcat-2.5"
		if n > 1 {
			next = "longcat-3.0" // a moving target: must not be followed twice
		}
		_, _ = w.Write([]byte(`{"error":{"type":"ModelDeprecated","message":"gone"},` +
			`"metadata":{"model":"x","replacement":"` + next + `"}}`))
	}))
	defer ts.Close()

	a, err := New(Config{Provider: openai.NewCompatible("k", ts.URL), Model: "longcat-2.0"})
	if err != nil {
		t.Fatal(err)
	}
	res := drainMigration(a.Prompt(context.Background(), "hello"))

	mu.Lock()
	got := calls
	mu.Unlock()
	if got != 2 {
		t.Fatalf("provider calls = %d, want 2 (one migration, then surface)", got)
	}
	if len(res.errors) != 1 {
		t.Fatalf("errors = %v, want the second retirement surfaced", res.errors)
	}
	if model := a.Model(); model != "longcat-2.5" {
		t.Errorf("model = %q, want the ONE migration applied (longcat-2.5)", model)
	}
}
