package main

// Card c_qi3l36 — the backend half of session/close: the session table
// loses the id, the transcript on disk survives, a prompt for the closed
// id fails LOUD instead of silently re-creating it from the installed
// session, and a session/load of the same id brings it back.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// closeProbeBackend is multiBackend (real store, canned upstream) with
// both sections of the table pre-populated — the shape a live Paseo
// child has after opening two conversations.
func closeProbeBackend(t *testing.T) (*acpBackend, string, string) {
	t.Helper()
	b := multiBackend(t, multiSSE(t).URL)
	resA, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	resB, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	return b, resA.SessionID, resB.SessionID
}

// TestACPBackend_CloseSession_DropsEntryKeepsTranscript is the acceptance
// pair ②'s first half: after close the table no longer holds the id, the
// id reads as unknown to the other lookups, and the transcript file is
// still there (close never deletes history).
func TestACPBackend_CloseSession_DropsEntryKeepsTranscript(t *testing.T) {
	b, sidA, sidB := closeProbeBackend(t)
	dirA := b.sessions[sidA].cwd

	// Give the session something durable worth keeping: one real turn
	// (canned upstream → ack) writes the transcript via saveTurn.
	runPrompt(t, b, sidA, "hello")

	if err := b.CloseSession(acp.CloseSessionParams{SessionID: sidA}); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	b.mu.Lock()
	_, still := b.sessions[sidA]
	installed := b.installed
	count := len(b.sessions)
	b.mu.Unlock()
	if still {
		t.Fatalf("session %q is still in the table after close", sidA)
	}
	if count != 1 {
		t.Fatalf("table has %d entries after closing one of two, want 1", count)
	}
	if installed != nil {
		t.Fatalf("closed session is still installed: %+v", installed.id)
	}
	// The other session is untouched.
	if _, ok := b.sessions[sidB]; !ok {
		t.Fatalf("close of %q dropped %q too", sidA, sidB)
	}
	// The transcript survives — close is a memory operation.
	if _, err := b.store.Load(sidA); err != nil {
		t.Fatalf("transcript for %q must survive a close: %v", sidA, err)
	}
	// Unknown ids are refused loudly, not silently accepted.
	if err := b.CloseSession(acp.CloseSessionParams{SessionID: sidA}); err == nil {
		t.Fatal("closing twice must report the id as unknown")
	} else if !strings.Contains(err.Error(), "unknown session") {
		t.Fatalf("second close error = %v, want an 'unknown session' message", err)
	}
	if err := b.CloseSession(acp.CloseSessionParams{SessionID: ""}); err == nil {
		t.Fatal("empty sessionId must be refused")
	}
	_ = dirA
}

// TestACPBackend_ClosedSession_PromptFailsLoud: the acceptance pair ②'s
// second half — a prompt for a closed id gets a clear error naming the
// close, never the pre-P1-2 silent fallback onto the installed session
// (which would run the prompt in the wrong conversation).
func TestACPBackend_ClosedSession_PromptFailsLoud(t *testing.T) {
	b, sidA, sidB := closeProbeBackend(t)
	if err := b.CloseSession(acp.CloseSessionParams{SessionID: sidA}); err != nil {
		t.Fatal(err)
	}

	var frames []acp.SessionUpdate
	_, err := b.Prompt(context.Background(), acp.PromptParams{
		SessionID: sidA,
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "still there?"}},
	}, func(u acp.SessionUpdate) { frames = append(frames, u) })
	if err == nil {
		t.Fatal("prompt on a closed session must fail")
	}
	if !strings.Contains(err.Error(), "was closed") {
		t.Fatalf("error = %v, want it to name the close", err)
	}
	// Still exactly one termination frame, tagged with the refused id.
	if len(frames) != 1 {
		t.Fatalf("frames = %d, want 1 (_seek_turn_stop)", len(frames))
	}
	if frames[0].SessionID != sidA {
		t.Fatalf("frame sessionId = %q, want %q", frames[0].SessionID, sidA)
	}
	// Nothing was re-created, and the OTHER session still runs.
	b.mu.Lock()
	_, back := b.sessions[sidA]
	b.mu.Unlock()
	if back {
		t.Fatalf("the refused prompt resurrected %q", sidA)
	}
	runPrompt(t, b, sidB, "other session")
}

// TestACPBackend_ClosedSession_LoadBringsItBack: a close is not a
// tombstone — session/load of the same id re-reads the transcript, and
// the re-loaded session prompts normally (the closed-id memory is
// cleared by the load, both orders).
func TestACPBackend_ClosedSession_LoadBringsItBack(t *testing.T) {
	b, sidA, _ := closeProbeBackend(t)
	runPrompt(t, b, sidA, "remember this")
	cwd := b.sessions[sidA].cwd

	if err := b.CloseSession(acp.CloseSessionParams{SessionID: sidA}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.LoadSession(acp.LoadSessionParams{SessionID: sidA, Cwd: cwd}, func(acp.SessionUpdate) {}); err != nil {
		t.Fatalf("session/load after close: %v", err)
	}
	if st := b.sessions[sidA]; st == nil {
		t.Fatalf("load did not restore the table entry for %q", sidA)
	}
	if !hasUser(b.sessions[sidA].sess, "remember this") {
		t.Fatalf("history lost across close+load: %q", userTexts(b.sessions[sidA].sess))
	}
	runPrompt(t, b, sidA, "back again")
}

// TestACPBackend_CloseSession_SavesLateConfigPicks: the "存档已完成"
// half. A pick made AFTER the last turn end lives only in memory — close
// writes it before dropping the entry, so a transcript's header keeps the
// session's own lane.
func TestACPBackend_CloseSession_SavesLateConfigPicks(t *testing.T) {
	b, sidA, _ := closeProbeBackend(t)
	runPrompt(t, b, sidA, "turn one")
	if _, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: sidA, ConfigID: "context", Value: "300k"}); err != nil {
		t.Fatalf("set context: %v", err)
	}
	if err := b.CloseSession(acp.CloseSessionParams{SessionID: sidA}); err != nil {
		t.Fatal(err)
	}
	stored, err := b.store.Load(sidA)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if stored.ContextBudget != "300k" {
		t.Fatalf("stored context budget = %q, want 300k (close must save the entry first)", stored.ContextBudget)
	}
}

// TestACPBackend_CloseSession_NeverPromptedSavesNothing: Paseo's model
// probes open a session and close it without a prompt. Those must not
// mint empty transcripts (they would show up in session/list forever).
func TestACPBackend_CloseSession_NeverPromptedSavesNothing(t *testing.T) {
	b, sidA, _ := closeProbeBackend(t)
	if err := b.CloseSession(acp.CloseSessionParams{SessionID: sidA}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.store.Load(sidA); err == nil {
		t.Fatalf("close of a never-prompted session wrote a transcript for %q", sidA)
	}
}

// TestACPBackend_CloseSession_EveryClosedIdLeavesTheTable is the memory
// half of the card, in miniature: N sessions opened and closed leave an
// empty table (no per-session history retained), while the transcripts of
// the ones that ran stay on disk.
func TestACPBackend_CloseSession_EveryClosedIdLeavesTheTable(t *testing.T) {
	b := multiBackend(t, multiSSE(t).URL)
	dir := multiDir(t)
	var ids []string
	for i := 0; i < 6; i++ {
		res, err := b.NewSession(acp.NewSessionParams{Cwd: dir})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, res.SessionID)
	}
	runPrompt(t, b, ids[1], "durable")
	for _, id := range ids {
		if err := b.CloseSession(acp.CloseSessionParams{SessionID: id}); err != nil {
			t.Fatalf("close %q: %v", id, err)
		}
	}
	b.mu.Lock()
	count := len(b.sessions)
	installed := b.installed
	b.mu.Unlock()
	if count != 0 {
		t.Fatalf("table has %d entries after closing all of them, want 0", count)
	}
	if installed != nil {
		t.Fatalf("a closed session is still installed: %q", installed.id)
	}
	if _, err := b.store.Load(ids[1]); err != nil {
		t.Fatalf("the prompted session's transcript must survive: %v", err)
	}
	// And the shared machine holds no copy of the closed histories: the
	// agent's message slice (the biggest of the three copies) is back to
	// just the system prompt, so closing the installed session actually
	// gives the memory back — dropping only the table entry would leave
	// the 144MB class of leak standing.
	if got := len(b.ag.Messages()); got != 1 {
		t.Fatalf("agent history after closing every session = %d messages, want the system prompt alone", got)
	}
}

// TestACPBackend_CloseSession_NextNewNeverReusesClosedID is the
// "never overwrite a transcript" half of the card (path A): after the
// only session is closed the table is empty and installed is nil, so
// the next session/new takes the first branch — that must mint/hand out
// a DIFFERENT id, and the second conversation's turn must leave the
// closed id's transcript byte-for-byte what it was.
func TestACPBackend_CloseSession_NextNewNeverReusesClosedID(t *testing.T) {
	b := multiBackend(t, multiSSE(t).URL)
	dir := multiDir(t)
	res1, err := b.NewSession(acp.NewSessionParams{Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	oldID := res1.SessionID
	runPrompt(t, b, oldID, "first conversation")
	if err := b.CloseSession(acp.CloseSessionParams{SessionID: oldID}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(b.store.Dir(), oldID+".jsonl"))
	if err != nil {
		t.Fatalf("closed session's transcript missing right after close: %v", err)
	}

	res2, err := b.NewSession(acp.NewSessionParams{Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	newID := res2.SessionID
	if newID == oldID {
		t.Fatalf("session/new after close handed out the closed id %q again", oldID)
	}
	runPrompt(t, b, newID, "second conversation")

	after, err := os.ReadFile(filepath.Join(b.store.Dir(), oldID+".jsonl"))
	if err != nil {
		t.Fatalf("closed session's transcript vanished after the new session's turn: %v", err)
	}
	if string(after) != string(before) {
		t.Fatalf("new session's turn rewrote the closed id's transcript:\nbefore: %s\nafter:  %s", before, after)
	}
	old, err := b.store.Load(oldID)
	if err != nil {
		t.Fatalf("load old transcript: %v", err)
	}
	if !hasUser(old, "first conversation") {
		t.Fatalf("closed transcript lost its first user message: %q", userTexts(old))
	}
	if hasUser(old, "second conversation") {
		t.Fatalf("new conversation leaked into the closed transcript: %q", userTexts(old))
	}
	fresh, err := b.store.Load(newID)
	if err != nil {
		t.Fatalf("load new transcript: %v", err)
	}
	if !hasUser(fresh, "second conversation") {
		t.Fatalf("new transcript missing its own turn: %q", userTexts(fresh))
	}
}

// TestACPBackend_CloseSession_BarePromptNeverOverwritesClosedTranscript
// is path B: the installed session is closed, then a prompt arrives with
// an id this process does not know. That bare prompt rides the startup
// state (pre-P1-2 fallback), which after close carries a NEW session id
// — so saveTurn lands in a new file and the closed id's transcript is
// untouched.
func TestACPBackend_CloseSession_BarePromptNeverOverwritesClosedTranscript(t *testing.T) {
	b := multiBackend(t, multiSSE(t).URL)
	dir := multiDir(t)
	res, err := b.NewSession(acp.NewSessionParams{Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	oldID := res.SessionID
	runPrompt(t, b, oldID, "kept forever")
	if err := b.CloseSession(acp.CloseSessionParams{SessionID: oldID}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(b.store.Dir(), oldID+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	runPrompt(t, b, "not-a-known-id", "bare prompt")
	after, err := os.ReadFile(filepath.Join(b.store.Dir(), oldID+".jsonl"))
	if err != nil {
		t.Fatalf("closed transcript vanished after bare prompt: %v", err)
	}
	if string(after) != string(before) {
		t.Fatalf("bare prompt rewrote the closed id's transcript:\nbefore: %s\nafter:  %s", before, after)
	}
	old, err := b.store.Load(oldID)
	if err != nil {
		t.Fatal(err)
	}
	if !hasUser(old, "kept forever") || hasUser(old, "bare prompt") {
		t.Fatalf("closed transcript changed: %q", userTexts(old))
	}
}

// The next conversation shows the default effort, so it must also run at it
// and record it: the closed session's pick lives on in the shared agent.
func TestACPBackend_CloseSession_NextSessionRunsAtTheDefaultEffort(t *testing.T) {
	rec := newRecordingSSE(t)
	b := multiBackend(t, rec.srv.URL)
	b.effortDefault = "max"
	b.ag.SetEffort("max")
	old, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: old.SessionID, ConfigID: "effort", Value: "off"}); err != nil {
		t.Fatal(err)
	}
	runPrompt(t, b, old.SessionID, "quick one")
	if err := b.CloseSession(acp.CloseSessionParams{SessionID: old.SessionID}); err != nil {
		t.Fatal(err)
	}

	next, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := optionByID(next.ConfigOptions, "effort"); o.CurrentValue != "max" {
		t.Fatalf("menu = %q, want the default max", o.CurrentValue)
	}
	runPrompt(t, b, next.SessionID, "hard one")
	if got := reasoningEffortOf(rec.last(t)); got != "max" {
		t.Errorf("request reasoning_effort = %q, want max", got)
	}
	for id, want := range map[string]string{old.SessionID: "", next.SessionID: "max"} {
		saved, err := b.store.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		if saved.Effort != want {
			t.Errorf("transcript %s effort = %q, want %q", id, saved.Effort, want)
		}
	}
}

// A model picked and never used is on the shared agent but not in the slot
// the next conversation starts from: that one must run on the model it shows.
func TestACPBackend_CloseSession_NextSessionRunsOnTheModelItShows(t *testing.T) {
	rec := newRecordingSSE(t)
	b := multiBackend(t, rec.srv.URL)
	old, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetConfigOption(acp.SetConfigOptionParams{SessionID: old.SessionID, ConfigID: "model", Value: "glm:glm-5.3"}); err != nil {
		t.Fatal(err)
	}
	if err := b.CloseSession(acp.CloseSessionParams{SessionID: old.SessionID}); err != nil {
		t.Fatal(err)
	}

	next, err := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := optionByID(next.ConfigOptions, "model"); o.CurrentValue != "deepseek:"+deepseek.ModelV41Flash {
		t.Fatalf("menu = %q, want the launch model", o.CurrentValue)
	}
	if got := b.ag.Model(); got != deepseek.ModelV41Flash {
		t.Fatalf("the agent is on %q, the menu shows %s", got, deepseek.ModelV41Flash)
	}
	runPrompt(t, b, next.SessionID, "hello") // the GLM stub fails any turn
}

// Opening an old conversation to read it and closing it again must not write:
// that would move it to the top of the list, and undo whatever another seek
// process has added to it since.
func TestACPBackend_CloseSession_ViewingWritesNothing(t *testing.T) {
	b, sid, _ := closeProbeBackend(t)
	runPrompt(t, b, sid, "hello")
	if err := b.CloseSession(acp.CloseSessionParams{SessionID: sid}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.LoadSession(acp.LoadSessionParams{SessionID: sid, Cwd: multiDir(t)}, func(acp.SessionUpdate) {}); err != nil {
		t.Fatal(err)
	}
	other, err := b.store.Load(sid)
	if err != nil {
		t.Fatal(err)
	}
	other.Messages = append(other.Messages,
		deepseek.Message{Role: deepseek.RoleUser, Content: "from the terminal"},
		deepseek.Message{Role: deepseek.RoleAssistant, Content: "ok"})
	if err := b.store.Save(other); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(b.store.Dir(), sid+".jsonl")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.CloseSession(acp.CloseSessionParams{SessionID: sid}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("closing rewrote the transcript:\nbefore: %s\nafter:  %s", before, after)
	}
}

// A turn whose save failed exists only in memory. Close writes it when it can
// and keeps the session when it cannot.
func TestACPBackend_CloseSession_NeverDropsAnUnsavedTurn(t *testing.T) {
	b, sid, _ := closeProbeBackend(t)
	runPrompt(t, b, sid, "first")
	path := filepath.Join(b.store.Dir(), sid+".jsonl")
	// A non-empty directory in the file's place: every save fails, on any OS.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	runPrompt(t, b, sid, "second")
	if err := b.CloseSession(acp.CloseSessionParams{SessionID: sid}); err == nil {
		t.Fatal("close dropped a turn it could not save")
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := b.CloseSession(acp.CloseSessionParams{SessionID: sid}); err != nil {
		t.Fatalf("close after the disk came back: %v", err)
	}
	saved, err := b.store.Load(sid)
	if err != nil {
		t.Fatal(err)
	}
	if !hasUser(saved, "first") || !hasUser(saved, "second") {
		t.Fatalf("saved turns = %q", userTexts(saved))
	}
}

// TestACPBackend_Initialize_AdvertisesClose: the capability is on when a
// store exists and absent under --no-save, exactly like list.
func TestACPBackend_Initialize_AdvertisesClose(t *testing.T) {
	b, _ := loadTestBackend(t)
	caps := b.Initialize(acp.InitializeParams{ProtocolVersion: 1}).AgentCapabilities
	if caps.SessionCapabilities == nil || caps.SessionCapabilities.Close == nil {
		t.Fatalf("sessionCapabilities.close must be advertised with a store: %+v", caps.SessionCapabilities)
	}
	b.store = nil
	caps = b.Initialize(acp.InitializeParams{ProtocolVersion: 1}).AgentCapabilities
	if caps.SessionCapabilities != nil {
		t.Fatalf("sessionCapabilities must not be advertised without a store: %+v", caps.SessionCapabilities)
	}
}
