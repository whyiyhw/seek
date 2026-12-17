package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

func newStoreIn(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("SEEK_SESSIONS_DIR", dir)
	s, err := NewStore()
	if err != nil {
		t.Fatal(err)
	}
	if s.Dir() != dir {
		t.Fatalf("Dir=%q, want %q", s.Dir(), dir)
	}
	return s
}

func TestSaveLoad_Roundtrip(t *testing.T) {
	// No t.Parallel() — uses newStoreIn(t) which calls t.Setenv().
	store := newStoreIn(t)
	sess := New("deepseek-v4-flash", "/tmp", "sys", true, false)
	sess.Messages = []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "hi"},
		{Role: deepseek.RoleAssistant, Content: "hello"},
	}
	sess.Turns = 1
	sess.Usage = deepseek.Usage{PromptTokens: 10, CompletionTokens: 5}

	if err := store.Save(sess); err != nil {
		t.Fatal(err)
	}

	got, err := store.Load(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != sess.ID || got.Model != sess.Model || got.CWD != "/tmp" || !got.Yolo {
		t.Errorf("metadata mismatch: %+v", got)
	}
	if len(got.Messages) != 2 || got.Messages[1].Content != "hello" {
		t.Errorf("messages mismatch: %+v", got.Messages)
	}
	if got.Turns != 1 || got.Usage.PromptTokens != 10 {
		t.Errorf("stats mismatch: turns=%d usage=%+v", got.Turns, got.Usage)
	}
}

// TestSaveTo_ArbitraryPathRoundtrip covers v5 柱 G subagent
// transcripts (PRD feature-subagent.md §3.3) — they land at
// ~/.seek/projects/<pid>/sessions/<sid>/subagents/<sub-sid>/
// transcript.jsonl, OUTSIDE the flat Store dir. SaveTo must
// produce the same JSONL shape Save does (so a later Load can
// read it back) and lazily MkdirAll the parent dir.
func TestSaveTo_ArbitraryPathRoundtrip(t *testing.T) {
	tmp := t.TempDir()
	// Path includes a nested dir that doesn't exist yet —
	// mirrors the subagent path's lazy mkdir need.
	path := filepath.Join(tmp, "projects", "p", "sessions", "s", "subagents", "ss", "transcript.jsonl")

	sess := New("deepseek-v4-flash", "/tmp/proj", "system", true, false)
	sess.Messages = []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "delegate this"},
		{Role: deepseek.RoleAssistant, Content: "done"},
	}
	sess.Turns = 1
	sess.Usage = deepseek.Usage{PromptTokens: 8000, CompletionTokens: 100}

	if err := SaveTo(path, sess); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected transcript file at %s: %v", path, err)
	}

	// Read it back via the same JSONL parser Load uses.
	// Easiest: construct a Store rooted at the file's dir +
	// rename the file so it matches Store.Load's lookup
	// pattern. Even simpler: parse the file manually since
	// Load's path resolution assumes the flat layout.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) != 3 {
		// 1 header + 2 messages
		t.Fatalf("expected 3 JSONL lines, got %d: %q", len(lines), data)
	}
	var header Session
	if err := json.Unmarshal([]byte(lines[0]), &header); err != nil {
		t.Fatalf("header parse: %v", err)
	}
	if header.ID != sess.ID || header.Model != sess.Model || header.CWD != "/tmp/proj" {
		t.Errorf("header metadata mismatch: %+v", header)
	}
	if header.Messages != nil {
		t.Error("header should NOT carry Messages (omitempty drops them)")
	}
	var msg deepseek.Message
	if err := json.Unmarshal([]byte(lines[2]), &msg); err != nil {
		t.Fatalf("message parse: %v", err)
	}
	if msg.Content != "done" {
		t.Errorf("message round-trip lost content: %+v", msg)
	}
}

// TestSaveTo_RejectsEmpty covers the defensive validation —
// callers (the production Runner) might pass a partially-
// constructed Session if path resolution failed upstream;
// SaveTo should surface the bug rather than write garbage.
func TestSaveTo_RejectsEmpty(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "x.jsonl")
	// Nil sess.
	if err := SaveTo(tmp, nil); err == nil {
		t.Error("SaveTo with nil sess should error")
	}
	// Empty ID.
	if err := SaveTo(tmp, &Session{}); err == nil {
		t.Error("SaveTo with empty ID should error")
	}
	// Empty path.
	sess := New("m", "/c", "", false, false)
	if err := SaveTo("", sess); err == nil {
		t.Error("SaveTo with empty path should error")
	}
}

// TestSaveLoad_PreservesEffort covers /effort persistence:
//   - non-empty values ("high" / "max") round-trip exactly
//   - empty Effort is omitted from the JSONL header (omitempty), so a
//     fresh session and an explicitly-cleared one are byte-equivalent
//     on disk — important for prefix-cache stability of any future
//     header-byte tooling and for the JSONL grep-friendly contract
func TestSaveLoad_PreservesEffort(t *testing.T) {
	// Note: no t.Parallel() here — subtests call newStoreIn(t) which calls
	// t.Setenv(), and Go's testing package panics if a parallel parent's
	// subtrees call Setenv (the subtest's *testing.T inherits the parallel
	// flag from the parent).
	for _, want := range []string{"", "high", "max"} {
		t.Run("effort="+want, func(t *testing.T) {
			store := newStoreIn(t)
			sess := New("deepseek-v4-flash", "/tmp", "", false, false)
			sess.Effort = want

			if err := store.Save(sess); err != nil {
				t.Fatal(err)
			}
			got, err := store.Load(sess.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Effort != want {
				t.Errorf("Effort round-trip: got %q, want %q", got.Effort, want)
			}

			// When Effort is empty, the JSONL header must not contain
			// the key at all — omitempty contract.
			raw, err := os.ReadFile(filepath.Join(store.Dir(), sess.ID+".jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			header, _, _ := strings.Cut(string(raw), "\n")
			hasKey := strings.Contains(header, `"effort"`)
			if want == "" && hasKey {
				t.Errorf("empty Effort leaked into header JSON: %s", header)
			}
			if want != "" && !hasKey {
				t.Errorf("non-empty Effort missing from header JSON: %s", header)
			}
		})
	}
}

func TestSave_AtomicViaTempThenRename(t *testing.T) {
	// No t.Parallel() — uses newStoreIn(t) which calls t.Setenv().
	// After Save, only <id>.json exists in the directory — no stray
	// .tmp file. Atomic-write contract verified by absence of tmp on
	// success.
	store := newStoreIn(t)
	sess := New("m", ".", "", false, false)
	if err := store.Save(sess); err != nil {
		t.Fatal(err)
	}
	if m, _ := filepath.Glob(filepath.Join(store.Dir(), sess.ID+".jsonl.*.tmp")); len(m) != 0 {
		t.Errorf("tmp file left behind: %v", m)
	}
}

func TestSave_RejectsEmptyID(t *testing.T) {
	// No t.Parallel() — uses newStoreIn(t) which calls t.Setenv().
	store := newStoreIn(t)
	if err := store.Save(&Session{}); err == nil {
		t.Errorf("expected error for empty ID")
	}
}

func TestLoad_RejectsTraversal(t *testing.T) {
	// No t.Parallel() — uses newStoreIn(t) which calls t.Setenv().
	store := newStoreIn(t)
	for _, bad := range []string{"", "../etc/passwd", "a/b", "x.y"} {
		if _, err := store.Load(bad); err == nil {
			t.Errorf("Load(%q) accepted; expected rejection", bad)
		}
	}
}

func TestLatest_EmptyStoreReturnsNil(t *testing.T) {
	// No t.Parallel() — uses newStoreIn(t) which calls t.Setenv().
	store := newStoreIn(t)
	got, err := store.Latest()
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Errorf("expected nil for empty store, got %+v", got)
	}
}

func TestLatest_PicksMostRecentlyUpdated(t *testing.T) {
	// No t.Parallel() — uses newStoreIn(t) which calls t.Setenv().
	store := newStoreIn(t)

	base := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	// a was created first AND updated most recently (simulates resuming an
	// old session after creating newer ones). Use saveDirect to preserve
	// the controlled UpdatedAt timestamps (Save calls Touch which would
	// overwrite them with time.Now()).
	a := &Session{ID: generateID(base), CreatedAt: base, UpdatedAt: base.Add(3 * time.Hour), Model: "m", SchemaVersion: CurrentSchemaVersion}
	b := &Session{ID: generateID(base.Add(time.Hour)), CreatedAt: base.Add(time.Hour), UpdatedAt: base.Add(time.Hour), Model: "m", SchemaVersion: CurrentSchemaVersion}
	c := &Session{ID: generateID(base.Add(2 * time.Hour)), CreatedAt: base.Add(2 * time.Hour), UpdatedAt: base.Add(2 * time.Hour), Model: "m", SchemaVersion: CurrentSchemaVersion}

	saveDirect(t, store, a)
	saveDirect(t, store, b)
	saveDirect(t, store, c)

	got, err := store.Latest()
	if err != nil {
		t.Fatal(err)
	}
	// Latest must pick by UpdatedAt, not by creation order — a has the
	// most recent UpdatedAt even though it was created first.
	if got.ID != a.ID {
		t.Errorf("got %s, want %s (latest by UpdatedAt)", got.ID, a.ID)
	}
}

func TestList_SortedByRecency(t *testing.T) {
	// No t.Parallel() — uses newStoreIn(t) which calls t.Setenv().
	store := newStoreIn(t)
	for range 3 {
		mustSave(t, store, New("m", ".", "", false, false))
		time.Sleep(2 * time.Millisecond) // ensure UpdatedAt differs
	}
	infos, _, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 3 {
		t.Fatalf("got %d sessions, want 3", len(infos))
	}

	for i := 1; i < len(infos); i++ {
		if infos[i].UpdatedAt.After(infos[i-1].UpdatedAt) {
			t.Errorf("List not newest-first: %+v", infos)
		}
	}
}

func TestGenerateID_IsSortable(t *testing.T) {
	t.Parallel()
	a := generateID(time.Date(2026, 1, 21, 10, 30, 0, 0, time.UTC))
	b := generateID(time.Date(2026, 1, 21, 10, 30, 1, 0, time.UTC))
	if !(a < b) {
		t.Errorf("ID order broke: %s !< %s", a, b)
	}
	if !strings.HasPrefix(a, "20260121-103000-") {
		t.Errorf("unexpected ID prefix: %s", a)
	}
}

// TestGenerateID_FormatAndUniqueness pins the canonical session ID
// shape: 32 chars, "YYYYMMDD-HHMMSS-<16 hex>" — the same contract as
// internal/routines.NewRunID and subagent.newSubSid.
func TestGenerateID_FormatAndUniqueness(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 21, 10, 30, 45, 0, time.UTC)
	id := generateID(now)
	if len(id) != 32 {
		t.Errorf("session id length = %d, want 32 — got %q", len(id), id)
	}
	if !strings.HasPrefix(id, "20260121-103045-") {
		t.Errorf("session id missing timestamp prefix: %q", id)
	}

	seen := make(map[string]bool, 500)
	for range 500 {
		s := generateID(now)
		if seen[s] {
			t.Errorf("duplicate session id: %s", s)
		}
		seen[s] = true
	}
}

func TestFork_NewIDParentLinkAndIndependentMessages(t *testing.T) {
	t.Parallel()
	parent := New("deepseek-v4-flash", "/tmp", "sys", true, false)
	parent.Messages = []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "first"},
		{Role: deepseek.RoleAssistant, Content: "answer"},
	}
	parent.Turns = 3
	parent.ToolCalls = 2
	parent.Usage = deepseek.Usage{PromptTokens: 100, CompletionTokens: 40}

	child := parent.Fork()

	if child.ID == parent.ID {
		t.Errorf("child reused parent ID %s", child.ID)
	}
	if child.ParentID != parent.ID {
		t.Errorf("ParentID = %q, want %q", child.ParentID, parent.ID)
	}
	if child.Model != parent.Model || child.CWD != parent.CWD ||
		child.Yolo != parent.Yolo || child.Plan != parent.Plan ||
		child.SystemPrompt != parent.SystemPrompt {
		t.Errorf("inherited metadata mismatch: %+v", child)
	}
	if child.Turns != 0 || child.ToolCalls != 0 || child.Usage.TotalTokens != 0 {
		t.Errorf("counters not reset: turns=%d tools=%d usage=%+v",
			child.Turns, child.ToolCalls, child.Usage)
	}
	if len(child.Messages) != len(parent.Messages) {
		t.Fatalf("messages len: %d vs %d", len(child.Messages), len(parent.Messages))
	}
	// Mutating the child must not bleed into the parent — the whole
	// point of forking is independent branches.
	child.Messages[0].Content = "mutated"
	if parent.Messages[0].Content != "first" {
		t.Errorf("parent message leaked: %s", parent.Messages[0].Content)
	}
}

func TestFork_SaveRoundtripPreservesParent(t *testing.T) {
	// No t.Parallel() — uses newStoreIn(t) which calls t.Setenv().
	store := newStoreIn(t)
	parent := New("m", ".", "", false, false)
	parent.Messages = []deepseek.Message{{Role: deepseek.RoleUser, Content: "hi"}}
	mustSave(t, store, parent)

	child := parent.Fork()
	mustSave(t, store, child)

	loaded, err := store.Load(child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.ParentID != parent.ID {
		t.Errorf("loaded ParentID = %q, want %q", loaded.ParentID, parent.ID)
	}
}

func TestRepair_DropsTrailingOrphanToolCalls(t *testing.T) {
	t.Parallel()
	sess := New("m", ".", "", false, false)
	sess.Messages = []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "go do thing"},
		{
			Role: deepseek.RoleAssistant,
			ToolCalls: []deepseek.ToolCall{
				{ID: "call_1", Function: deepseek.ToolCallFunc{Name: "edit", Arguments: `{"path":"x"}`}},
			},
		},
		// ↑ orphan: no matching tool message follows.
	}
	dropped := sess.Repair()
	if dropped != 1 {
		t.Errorf("dropped = %d, want 1", dropped)
	}
	if got := len(sess.Messages); got != 1 {
		t.Errorf("len(Messages) = %d, want 1", got)
	}
	if sess.Messages[0].Role != deepseek.RoleUser {
		t.Errorf("user message should survive: %+v", sess.Messages[0])
	}
}

func TestRepair_LeavesValidHistoryAlone(t *testing.T) {
	t.Parallel()
	sess := New("m", ".", "", false, false)
	sess.Messages = []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "u"},
		{
			Role: deepseek.RoleAssistant,
			ToolCalls: []deepseek.ToolCall{
				{ID: "call_1", Function: deepseek.ToolCallFunc{Name: "read"}},
			},
		},
		{Role: deepseek.RoleTool, ToolCallID: "call_1", Content: "result"},
		{Role: deepseek.RoleAssistant, Content: "all done"},
	}
	before := len(sess.Messages)
	dropped := sess.Repair()
	if dropped != 0 {
		t.Errorf("dropped = %d, want 0 (history is fine)", dropped)
	}
	if len(sess.Messages) != before {
		t.Errorf("Repair shouldn't have touched a valid history")
	}
}

func TestRepair_PartialMultiCallStillCountsAsOrphan(t *testing.T) {
	t.Parallel()
	// Two tool_calls, only one gets a matching tool message —
	// still orphan because DeepSeek requires ALL of them satisfied.
	sess := New("m", ".", "", false, false)
	sess.Messages = []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "u"},
		{
			Role: deepseek.RoleAssistant,
			ToolCalls: []deepseek.ToolCall{
				{ID: "call_1", Function: deepseek.ToolCallFunc{Name: "a"}},
				{ID: "call_2", Function: deepseek.ToolCallFunc{Name: "b"}},
			},
		},
		{Role: deepseek.RoleTool, ToolCallID: "call_1", Content: "result"},
		// call_2 result missing — orphan.
	}
	dropped := sess.Repair()
	if dropped == 0 {
		t.Errorf("expected partial-fulfilment to be flagged as orphan")
	}
	// The whole tail from the assistant message onward should be gone.
	if len(sess.Messages) != 1 || sess.Messages[0].Role != deepseek.RoleUser {
		t.Errorf("expected [user] after repair, got %+v", sess.Messages)
	}
}

// TestRepair_BackfillsEmptyToolContent covers the resume path for
// sessions saved before pkg/agent's buildToolResultMsg guard landed:
// a memory_observe call (or any tool that returned "") persisted a
// tool-role message with Content="". On reload + send, omitempty
// stripped `content` from the wire body and DeepSeek rejected with
// `messages[N]: missing field 'content'`. Repair must backfill those
// in place without touching well-formed entries or changing the
// history length (orphan-trim and backfill are independent concerns).
func TestRepair_BackfillsEmptyToolContent(t *testing.T) {
	t.Parallel()
	sess := New("m", ".", "", false, false)
	sess.Messages = []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "u"},
		{
			Role: deepseek.RoleAssistant,
			ToolCalls: []deepseek.ToolCall{
				{ID: "call_1", Function: deepseek.ToolCallFunc{Name: "memory_observe"}},
				{ID: "call_2", Function: deepseek.ToolCallFunc{Name: "read"}},
			},
		},
		{Role: deepseek.RoleTool, ToolCallID: "call_1", Content: ""},     // ← bug shape
		{Role: deepseek.RoleTool, ToolCallID: "call_2", Content: "real"}, // valid — must be left alone
		{Role: deepseek.RoleAssistant, Content: "all done"},
	}
	beforeLen := len(sess.Messages)
	if dropped := sess.Repair(); dropped != 0 {
		t.Errorf("dropped = %d, want 0 (history is well-formed apart from empty content)", dropped)
	}
	if len(sess.Messages) != beforeLen {
		t.Errorf("Repair changed history length: was %d, now %d", beforeLen, len(sess.Messages))
	}
	if got := sess.Messages[2].Content; got == "" {
		t.Errorf("empty tool message was not backfilled")
	}
	if got := sess.Messages[3].Content; got != "real" {
		t.Errorf("non-empty tool message was clobbered: got %q, want %q", got, "real")
	}
}

// TestRepair_BackfillDoesNotTouchOtherRoles pins the role guard: an
// empty-Content user/assistant/system message is none of Repair's
// business (those have their own validity contracts handled elsewhere
// — e.g., the agent's empty-response guard for assistants).
func TestRepair_BackfillDoesNotTouchOtherRoles(t *testing.T) {
	t.Parallel()
	sess := New("m", ".", "", false, false)
	sess.Messages = []deepseek.Message{
		{Role: deepseek.RoleUser, Content: ""},
		{Role: deepseek.RoleAssistant, Content: ""},
		{Role: deepseek.RoleSystem, Content: ""},
	}
	sess.Repair()
	for i, m := range sess.Messages {
		if m.Content != "" {
			t.Errorf("msg[%d] role=%s was mutated: %q", i, m.Role, m.Content)
		}
	}
}

func TestRepair_HappyPathNoToolCallsAnywhere(t *testing.T) {
	t.Parallel()
	sess := New("m", ".", "", false, false)
	sess.Messages = []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "u"},
		{Role: deepseek.RoleAssistant, Content: "a"},
	}
	if d := sess.Repair(); d != 0 {
		t.Errorf("repair touched a plain-text history: dropped %d", d)
	}
}

func TestFork_DeepCopiesToolCalls(t *testing.T) {
	t.Parallel()
	parent := New("m", ".", "", false, false)
	parent.Messages = []deepseek.Message{
		{
			Role: deepseek.RoleAssistant,
			ToolCalls: []deepseek.ToolCall{
				{ID: "call_1", Function: deepseek.ToolCallFunc{Name: "bash", Arguments: `{"cmd":"ls"}`}},
			},
		},
	}

	child := parent.Fork()

	// Mutate the child's ToolCall — must not bleed into the parent.
	child.Messages[0].ToolCalls[0].ID = "call_mutated"
	if parent.Messages[0].ToolCalls[0].ID != "call_1" {
		t.Errorf("parent ToolCall.ID was mutated by child: got %q", parent.Messages[0].ToolCalls[0].ID)
	}
}

func TestList_CollectsLoadErrors(t *testing.T) {
	store := newStoreIn(t)
	good := New("m", ".", "", false, false)
	mustSave(t, store, good)

	// Write a corrupt JSONL file that looks like a session file.
	corrupt := filepath.Join(store.Dir(), "20260101-000000-aabbcc.jsonl")
	if err := os.WriteFile(corrupt, []byte("not json {{{"), 0o600); err != nil {
		t.Fatal(err)
	}

	infos, loadErrs, err := store.List()
	if err != nil {
		t.Fatalf("List fatal error: %v", err)
	}
	if len(infos) != 1 {
		t.Errorf("got %d infos, want 1 (only the good session)", len(infos))
	}
	if len(loadErrs) != 1 {
		t.Errorf("got %d load errors, want 1 (the corrupt file)", len(loadErrs))
	}
}

func mustSave(t *testing.T, s *Store, sess *Session) {
	t.Helper()
	if err := s.Save(sess); err != nil {
		t.Fatal(err)
	}
}

// saveDirect writes a session as JSONL directly to the store directory
// without calling Touch(), preserving controlled timestamps for tests
// that need to set UpdatedAt to a specific value (Store.Save would
// otherwise overwrite UpdatedAt with time.Now()).
//
// Mirrors Store.Save's wire format: line 1 is the header (Messages
// nil so omitempty drops the key), lines 2..N are one message each.
func saveDirect(t *testing.T, s *Store, sess *Session) {
	t.Helper()
	path := filepath.Join(s.Dir(), sess.ID+".jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	header := *sess
	header.Messages = nil
	if err := enc.Encode(&header); err != nil {
		t.Fatal(err)
	}
	for i := range sess.Messages {
		if err := enc.Encode(&sess.Messages[i]); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSaveLoad_PreservesGoal(t *testing.T) {
	// Mirrors PreservesEffort: the active /goal condition must survive a
	// save/load round-trip (so `seek -resume` re-arms it), and an empty
	// Goal must not leak into the header (omitempty).
	for _, want := range []string{"", "make all tests pass"} {
		t.Run("goal="+want, func(t *testing.T) {
			store := newStoreIn(t)
			sess := New("deepseek-v4-flash", "/tmp", "", false, false)
			sess.Goal = want
			if err := store.Save(sess); err != nil {
				t.Fatal(err)
			}
			got, err := store.Load(sess.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Goal != want {
				t.Errorf("Goal round-trip: got %q, want %q", got.Goal, want)
			}
			raw, err := os.ReadFile(filepath.Join(store.Dir(), sess.ID+".jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			header, _, _ := strings.Cut(string(raw), "\n")
			hasKey := strings.Contains(header, `"goal"`)
			if want == "" && hasKey {
				t.Errorf("empty Goal leaked into header JSON: %s", header)
			}
			if want != "" && !hasKey {
				t.Errorf("non-empty Goal missing from header JSON: %s", header)
			}
		})
	}
}

// TestSaveLoad_PreservesTitle covers the generated-title header field:
// non-empty values round-trip through Save/Load/List, and an empty Title
// must not leak a "title" key into the header bytes (omitempty, same
// contract as Effort/Goal — old sessions stay byte-identical).
func TestSaveLoad_PreservesTitle(t *testing.T) {
	for _, want := range []string{"", "修复 WebSocket 重连"} {
		t.Run("title="+want, func(t *testing.T) {
			store := newStoreIn(t)
			sess := New("deepseek-v4-flash", "/tmp", "", false, false)
			sess.Title = want
			if err := store.Save(sess); err != nil {
				t.Fatal(err)
			}
			got, err := store.Load(sess.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Title != want {
				t.Errorf("Title round-trip: got %q, want %q", got.Title, want)
			}
			raw, err := os.ReadFile(filepath.Join(store.Dir(), sess.ID+".jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			header, _, _ := strings.Cut(string(raw), "\n")
			if hasKey := strings.Contains(header, `"title"`); (want == "") == hasKey {
				t.Errorf("header title key mismatch (want=%q, hasKey=%v): %s", want, hasKey, header)
			}
			// List's cheap metadata view must surface the title too —
			// every list surface consumes SessionInfo, not Load.
			infos, _, err := store.List()
			if err != nil {
				t.Fatal(err)
			}
			if len(infos) != 1 || infos[0].Title != want {
				t.Errorf("List title: got %+v, want %q", infos, want)
			}
		})
	}
}

// TestFork_DoesNotInheritTitle pins that a /branch child starts without
// its parent's generated label — the fork is a new conversation whose
// title must be derived (or generated afresh), never copied.
func TestFork_DoesNotInheritTitle(t *testing.T) {
	t.Parallel()
	parent := New("m", ".", "", false, false)
	parent.Title = "父会话标题"
	child := parent.Fork()
	if child.Title != "" {
		t.Errorf("fork inherited parent title: %q", child.Title)
	}
}

// TestSaveLoad_Roundtrip_Images: feature-vision — image-bearing user
// messages must survive the JSONL round-trip with their durable Asset
// references (and no data URLs), so -resume can re-materialise them.
func TestSaveLoad_Roundtrip_Images(t *testing.T) {
	// No t.Parallel() — uses newStoreIn(t) which calls t.Setenv().
	store := newStoreIn(t)
	sess := New(deepseek.ModelV41Flash, "/tmp", "sys", false, false)
	sess.Messages = []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "look\n\n[image: shot.png — attached natively · 3x2 · 1.2 KiB]",
			Images: []deepseek.ImagePart{{Asset: "ab12cd34ef56.png"}}},
		{Role: deepseek.RoleAssistant, Content: "a chart"},
	}
	if err := store.Save(sess); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Messages) != 2 {
		t.Fatalf("messages: %+v", got.Messages)
	}
	m := got.Messages[0]
	if len(m.Images) != 1 || m.Images[0].Asset != "ab12cd34ef56.png" || m.Images[0].URL != "" {
		t.Fatalf("image part drifted: %+v", m.Images)
	}
	// Text-only messages stay image-free.
	if len(got.Messages[1].Images) != 0 {
		t.Fatalf("assistant message gained images: %+v", got.Messages[1].Images)
	}
}

// TestSaveLoad_Roundtrip_Files: the document sibling of the images
// round-trip (feature-deepseek-app-api F4). A resumed session must keep
// asset + live file_id + expiry + purpose — that quartet is what lets
// the send path keep referencing the parsed document without
// re-uploading, and re-upload faithfully once the id dies. No sidecar
// cache exists, so this round-trip IS the resume contract.
func TestSaveLoad_Roundtrip_Files(t *testing.T) {
	// No t.Parallel() — uses newStoreIn(t) which calls t.Setenv().
	store := newStoreIn(t)
	sess := New(deepseek.ModelV41Flash, "/tmp", "sys", false, false)
	sess.Messages = []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "summarise\n\n[file: report.pdf — uploaded · rich · ~12 pages·估 · file-api-1]",
			Files: []deepseek.FilePart{{
				Asset:          "ab12cd34ef56.pdf",
				FileID:         "file-api-1",
				ExpiresAt:      1765392000,
				Purpose:        deepseek.PurposeRichLayoutRecognition,
				Pages:          12,
				PagesEstimated: true,
			}}},
		{Role: deepseek.RoleAssistant, Content: "twelve pages"},
	}
	if err := store.Save(sess); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Messages) != 2 {
		t.Fatalf("messages: %+v", got.Messages)
	}
	fs := got.Messages[0].Files
	if len(fs) != 1 {
		t.Fatalf("file parts lost: %+v", fs)
	}
	want := deepseek.FilePart{
		Asset:     "ab12cd34ef56.pdf",
		FileID:    "file-api-1",
		ExpiresAt: 1765392000,
		Purpose:   deepseek.PurposeRichLayoutRecognition,
		// The parse-observation pair (card c_y2akdi) rides the same
		// line: the post-hoc reconciliation reads {file_id, pages,
		// estimate flag} off the JSONL alone, so losing either field
		// here would silently void the observation surface.
		Pages:          12,
		PagesEstimated: true,
	}
	if fs[0] != want {
		t.Fatalf("file part drifted: %+v, want %+v", fs[0], want)
	}
	// Text-only messages stay file-free.
	if len(got.Messages[1].Files) != 0 {
		t.Fatalf("assistant message gained files: %+v", got.Messages[1].Files)
	}
}

// TestLoadFrom_ArbitraryPathRoundtrip: LoadFrom is the load-side
// sibling of SaveTo (P1-b subagent continuation reads a prior
// subagent's transcript by path). Round-trips messages + header
// metadata, and a missing file must surface a wrapped error so the
// caller can distinguish "broken chain" from corrupt content.
func TestLoadFrom_ArbitraryPathRoundtrip(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "nested", "transcript.jsonl")

	sess := New("test-model", "/tmp/proj", "system prompt", false, false)
	sess.Messages = []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "survey the adapters"},
		{Role: deepseek.RoleAssistant, Content: "summary for survey"},
		{Role: deepseek.RoleUser, Content: "now audit the edge cases"},
	}
	if err := SaveTo(path, sess); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	got, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if len(got.Messages) != 3 {
		t.Fatalf("LoadFrom messages len = %d, want 3", len(got.Messages))
	}
	if got.Messages[0].Content != "survey the adapters" || got.Messages[2].Content != "now audit the edge cases" {
		t.Errorf("round-trip content mismatch: %+v", got.Messages)
	}
	if got.Model != sess.Model || got.CWD != sess.CWD {
		t.Errorf("header metadata mismatch: model=%q cwd=%q", got.Model, got.CWD)
	}

	// Missing file: error (not a silent empty session).
	if _, err := LoadFrom(filepath.Join(tmp, "nope.jsonl")); err == nil {
		t.Error("LoadFrom on missing file must error")
	}
	// Empty path: programmer error.
	if _, err := LoadFrom(""); err == nil {
		t.Error("LoadFrom empty path must error")
	}
}

// EphemeralID: the --no-save wire id (OpenCode gateway's x-opencode-session
// routing header 400s without it on the subscription lane). Shape must match
// generateID's contract and two draws must differ.
func TestEphemeralID(t *testing.T) {
	re := regexp.MustCompile(`^\d{8}-\d{6}-[0-9a-f]{16}$`)
	for i := 0; i < 50; i++ {
		id := EphemeralID()
		if !re.MatchString(id) {
			t.Fatalf("EphemeralID shape wrong: %q", id)
		}
	}
	if EphemeralID() == EphemeralID() {
		t.Fatal("EphemeralID collided on consecutive draws")
	}
}

// Archive is Fork's mirror: fresh id, but EVERY header field kept (lineage
// included) and an independent message slice.
func TestArchive_KeepsHeaderFreshIDIndependentMessages(t *testing.T) {
	s := New("m", "/cwd", "sys", true, false)
	s.ParentID = "p"
	s.Title, s.Goal, s.Effort = "t", "g", "max"
	s.Turns, s.ToolCalls = 4, 2
	s.Usage = deepseek.Usage{PromptTokens: 10}
	s.Tools = []string{"read"}
	s.Messages = []deepseek.Message{{Role: deepseek.RoleAssistant, ToolCalls: []deepseek.ToolCall{{ID: "c1"}}}}

	a := s.Archive()
	if a.ID == s.ID || a.ID == "" {
		t.Fatalf("archive id = %q, want a fresh id (source %q)", a.ID, s.ID)
	}
	if a.ParentID != "p" || a.Title != "t" || a.Goal != "g" || a.Effort != "max" ||
		a.Turns != 4 || a.ToolCalls != 2 || a.Usage.PromptTokens != 10 || !a.Yolo ||
		a.CWD != "/cwd" || a.SystemPrompt != "sys" || !a.CreatedAt.Equal(s.CreatedAt) {
		t.Fatalf("archive header drifted: %+v", a)
	}
	a.Messages[0].ToolCalls[0].ID = "changed"
	a.Tools[0] = "changed"
	if s.Messages[0].ToolCalls[0].ID != "c1" || s.Tools[0] != "read" {
		t.Fatal("archive shares backing arrays with the source")
	}
}
