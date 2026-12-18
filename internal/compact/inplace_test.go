package compact

import (
	"errors"
	"testing"

	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// The InPlace contract: the live id keeps the conversation (bootstrap pair),
// a fresh archive id holds every message plus the live session's old place
// in the lineage, and live.ParentID points at the archive.
func TestInPlace_LiveKeepsIDArchiveKeepsHistory(t *testing.T) {
	store := testStore(t)
	live := session.New("m", t.TempDir(), "sys", false, false)
	live.ParentID = "older-parent"
	live.Turns, live.ToolCalls = 7, 3
	live.Usage = deepseek.Usage{PromptTokens: 900, CompletionTokens: 100}
	live.Effort = "max"
	ag := &fakeHistory{msgs: fullHistory()}
	liveID := live.ID

	archive, err := InPlace(live, store, ag, "SUMMARY")
	if err != nil {
		t.Fatalf("InPlace: %v", err)
	}
	if live.ID != liveID {
		t.Fatalf("live id moved %s → %s; the client-held id must not change", liveID, live.ID)
	}
	if archive.ID == liveID {
		t.Fatal("archive reused the live id")
	}

	got, err := store.Load(archive.ID)
	if err != nil {
		t.Fatalf("load archive: %v", err)
	}
	if len(got.Messages) != len(fullHistory()) {
		t.Fatalf("archive has %d messages, want the full %d", len(got.Messages), len(fullHistory()))
	}
	if got.ParentID != "older-parent" {
		t.Errorf("archive ParentID = %q, want the live session's old parent", got.ParentID)
	}
	if got.Turns != 7 || got.ToolCalls != 3 || got.Usage.PromptTokens != 900 || got.Effort != "max" {
		t.Errorf("archive header lost counters/effort: %+v", got)
	}

	onDisk, err := store.Load(liveID)
	if err != nil {
		t.Fatalf("load live: %v", err)
	}
	if onDisk.ParentID != archive.ID {
		t.Errorf("live ParentID = %q, want the archive %q", onDisk.ParentID, archive.ID)
	}
	if len(onDisk.Messages) != 2 ||
		onDisk.Messages[0].Content != BootstrapUserPrefix+"SUMMARY" ||
		onDisk.Messages[1].Content != BootstrapAssistantContent() {
		t.Fatalf("live transcript = %+v, want exactly the bootstrap pair", onDisk.Messages)
	}
	if onDisk.Turns != 0 || onDisk.ToolCalls != 0 || onDisk.Usage.PromptTokens != 0 {
		t.Errorf("live counters not zeroed: turns=%d tools=%d usage=%+v", onDisk.Turns, onDisk.ToolCalls, onDisk.Usage)
	}
	if onDisk.Effort != "max" {
		t.Errorf("live effort = %q, want it kept", onDisk.Effort)
	}
	if len(ag.resets) != 1 {
		t.Fatalf("agent reset %d times, want once", len(ag.resets))
	}
}

// An untitled session is labelled by its first human message; the reset
// removes that message, so InPlace pins the derived label into the header.
// A header title already set wins and is kept.
func TestInPlace_TitlePinned(t *testing.T) {
	store := testStore(t)

	untitled := session.New("m", t.TempDir(), "sys", false, false)
	if _, err := InPlace(untitled, store, &fakeHistory{msgs: fullHistory()}, "S"); err != nil {
		t.Fatal(err)
	}
	if untitled.Title != "u1" {
		t.Errorf("derived title = %q, want the first human message %q", untitled.Title, "u1")
	}
	if got := session.ResolveTitle(store.Dir(), untitled.ID, untitled.Title, ""); got != "u1" {
		t.Errorf("ResolveTitle after compaction = %q, want %q", got, "u1")
	}

	titled := session.New("m", t.TempDir(), "sys", false, false)
	titled.Title = "named"
	if _, err := InPlace(titled, store, &fakeHistory{msgs: fullHistory()}, "S"); err != nil {
		t.Fatal(err)
	}
	if titled.Title != "named" {
		t.Errorf("header title = %q, want it left alone", titled.Title)
	}
}

// A failed archive write must abort before the agent is reset: without the
// archive the reset would destroy the only copy of the history.
func TestInPlace_ArchiveSaveFailureAbortsBeforeReset(t *testing.T) {
	store := testStore(t)
	live := session.New("m", t.TempDir(), "sys", false, false)
	ag := &fakeHistory{msgs: fullHistory()}
	blockStore(t, store.Dir())

	archive, err := InPlace(live, store, ag, "S")
	if err == nil || archive != nil {
		t.Fatalf("InPlace = (%v, %v), want (nil, error)", archive, err)
	}
	if len(ag.resets) != 0 {
		t.Fatal("agent was reset although the archive was never written")
	}
	if len(ag.msgs) != len(fullHistory()) {
		t.Fatalf("agent history = %d messages, want the untouched %d", len(ag.msgs), len(fullHistory()))
	}
	if live.ParentID != "" {
		t.Errorf("live ParentID = %q, want untouched", live.ParentID)
	}
}

// A blank summary (200 with no content) must not reset the conversation onto
// nothing: refused before any write.
func TestInPlace_BlankSummaryRefused(t *testing.T) {
	store := testStore(t)
	live := session.New("m", t.TempDir(), "sys", false, false)
	ag := &fakeHistory{msgs: fullHistory()}
	if archive, err := InPlace(live, store, ag, " \n\t"); !errors.Is(err, ErrEmptySummary) || archive != nil {
		t.Fatalf("InPlace(blank) = (%v, %v), want (nil, error)", archive, err)
	}
	if len(ag.resets) != 0 || live.ParentID != "" {
		t.Fatal("blank summary touched the agent or the session")
	}
}

// ForkSnapshot refuses a blank summary the same way, before the snapshot
// write: no file, no fork, no reset.
func TestForkSnapshot_BlankSummaryRefused(t *testing.T) {
	store := testStore(t)
	parent := session.New("m", t.TempDir(), "sys", false, false)
	ag := &fakeHistory{msgs: fullHistory()}
	child, err := ForkSnapshot(parent, store, ag, "", nil, func(*session.Session) {
		t.Fatal("afterFork ran on a blank summary")
	})
	if !errors.Is(err, ErrEmptySummary) || child != nil {
		t.Fatalf("ForkSnapshot(blank) = (%v, %v), want (nil, ErrEmptySummary)", child, err)
	}
	if len(ag.resets) != 0 {
		t.Fatal("agent reset on a blank summary")
	}
	if _, lerr := store.Load(parent.ID); lerr == nil {
		t.Fatal("snapshot written although the summary was refused")
	}
}

func TestInPlace_NilArgs(t *testing.T) {
	if _, err := InPlace(nil, nil, nil, "S"); err == nil {
		t.Fatal("nil arguments must error")
	}
}
