package main

// The ACP lane's in-band "/compact" verb (card c_bhoej5, acp_compact_cmd.go).
//
// Why these cases and not a happy path: the bug was that the lane ADVised a
// command it could not run. So the tests pin (a) that the verb really runs the
// same synchronous in-place compaction the turn-end trigger runs and costs no
// model turn, and (b) every state in which it must refuse — no history, a
// compaction already in flight, and a prompt arriving mid-turn — because a
// refusal that silently did nothing would be the original complaint one shape
// over (a command that looks available but answers nothing).
//
// In-process against the REAL acpBackend (agent + fake upstream + session
// store), like acp_compact_test.go; the mid-turn case rides acp_inject_test.go's
// blocking upstream.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/compact"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// TestACPSlashCommand pins the parser both the builtin verb and the skill
// commands use: a path must stay a path, and a longer word must not match.
func TestACPSlashCommand(t *testing.T) {
	cases := []struct {
		in   string
		name string
		ok   bool
	}{
		{"/compact", "compact", true},
		{"/compact now", "compact", true}, // space-terminated: the name, rest discarded
		{"/compacted", "compacted", true}, // parsed; matched by name, so no builtin hit
		{"/Users/me/x.go explain", "Users/me/x.go", true},
		{"please /compact", "", false},
		{"/", "", false},
		{"/ now", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		got, _, ok := acpSlashCommand(c.in)
		if ok != c.ok {
			t.Fatalf("acpSlashCommand(%q) ok = %v, want %v", c.in, ok, c.ok)
		}
		if c.name != "" && got != c.name {
			t.Fatalf("acpSlashCommand(%q) name = %q, want %q", c.in, got, c.name)
		}
	}
}

// TestACPBuiltinCommand: exactly "/compact" (bare or followed by whitespace)
// is a builtin verb; a path, another word, or a longer name is not.
func TestACPBuiltinCommand(t *testing.T) {
	yes := []string{"/compact", "/compact\n", "/compact extra words"}
	no := []string{"/compacted", "/Compacts", "/Users/me/compact", "compact", "/clear", ""}
	for _, s := range yes {
		if !acpBuiltinCommand(s) {
			t.Errorf("acpBuiltinCommand(%q) = false, want true", s)
		}
	}
	for _, s := range no {
		if acpBuiltinCommand(s) {
			t.Errorf("acpBuiltinCommand(%q) = true, want false", s)
		}
	}
}

// TestACPCompactVerb_RunsInPlaceWithNoModelTurn is the card's acceptance ①:
// "/compact" sent as a session/prompt runs the compaction once and produces
// NO model request — the upstream sees only the summariser call. The
// conversation keeps the id the client already holds.
func TestACPCompactVerb_RunsInPlaceWithNoModelTurn(t *testing.T) {
	up := newCompactUpstream(t)
	b, sid := compactBackend(t, up, 0) // auto trigger OFF: only the verb can fire
	rec := &compactRec{}

	promptRec(context.Background(), t, b, sid, "hello", rec) // one model turn, no compaction
	if got := up.summaries.Load(); got != 0 {
		t.Fatalf("auto trigger off but %d summaries ran", got)
	}
	turnsBefore := up.turns.Load()

	before := transcripts(t, b)
	if res := promptRec(context.Background(), t, b, sid, "/compact", rec); res.StopReason != acp.StopEndTurn {
		t.Fatalf("stopReason = %q, want end_turn", res.StopReason)
	}
	if got := up.summaries.Load(); got != 1 {
		t.Fatalf("summariser called %d times, want 1", got)
	}
	// No model turn: the upstream's STREAMING hit count must not move.
	if got := up.turns.Load(); got != turnsBefore {
		t.Fatalf("model turns %d → %d: /compact must not cost a turn", turnsBefore, got)
	}
	// …and the transcript is the bootstrap pair, not a new exchange.
	live, err := b.store.Load(sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(live.Messages) != 2 || !strings.HasPrefix(live.Messages[0].Content, compact.BootstrapUserPrefix) {
		t.Fatalf("live transcript = %+v, want the bootstrap pair (compacted, no turn)", live.Messages)
	}
	if live.ID != sid || live.ParentID == "" {
		t.Fatalf("id=%q parent=%q, want the SAME id and an archive", live.ID, live.ParentID)
	}
	if transcripts(t, b) != before+1 {
		t.Fatalf("transcripts = %d, want the archive added to %d", transcripts(t, b), before)
	}
	archive, err := b.store.Load(live.ParentID)
	if err != nil {
		t.Fatalf("load archive: %v", err)
	}
	if !hasUser(archive, "hello") {
		t.Fatalf("archive lost the history: %v", userTexts(archive))
	}
	for _, want := range []string{"Compacting this conversation", "Context compacted"} {
		if !hasNotice(rec, want) {
			t.Fatalf("notices = %q, want one starting %q", rec.notices(), want)
		}
	}
	// The manual wording must not tell the reader a threshold fired.
	if noticeContains(rec, "auto-compact at") {
		t.Fatalf("manual compaction reused the auto wording: %q", rec.notices())
	}
}

// TestACPCompactVerb_NoHistoryRefused: [system, maybe one user msg] has nothing
// to summarise; the verb answers instead of paying for a summariser call.
func TestACPCompactVerb_NoHistoryRefused(t *testing.T) {
	cases := []struct {
		name string
		msgs []deepseek.Message
	}{
		{"empty", nil},
		{"system only", []deepseek.Message{{Role: deepseek.RoleSystem, Content: "sys"}}},
		{"one user message", []deepseek.Message{
			{Role: deepseek.RoleSystem, Content: "sys"},
			{Role: deepseek.RoleUser, Content: "hi"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			up := newCompactUpstream(t)
			b, sid := compactBackend(t, up, 0)
			b.ag.Reset(c.msgs)
			rec := &compactRec{}
			if res := promptRec(context.Background(), t, b, sid, "/compact", rec); res.StopReason != acp.StopEndTurn {
				t.Fatalf("stopReason = %q, want end_turn (a refusal is an answer, not a failed turn)", res.StopReason)
			}
			if n := up.summaries.Load(); n != 0 {
				t.Fatalf("summariser called %d times over a short history", n)
			}
			if !noticeContains(rec, "already short") {
				t.Fatalf("notices = %q, want the short-history refusal", rec.notices())
			}
			// The refused verb wrote nothing at all — not even a transcript
			// (no turn ran, and no compaction ran).
			if n := transcripts(t, b); n != 0 {
				t.Fatalf("%d transcripts written by a refused /compact", n)
			}
		})
	}
}

// TestACPCompactVerb_AlreadyCompactingRefused pins the in-flight state: a
// second compaction over the same history would summarise it twice and race
// the two resets (the TUI's `compacting` latch exists for exactly this race).
func TestACPCompactVerb_AlreadyCompactingRefused(t *testing.T) {
	up := newCompactUpstream(t)
	up.mode.Store("gate") // hold the summary open so the state is real, not simulated
	b, sid := compactBackend(t, up, 0)
	promptRec(context.Background(), t, b, sid, "hello", &compactRec{}) // a real turn, so there is history

	done := make(chan struct{})
	go func() {
		defer close(done)
		// Raw Prompt (promptRec Fatal's, which is illegal off the test
		// goroutine): the first compaction is held open by the gate mode.
		_, _ = b.Prompt(context.Background(), acp.PromptParams{
			SessionID: sid,
			Prompt:    []acp.ContentBlock{{Type: "text", Text: "/compact"}},
		}, func(acp.SessionUpdate) {})
	}()
	select {
	case <-up.summarised:
	case <-time.After(10 * time.Second):
		t.Fatal("first /compact never reached the summariser")
	}
	// Second prompt: the transport would reject a same-session prompt mid-turn,
	// but the lane's own gate is what the card asks to pin (the state exists
	// whether or not the transport got there first) — call the verb path
	// directly, as Prompt does under the gate.
	if !b.isCompacting() {
		t.Fatal("compacting latch not set while the summariser is in flight")
	}
	notice := &compactRec{}
	detail := b.runCompactCommand(context.Background(), sid, nil, nil, notice.send)
	if !strings.Contains(detail, "already running") {
		t.Fatalf("frame detail = %q, want the already-running refusal", detail)
	}
	if !noticeContains(notice, "already running") {
		t.Fatalf("notices = %q, want the already-running refusal", notice.notices())
	}
	if n := up.summaries.Load(); n != 1 {
		t.Fatalf("summariser called %d times, want 1 (the second attempt must not start)", n)
	}
	// The transport-road too: a "/compact" arriving while the gate is held
	// reaches PromptDuringTurn, whose isCompacting branch must decline it
	// loudly (error + visible notice) and start no second summariser.
	mid := &compactRec{}
	if _, err := b.PromptDuringTurn(context.Background(), acp.PromptParams{
		SessionID: sid,
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "/compact"}},
	}, mid.send); err == nil {
		t.Fatal("mid-turn /compact during a running compaction must be declined")
	}
	if !noticeContains(mid, "already running") {
		t.Fatalf("mid-turn notices = %q, want the already-running refusal", mid.notices())
	}
	if frames := stopFrames(mid.snapshot()); len(frames) != 0 {
		t.Fatalf("mid-turn termination frames = %+v, want none (nothing was injected)", frames)
	}
	if n := up.summaries.Load(); n != 1 {
		t.Fatalf("summariser called %d times after the mid-turn attempt, want 1", n)
	}
	close(up.release)
	<-done
	if b.isCompacting() {
		t.Fatal("compacting latch still set after the compaction returned")
	}
}

// TestACPCompactVerb_CancelDuringSummaryAnswersCancelled pins the cancel
// road of a between-turns "/compact": session/cancel (or a driver deadline)
// while the summariser is in flight must answer the SAME verdict the ordinary
// turn and the auto trigger give — response cancelled, frame cancelled
// (silent_timeout for a deadline), detail never saying "failed" — and must
// leave the session, the agent history and the compacting latch untouched.
func TestACPCompactVerb_CancelDuringSummaryAnswersCancelled(t *testing.T) {
	cases := []struct {
		name      string
		deadline  bool
		wantFrame string
		wantIn    string
	}{
		{"client cancel", false, acp.FrameStopCancelled, "cancelled"},
		{"driver deadline", true, acp.FrameStopSilentTimeout, "out of time"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			up := newCompactUpstream(t)
			up.mode.Store("gate") // hold the summary open so the cancel lands mid-flight
			b, sid := compactBackend(t, up, 0)
			promptRec(context.Background(), t, b, sid, "hello", &compactRec{})
			before, err := b.store.Load(sid)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if c.deadline {
				ctx, cancel = context.WithTimeout(context.Background(), 150*time.Millisecond)
				defer cancel()
			}
			rec := &compactRec{}
			done := make(chan acp.PromptResult, 1)
			go func() {
				res, _ := b.Prompt(ctx, acp.PromptParams{
					SessionID: sid,
					Prompt:    []acp.ContentBlock{{Type: "text", Text: "/compact"}},
				}, rec.send)
				done <- res
			}()
			select {
			case <-up.summarised:
			case <-time.After(10 * time.Second):
				t.Fatal("the /compact summariser never started")
			}
			if !b.isCompacting() {
				t.Fatal("compacting latch not set while the summariser is in flight")
			}
			if !c.deadline {
				cancel()
			}
			var res acp.PromptResult
			select {
			case res = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("/compact never returned after the context died")
			}
			if res.StopReason != acp.StopCancelled {
				t.Fatalf("stopReason = %q, want cancelled", res.StopReason)
			}
			frames := stopFrames(rec.snapshot())
			if len(frames) != 1 || frames[0].StopReason != c.wantFrame {
				t.Fatalf("termination frames = %+v, want one %s", frames, c.wantFrame)
			}
			if !strings.Contains(frames[0].Detail, c.wantIn) || strings.Contains(frames[0].Detail, "failed") {
				t.Fatalf("frame detail = %q, want it to say %q and not \"failed\"", frames[0].Detail, c.wantIn)
			}
			if noticeContains(rec, "Compaction failed") || noticeContains(rec, "failed") {
				t.Fatalf("notices = %q, a cancelled compaction must not report failure", rec.notices())
			}
			if b.isCompacting() {
				t.Fatal("compacting latch still set after the cancelled compaction returned")
			}
			// Session and history untouched: no archive, no bootstrap pair.
			got, err := b.store.Load(sid)
			if err != nil {
				t.Fatal(err)
			}
			if got.ParentID != "" || !hasUser(got, "hello") || len(got.Messages) != len(before.Messages) {
				t.Fatalf("cancelled /compact rewrote the session: parent=%q messages=%d (was %d)", got.ParentID, len(got.Messages), len(before.Messages))
			}
			if n := transcripts(t, b); n != 1 {
				t.Fatalf("%d transcripts, want 1 (no archive written)", n)
			}
			msgs := b.ag.Messages()
			if len(msgs) < 2 || strings.HasPrefix(msgs[1].Content, compact.BootstrapUserPrefix) {
				t.Fatal("agent history was reset by a cancelled /compact")
			}
		})
	}
}

// TestACPCompactVerb_MidTurnDeclined pins the third state the card names: a
// "/compact" arriving while a turn is in flight. It must (a) decline with an
// error (so the transport answers its between-turns rejection rather than
// pretending it injected text), (b) send the visible reason, and (c) leave the
// running turn untouched — no summariser call.
func TestACPCompactVerb_MidTurnDeclined(t *testing.T) {
	srv := newBlockingSSE(t)
	b := injectBackend(t, srv.srv.URL)
	ns, nsErr := b.NewSession(acp.NewSessionParams{Cwd: multiDir(t)})
	if nsErr != nil {
		t.Fatalf("session/new: %v", nsErr)
	}
	sid := ns.SessionID

	var turns updateCollector
	go func() {
		_, _ = b.Prompt(context.Background(), acp.PromptParams{
			SessionID: sid,
			Prompt:    []acp.ContentBlock{{Type: "text", Text: "busy"}},
		}, turns.send)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		srv.mu.Lock()
		hits := srv.hits
		srv.mu.Unlock()
		if hits > 0 {
			break
		}
		if time.Now().After(deadline) {
			srv.open()
			t.Fatal("the running turn never reached the upstream")
		}
		time.Sleep(5 * time.Millisecond)
	}

	injected := &updateCollector{}
	_, err := b.PromptDuringTurn(context.Background(), acp.PromptParams{
		SessionID: sid,
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "/compact"}},
	}, injected.send)
	if err == nil {
		t.Fatal("mid-turn /compact must be declined, not injected into the running turn")
	}
	ups := injected.snapshot()
	if frames := stopFrames(ups); len(frames) != 0 {
		t.Fatalf("termination frames = %+v, want none (nothing was injected)", frames)
	}
	var texts []string
	for _, u := range ups {
		m, ok := u.Update.(map[string]any)
		if !ok || m["sessionUpdate"] != "agent_message_chunk" {
			continue
		}
		texts = append(texts, m["content"].(map[string]any)["text"].(string))
	}
	if len(texts) != 1 || !strings.Contains(texts[0], "after the turn finishes") {
		t.Fatalf("mid-turn refusal notices = %q, want one telling the user to retry after the turn", texts)
	}
	// No summariser was paid for by the declined prompt (injectBackend has no
	// store, so "nothing was rewritten" is structural: compactNow refuses
	// without one — this test's subject is the decline, not the store gate).
	if b.store != nil || b.sess != nil {
		t.Fatal("fixture drift: this case is built on the store-less lane")
	}
	srv.open()
}

// TestACPCompactVerb_AttachmentsRefused: a "/compact" carrying an image or a
// document is refused rather than having them silently dropped — a verb on a
// transcript has nowhere to put them.
func TestACPCompactVerb_AttachmentsRefused(t *testing.T) {
	up := newCompactUpstream(t)
	b, sid := compactBackend(t, up, 0)
	promptRec(context.Background(), t, b, sid, "hello", &compactRec{}) // history to compact

	img := []deepseek.ImagePart{{Asset: "asset-1"}}
	rec := &compactRec{}
	detail := b.runCompactCommand(context.Background(), sid, img, nil, rec.send)
	if !strings.Contains(detail, "attachments") {
		t.Fatalf("frame detail = %q, want the attachment refusal", detail)
	}
	if !noticeContains(rec, "takes no attachments") {
		t.Fatalf("notices = %q, want the attachment refusal", rec.notices())
	}
	if n := up.summaries.Load(); n != 0 {
		t.Fatalf("summariser called %d times for an attachment-laden /compact", n)
	}
}

// TestACPCompactVerb_NoStoreRefused: --no-save has no archive, so rewriting
// the history would destroy the only copy (the same gate maybeAutoCompact
// applies to the automatic trigger).
func TestACPCompactVerb_NoStoreRefused(t *testing.T) {
	up := newCompactUpstream(t)
	b := multiBackend(t, up.URL)
	b.sess, b.store = nil, nil
	b.ag.Reset([]deepseek.Message{
		{Role: deepseek.RoleSystem, Content: "sys"},
		{Role: deepseek.RoleUser, Content: "a"},
		{Role: deepseek.RoleAssistant, Content: "b"},
		{Role: deepseek.RoleUser, Content: "c"},
	})
	rec := &compactRec{}
	detail := b.runCompactCommand(context.Background(), "any", nil, nil, rec.send)
	if !strings.Contains(detail, "session store") {
		t.Fatalf("frame detail = %q, want the no-store refusal", detail)
	}
	if !noticeContains(rec, "without a session store") {
		t.Fatalf("notices = %q, want the no-store refusal", rec.notices())
	}
	if n := up.summaries.Load(); n != 0 {
		t.Fatalf("summariser called %d times under --no-save", n)
	}
	if len(b.ag.Messages()) != 4 {
		t.Fatalf("history rewritten under --no-save: %d messages", len(b.ag.Messages()))
	}
}

// TestACPCompactVerb_SummariserFailureReports: the verb's failure path must
// say so on the wire AND leave the session untouched (compactNow already
// reports; this pins the manual wording instead of the auto one).
func TestACPCompactVerb_SummariserFailureReports(t *testing.T) {
	up := newCompactUpstream(t)
	up.mode.Store("fail")
	b, sid := compactBackend(t, up, 0)
	promptRec(context.Background(), t, b, sid, "hello", &compactRec{})

	rec := &compactRec{}
	detail := b.runCompactCommand(context.Background(), sid, nil, nil, rec.send)
	if !strings.Contains(detail, "compaction failed") {
		t.Fatalf("frame detail = %q, want the failure reported", detail)
	}
	if !noticeContains(rec, "Compaction failed") {
		t.Fatalf("notices = %q, want the manual failure notice", rec.notices())
	}
	if noticeContains(rec, "Auto-compact failed") {
		t.Fatalf("manual failure reused the auto wording: %q", rec.notices())
	}
	live, err := b.store.Load(sid)
	if err != nil {
		t.Fatal(err)
	}
	if live.ParentID != "" || !hasUser(live, "hello") {
		t.Fatalf("failed verb rewrote the session: parent=%q", live.ParentID)
	}
}

// TestACPCompactVerbE2E_RealBinary is the card's acceptance ① through the
// REAL binary: "/compact" arrives as an ordinary session/prompt, the lane
// compacts in place and makes NO model turn — the fake upstream sees its
// streaming (agent-turn) counter hold still while the summariser counter
// advances. SEEK_ACP_LOG is on, so the run also leaves the protocol trace the
// field investigation reads.
func TestACPCompactVerbE2E_RealBinary(t *testing.T) {
	workDir := t.TempDir()
	up := newCompactUpstream(t)
	logPath := filepath.Join(t.TempDir(), "acp-trace.log")
	c := startACPChild(t, up.URL, workDir, "SEEK_ACP_LOG="+logPath)
	t.Cleanup(func() {
		if b, err := os.ReadFile(logPath); err == nil {
			t.Logf("SEEK_ACP_LOG %s:\n%s", logPath, b)
		}
	})
	sid := c.handshake(t, workDir)

	// Turn 1: a real model turn, so the session has history worth compacting.
	turnsAfterFirst := func() int32 {
		c.rpc(t, 3, "session/prompt", map[string]any{
			"sessionId": sid,
			"prompt":    []map[string]string{{"type": "text", "text": "hello"}},
		})
		if reason := c.awaitTurnEnd(t); reason != "end_turn" {
			t.Fatalf("first turn stopReason = %q, want end_turn", reason)
		}
		return up.turns.Load()
	}()
	if turnsAfterFirst == 0 {
		t.Fatal("the first turn made no model request — the fixture is not exercising the lane")
	}

	// Turn 2: the verb. It must reach the summariser and no model turn.
	// Frames are collected as they arrive rather than scanned past: the
	// compaction notices and the termination frame come BEFORE the response,
	// and a wait that dropped non-matching frames would lose the evidence.
	c.rpc(t, 4, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []map[string]string{{"type": "text", "text": "/compact"}},
	})
	var (
		sawNotice  bool
		stopDetail string
		res        string
	)
	deadline := time.After(90 * time.Second)
	for res == "" {
		select {
		case fr, ok := <-c.frames:
			if !ok {
				t.Fatalf("stdout closed before the /compact response\nstderr:\n%s", c.stderrText())
			}
			params := string(fr["params"])
			if strings.Contains(params, "Compacting this conversation") {
				sawNotice = true
			}
			if strings.Contains(params, "_seek_turn_stop") {
				stopDetail = params
			}
			if rawEq(fr["id"], "4") {
				var out struct {
					StopReason string `json:"stopReason"`
				}
				if err := json.Unmarshal(fr["result"], &out); err != nil {
					t.Fatalf("prompt response = %s (%v)", fr["result"], err)
				}
				res = out.StopReason
			}
		case <-deadline:
			t.Fatalf("no /compact response within 90s\nstderr:\n%s", c.stderrText())
		}
	}
	if res != "end_turn" {
		t.Fatalf("stopReason = %q, want end_turn", res)
	}
	if got := up.turns.Load(); got != turnsAfterFirst {
		t.Fatalf("model turns %d → %d: /compact must not cost a model call", turnsAfterFirst, got)
	}
	if got := up.summaries.Load(); got != 1 {
		t.Fatalf("summariser called %d times, want 1", got)
	}
	if !sawNotice {
		t.Fatal("no compaction notice reached the client")
	}
	if !strings.Contains(stopDetail, "compacted in place") {
		t.Fatalf("termination frame = %q, want it to say the compaction ran in place", stopDetail)
	}
	// The conversation kept its id and now continues from the summary pair
	// (read straight off the child's store under the hermetic SEEK_HOME).
	sess := loadSession(t, workDir, sid)
	if sess.ID != sid || sess.ParentID == "" {
		t.Fatalf("session id=%q parent=%q, want the same id plus an archive", sess.ID, sess.ParentID)
	}
	if len(sess.Messages) != 2 || !strings.HasPrefix(sess.Messages[0].Content, compact.BootstrapUserPrefix) {
		t.Fatalf("live transcript = %+v, want the bootstrap pair", sess.Messages)
	}
	if archive := loadSession(t, workDir, sess.ParentID); !hasUser(archive, "hello") {
		t.Fatalf("archive lost the pre-compact history: %v", userTexts(archive))
	}
	if up.summaries.Load() != 1 {
		t.Fatalf("summariser ran %d times, want exactly 1 (no double compaction)", up.summaries.Load())
	}
}
