package compact

import (
	"os"
	"testing"

	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// fakeHistory is the minimal History: a slice plus an order log, so the
// tests can assert WHEN the reset happened relative to the saves.
type fakeHistory struct {
	msgs   []deepseek.Message
	resets []string
}

func (f *fakeHistory) Messages() []deepseek.Message {
	return append([]deepseek.Message(nil), f.msgs...)
}
func (f *fakeHistory) Reset(h []deepseek.Message) {
	f.resets = append(f.resets, h[0].Content)
	f.msgs = append([]deepseek.Message(nil), h...)
}

// blockStore makes every Store.Save fail for the same reason on all three
// CI OSes: the store dir is moved aside and a regular FILE takes its path,
// so SaveTo's MkdirAll errors. (chmod 0500 does not stop writes on Windows —
// docs/pitfalls/testing/injecting-filesystem-failure-for-cross-os-tests-….)
// restore puts the real dir back so the test can inspect what landed.
func blockStore(t *testing.T, dir string) (restore func()) {
	t.Helper()
	aside := dir + ".aside"
	if err := os.Rename(dir, aside); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	done := false
	restore = func() {
		if done {
			return
		}
		done = true
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(aside, dir); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(restore)
	return restore
}

func testStore(t *testing.T) *session.Store {
	t.Helper()
	t.Setenv("SEEK_SESSIONS_DIR", t.TempDir())
	store, err := session.NewStore()
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return store
}

func fullHistory() []deepseek.Message {
	return []deepseek.Message{
		{Role: deepseek.RoleSystem, Content: "sys"},
		{Role: deepseek.RoleUser, Content: "u1"},
		{Role: deepseek.RoleAssistant, Content: "a1"},
		{Role: deepseek.RoleUser, Content: "u2"},
		{Role: deepseek.RoleAssistant, Content: "a2"},
	}
}

// The core contract: snapshot keeps everything, child carries the pair, the
// agent continues on the pair, and ParentID points at the snapshot.
func TestForkSnapshot_SnapshotThenChild(t *testing.T) {
	store := testStore(t)
	ag := &fakeHistory{msgs: fullHistory()}
	parent := session.New("m", t.TempDir(), "sys", false, false)
	parent.Effort = "low"
	parent.Goal = "finish the thing"

	var adopted *session.Session
	child, err := ForkSnapshot(parent, store, ag, "SUMMARY", func(s *session.Session) {
		s.Usage = deepseek.Usage{PromptTokens: 7}
	}, func(c *session.Session) { adopted = c })
	if err != nil {
		t.Fatalf("ForkSnapshot: %v", err)
	}
	if adopted == nil || adopted != child {
		t.Fatalf("afterFork was not handed the child (got %v)", adopted)
	}

	// 1. Snapshot on disk = the full history, stamped.
	snap, err := store.Load(parent.ID)
	if err != nil {
		t.Fatalf("load snapshot: %v", err)
	}
	if len(snap.Messages) != 5 {
		t.Errorf("snapshot messages = %d, want the full 5", len(snap.Messages))
	}
	if snap.Usage.PromptTokens != 7 {
		t.Errorf("snapshot usage = %+v, want the fill's stamp", snap.Usage)
	}

	// 2. Child on disk = the bootstrap pair (the agent, and therefore the
	//    child, hold exactly what Reset wrote).
	loaded, err := store.Load(child.ID)
	if err != nil {
		t.Fatalf("load child: %v", err)
	}
	if got := len(loaded.Messages); got != 2 {
		t.Errorf("child messages = %d, want 2 (bootstrap pair)", got)
	}
	if loaded.Messages[0].Content != BootstrapUserPrefix+"SUMMARY" {
		t.Errorf("child user turn = %q, want the prefix + summary", loaded.Messages[0].Content)
	}
	if loaded.Messages[1].Content != BootstrapAssistantContent() {
		t.Errorf("child assistant turn = %q", loaded.Messages[1].Content)
	}

	// 3. ParentID chain is right, and runtime state the fork does not
	//    inherit is carried over explicitly.
	if loaded.ParentID != snap.ID {
		t.Errorf("child.ParentID = %q, want %q", loaded.ParentID, snap.ID)
	}
	if loaded.Effort != "low" || loaded.Goal != "finish the thing" {
		t.Errorf("child lost Effort/Goal: %q / %q", loaded.Effort, loaded.Goal)
	}
	if len(loaded.Messages) > 0 && loaded.Messages[0].Role == deepseek.RoleSystem {
		t.Errorf("a fake-history child must not carry a system message; the REAL agent re-prepends one")
	}
}

// The ordering that keeps history safe: the snapshot is written BEFORE the
// agent is reset. A failed snapshot aborts with the history untouched.
func TestForkSnapshot_SnapshotFailureLeavesAgentAlone(t *testing.T) {
	store := testStore(t)
	ag := &fakeHistory{msgs: fullHistory()}
	parent := session.New("m", t.TempDir(), "sys", false, false)
	blockStore(t, store.Dir()) // the snapshot write must fail

	if _, err := ForkSnapshot(parent, store, ag, "S", nil, nil); err == nil {
		t.Fatal("expected the snapshot save to fail")
	}
	if len(ag.resets) != 0 {
		t.Error("agent was reset before the snapshot landed — a crash here would lose the history")
	}
	if len(ag.Messages()) != 5 {
		t.Error("agent history was mutated on a failed snapshot")
	}
}

// A failed CHILD save still yields the child: the run continues in memory,
// only its disk copy is stale. Both lanes surface that as a warning.
func TestForkSnapshot_ChildSaveFailureKeepsChild(t *testing.T) {
	store := testStore(t)
	ag := &fakeHistory{msgs: fullHistory()}
	parent := session.New("m", t.TempDir(), "sys", false, false)

	var restore func()
	child, err := ForkSnapshot(parent, store, ag, "S", nil, func(c *session.Session) {
		// The snapshot write already succeeded; blocking the store from
		// afterFork is what fails ONLY the child write.
		restore = blockStore(t, store.Dir())
	})
	if restore == nil {
		t.Fatal("afterFork never ran")
	}
	restore()
	if child == nil {
		t.Fatal("child must be returned even when its save failed")
	}
	if err == nil {
		t.Fatal("expected the child save to fail")
	}
	if len(ag.Messages()) != 2 {
		t.Error("the reset still happened (only the disk copy is stale)")
	}
	if _, statErr := os.Stat(store.Dir() + "/" + parent.ID + ".jsonl"); statErr != nil {
		t.Fatalf("snapshot missing after a child-save failure: %v", statErr)
	}
	if _, statErr := os.Stat(store.Dir() + "/" + child.ID + ".jsonl"); !os.IsNotExist(statErr) {
		t.Errorf("child transcript landed despite the blocked store: %v", statErr)
	}
}

// Nil wiring is a programming error, not a silent no-op: the caller would
// otherwise think it compacted.
func TestForkSnapshot_NilInputs(t *testing.T) {
	store := testStore(t)
	if _, err := ForkSnapshot(nil, store, &fakeHistory{}, "s", nil, nil); err == nil {
		t.Fatal("nil parent must error")
	}
	if _, err := ForkSnapshot(session.New("m", "/tmp", "", false, false), nil, &fakeHistory{}, "s", nil, nil); err == nil {
		t.Fatal("nil store must error")
	}
	if _, err := ForkSnapshot(session.New("m", "/tmp", "", false, false), store, nil, "s", nil, nil); err == nil {
		t.Fatal("nil history must error")
	}
}
