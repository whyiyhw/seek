package tui

import (
	"os"
	"testing"

	"github.com/whyiyhw/seek/internal/cache"
	"github.com/whyiyhw/seek/internal/session"
)

// persistSessionTestFixture wires a real session.Store rooted at a
// tempdir + the supplied AgentClient/Tracker, so each test exercises
// the actual code path (no Store mocking) while staying hermetic.
func persistSessionTestFixture(t *testing.T) *session.Store {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("SEEK_SESSIONS_DIR", dir)
	store, err := session.NewStore()
	if err != nil {
		t.Fatalf("session.NewStore: %v", err)
	}
	return store
}

func TestPersistSession_NilTrackerDoesNotPanic(t *testing.T) {
	store := persistSessionTestFixture(t)
	fa := newFakeAgent()

	m := testModel().WithAgent(fa).WithStore(store).WithCustomState(func(m *Model) {
		m.opts.Session = session.New("deepseek-v4-flash", t.TempDir(), "", false, false)
		m.opts.Tracker = nil // the bug: previously panicked here
	}).BuildPtr()

	// Must not panic. The Usage field stays at its zero value when
	// Tracker is nil — saved sessions just don't carry usage stats,
	// which matches the --no-save / ephemeral-run posture.
	m.persistSession()

	// And the session WAS written despite the nil tracker — counters
	// + messages still get persisted.
	loaded, err := store.Load(m.opts.Session.ID)
	if err != nil {
		t.Fatalf("Load after persistSession: %v", err)
	}
	if loaded.ID != m.opts.Session.ID {
		t.Errorf("loaded session ID = %q, want %q", loaded.ID, m.opts.Session.ID)
	}
}

func TestPersistSession_GuardsNilDependencies(t *testing.T) {
	// Sub-tests can't t.Parallel here because each one calls t.Setenv,
	// which Go's testing package forbids in parallel tests. Cheap
	// enough to run serially.
	cases := []struct {
		name  string
		patch func(*Model)
	}{
		{"nil Session", func(m *Model) { m.opts.Session = nil }},
		{"nil Store", func(m *Model) { m.opts.Store = nil }},
		{"nil Agent", func(m *Model) { m.opts.Agent = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Construct a fully-wired model, then null out the field
			// the test names. Mirrors the bug profile: it's the
			// missing-field case that has to be the safe one.
			dir := t.TempDir()
			t.Setenv("SEEK_SESSIONS_DIR", dir)
			store, err := session.NewStore()
			if err != nil {
				t.Fatalf("session.NewStore: %v", err)
			}
			m := testModel().
				WithAgent(newFakeAgent()).
				WithStore(store).
				WithCustomState(func(m *Model) {
					m.opts.Session = session.New("deepseek-v4-flash", t.TempDir(), "", false, false)
					m.opts.Tracker = cache.New()
					tc.patch(m)
				}).BuildPtr()

			// Must not panic.
			m.persistSession()
		})
	}
}

func TestPersistSession_HappyPathRoundtrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SEEK_SESSIONS_DIR", dir)
	store, err := session.NewStore()
	if err != nil {
		t.Fatalf("session.NewStore: %v", err)
	}

	fa := newFakeAgent()
	sess := session.New("deepseek-v4-flash", t.TempDir(), "", false, false)

	m := testModel().WithAgent(fa).WithStore(store).WithCustomState(func(m *Model) {
		m.opts.Session = sess
		m.turns = 7
		m.toolCalls = 12
	}).BuildPtr()

	m.persistSession()
	// File presence check: Save writes <id>.jsonl atomically; if it
	// didn't, the round-trip below would already fail, but a direct
	// stat call gives a clearer failure message.
	if _, err := os.Stat(dir + "/" + sess.ID + ".jsonl"); err != nil {
		t.Fatalf("session file not on disk after persistSession: %v", err)
	}

	loaded, err := store.Load(sess.ID)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Turns != 7 || loaded.ToolCalls != 12 {
		t.Errorf("counters did not round-trip: turns=%d toolCalls=%d, want 7/12",
			loaded.Turns, loaded.ToolCalls)
	}
}

func TestPersistSession_PlanRoundtrips(t *testing.T) {
	store := persistSessionTestFixture(t)
	sess := session.New("deepseek-v4-flash", t.TempDir(), "", false, false)

	m := testModel().WithAgent(newFakeAgent()).WithStore(store).WithCustomState(func(m *Model) {
		m.opts.Session = sess
		// /plan entered mid-session — the header started at false.
		m.opts.Plan = true
	}).BuildPtr()

	m.persistSession()

	loaded, err := store.Load(sess.ID)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !loaded.Plan {
		t.Errorf("loaded.Plan = false after persistSession with opts.Plan=true — the toggle never reached the header")
	}
	if loaded.Plan != m.opts.Session.Plan {
		t.Errorf("on-disk Plan (%v) != in-memory Session.Plan (%v)", loaded.Plan, m.opts.Session.Plan)
	}
}

// TestPersistSession_PlanOffClearsOnReload is the other direction: toggling
// /plan off must clear the header bit, otherwise a resumed session would
// silently re-enter plan-analyze (read-only) against the user's last state.
func TestPersistSession_PlanOffClearsOnReload(t *testing.T) {
	store := persistSessionTestFixture(t)
	sess := session.New("deepseek-v4-flash", t.TempDir(), "", false, true) // started in plan

	m := testModel().WithAgent(newFakeAgent()).WithStore(store).WithCustomState(func(m *Model) {
		m.opts.Session = sess
		m.opts.Plan = false // /plan toggled off mid-session
	}).BuildPtr()

	m.persistSession()

	loaded, err := store.Load(sess.ID)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Plan {
		t.Errorf("loaded.Plan = true after /plan-off; resume would re-enter plan mode")
	}
	if m.opts.Session.Plan != false {
		t.Errorf("in-memory Session.Plan = %v, want false", m.opts.Session.Plan)
	}
}
