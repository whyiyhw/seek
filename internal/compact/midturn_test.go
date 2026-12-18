package compact

import (
	"reflect"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/internal/tools/plan"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

func newLive() *session.Session { return session.New("m", "/tmp", "sys", false, false) }

func tcall(id, name, args string) deepseek.ToolCall {
	return deepseek.ToolCall{ID: id, Type: "function", Function: deepseek.ToolCallFunc{Name: name, Arguments: args}}
}

func asst(reasoning string, calls ...deepseek.ToolCall) deepseek.Message {
	return deepseek.Message{Role: deepseek.RoleAssistant, ReasoningContent: reasoning, ToolCalls: calls}
}

func toolRes(id, name, content string) deepseek.Message {
	return deepseek.Message{Role: deepseek.RoleTool, ToolCallID: id, Name: name, Content: content}
}

func toolImage(callID string) deepseek.Message {
	return deepseek.Message{Role: deepseek.RoleUser, Content: "[image: /p/a.png — from read " + callID + ", attached natively · 1x1 · 3 bytes]"}
}

// planHistory: a propose approved, step 1 started, unrelated work, then the
// tail round (step 1 completed + a read with an image).
func planHistory() []deepseek.Message {
	return []deepseek.Message{
		{Role: deepseek.RoleSystem, Content: "sys"},
		{Role: deepseek.RoleUser, Content: "build it"},
		asst("think-propose", tcall("p1", "propose", `{"steps":["one","two"]}`), tcall("r0", "read", `{"path":"x"}`)),
		toolRes("p1", "propose", "[plan: approved] (auto-approve-per-step) go"),
		toolRes("r0", "read", "x body"),
		asst("think-start", tcall("s1", "plan", `{"action":"start","index":1}`)),
		toolRes("s1", "plan", "step 1 started"),
		asst("think-grep", tcall("g1", "grep", `{"pattern":"y"}`)),
		toolRes("g1", "grep", "y hits"),
		asst("think-tail", tcall("c1", "plan", `{"action":"complete","index":1}`), tcall("r1", "read", `{"path":"a.png"}`)),
		toolRes("c1", "plan", "step 1 completed"),
		toolRes("r1", "read", "image attached"),
		toolImage("r1"),
	}
}

const planTailFrom = 9

func TestInPlaceMidTurn_ShapeArchiveAndPlanState(t *testing.T) {
	store := testStore(t)
	live := newLive()
	full := planHistory()
	ag := &fakeHistory{msgs: full}
	cont := MidTurnContinue("build it", " [mode]")

	archive, err := InPlaceMidTurn(live, store, ag, "SUMMARY", cont, planTailFrom)
	if err != nil {
		t.Fatalf("InPlaceMidTurn: %v", err)
	}

	// Archive on disk holds every message, including the tail round.
	got, err := store.Load(archive.ID)
	if err != nil {
		t.Fatalf("load archive: %v", err)
	}
	if !reflect.DeepEqual(got.Messages, full) {
		t.Fatalf("archive lost history: %d msgs, want %d", len(got.Messages), len(full))
	}
	if live.ParentID != archive.ID {
		t.Fatalf("live.ParentID = %q, want archive %q", live.ParentID, archive.ID)
	}
	if len(ag.resets) != 1 {
		t.Fatalf("resets = %d, want 1", len(ag.resets))
	}

	// Layout: summary turn, plan carry, ack, continuation, tail — the carry
	// inside the finished bootstrap turn, before the last user message.
	h := ag.msgs
	boot := Bootstrap("SUMMARY")
	want := []deepseek.Message{boot[0]}
	want = append(want, full[2:5]...) // propose batch (with the read riding along)
	want = append(want, full[5:7]...) // plan(start) batch
	want = append(want, boot[1], cont)
	want = append(want, full[planTailFrom:]...)
	if !reflect.DeepEqual(h, want) {
		for i, m := range h {
			t.Logf("got[%d] %s %q calls=%d", i, m.Role, m.Content, len(m.ToolCalls))
		}
		t.Fatalf("compacted layout mismatch: %d msgs, want %d", len(h), len(want))
	}
	// The unrelated grep round was summarised away, not carried.
	for _, m := range h {
		if m.ToolCallID == "g1" {
			t.Fatal("non-plan batch was carried")
		}
	}
	// Reasoning on the replayed tool-call turn survives (DeepSeek V4 400s without it).
	if h[len(h)-4].ReasoningContent != "think-tail" {
		t.Fatalf("tail reasoning = %q, want think-tail", h[len(h)-4].ReasoningContent)
	}

	// Folded plan state is identical before and after.
	s1, c1, b1 := plan.ReconstructFromTranscript(full)
	s2, c2, b2 := plan.ReconstructFromTranscript(h)
	if !reflect.DeepEqual(s1, s2) || c1 != c2 || b1 != b2 {
		t.Fatalf("plan state changed: before %v/%d/%v after %v/%d/%v", s1, c1, b1, s2, c2, b2)
	}
	if !b2 {
		t.Fatal("approval mode (auto-approve-per-step) lost")
	}
	assertNoDuplicateCallIDs(t, h)
}

// The approval itself inside the tail: carried from the history BEFORE the
// tail only, so nothing appears twice.
func TestInPlaceMidTurn_ApprovalInTailNotDuplicated(t *testing.T) {
	store := testStore(t)
	full := planHistory()[:5] // sys, user, propose batch
	ag := &fakeHistory{msgs: full}
	if _, err := InPlaceMidTurn(newLive(), store, ag, "S", MidTurnContinue("x", ""), 2); err != nil {
		t.Fatalf("InPlaceMidTurn: %v", err)
	}
	assertNoDuplicateCallIDs(t, ag.msgs)
	s1, _, _ := plan.ReconstructFromTranscript(full)
	s2, _, _ := plan.ReconstructFromTranscript(ag.msgs)
	if !reflect.DeepEqual(s1, s2) || len(s2) != 2 {
		t.Fatalf("plan steps before %v after %v", s1, s2)
	}
}

func assertNoDuplicateCallIDs(t *testing.T, msgs []deepseek.Message) {
	t.Helper()
	seen := map[string]bool{}
	for _, m := range msgs {
		for _, tc := range m.ToolCalls {
			if seen[tc.ID] {
				t.Fatalf("tool_call id %q appears twice", tc.ID)
			}
			seen[tc.ID] = true
		}
	}
}

func TestInPlaceMidTurn_NoTail(t *testing.T) {
	store := testStore(t)
	ag := &fakeHistory{msgs: fullHistory()}
	cont := MidTurnContinue("q", "")
	if _, err := InPlaceMidTurn(newLive(), store, ag, "S", cont, -1); err != nil {
		t.Fatalf("InPlaceMidTurn: %v", err)
	}
	want := append(Bootstrap("S"), cont)
	if !reflect.DeepEqual(ag.msgs, want) {
		t.Fatalf("no-tail layout = %+v", ag.msgs)
	}
}

// A tail index that would strand tool results (or is out of range) is
// refused before any write: no archive, no reset.
func TestInPlaceMidTurn_BadTailRefusedBeforeWrites(t *testing.T) {
	for _, idx := range []int{10, 11, 12, 99} { // tool, tool, image, out of range
		store := testStore(t)
		ag := &fakeHistory{msgs: planHistory()}
		if _, err := InPlaceMidTurn(newLive(), store, ag, "S", MidTurnContinue("", ""), idx); err == nil {
			t.Fatalf("tailFrom %d: want error", idx)
		}
		if len(ag.resets) != 0 {
			t.Fatalf("tailFrom %d: agent was reset", idx)
		}
		if metas, _, _ := store.List(); len(metas) != 0 {
			t.Fatalf("tailFrom %d: %d sessions written", idx, len(metas))
		}
	}
}

func TestInPlaceMidTurn_ArchiveSaveFailureAborts(t *testing.T) {
	store := testStore(t)
	restore := blockStore(t, store.Dir())
	ag := &fakeHistory{msgs: planHistory()}
	archive, err := InPlaceMidTurn(newLive(), store, ag, "S", MidTurnContinue("", ""), planTailFrom)
	restore()
	if err == nil || archive != nil {
		t.Fatalf("archive=%v err=%v, want nil + error", archive, err)
	}
	if len(ag.resets) != 0 {
		t.Fatal("agent reset although the archive never landed")
	}
}

func TestInPlaceMidTurn_BlankSummaryRefused(t *testing.T) {
	ag := &fakeHistory{msgs: planHistory()}
	if _, err := InPlaceMidTurn(newLive(), testStore(t), ag, "  \n", MidTurnContinue("", ""), planTailFrom); err != ErrEmptySummary {
		t.Fatalf("err = %v, want ErrEmptySummary", err)
	}
	if len(ag.resets) != 0 {
		t.Fatal("agent reset onto a blank summary")
	}
}

func TestMidTurnContinue_MachineWrittenAndCapped(t *testing.T) {
	m := MidTurnContinue("do the thing", " [reminder]")
	if k := agent.MachineUserKind(m); k != agent.MachineCompactMidTurn {
		t.Fatalf("kind = %q, want %q", k, agent.MachineCompactMidTurn)
	}
	if !strings.Contains(m.Content, "do the thing") || !strings.HasSuffix(m.Content, " [reminder]") {
		t.Fatalf("content = %q", m.Content)
	}
	big := strings.Repeat("界", midTurnRequestCap) // 3 bytes/rune: well over the cap
	c := MidTurnContinue(big, "").Content
	if !strings.Contains(c, midTurnTruncMarker) {
		t.Fatal("oversized request not capped")
	}
	if !strings.Contains(c, strings.Repeat("界", 10)) || strings.Contains(c, "�") {
		t.Fatal("cap split a rune or dropped the head")
	}
	if k := agent.MachineUserKind(MidTurnContinue("", "")); k != agent.MachineCompactMidTurn {
		t.Fatalf("empty-request kind = %q", k)
	}
}

// Gemini numbers tool calls per turn, so "gemini_0" recurs all through a
// session. The plan carry must still pick only the approval's and the
// plan calls' own batches — by position, not by a global id match.
func TestMidTurnCarry_RepeatingCallIDs(t *testing.T) {
	g := func(name, args string) deepseek.Message { return asst("", tcall("gemini_0", name, args)) }
	msgs := []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "build it"},
		g("read", `{"path":"a"}`), toolRes("gemini_0", "read", "a body"),
		g("propose", `{"steps":["one"]}`), toolRes("gemini_0", "propose", "[plan: approved] go"),
		g("read", `{"path":"b"}`), toolRes("gemini_0", "read", "b body"),
		g("plan", `{"action":"start","index":1}`), toolRes("gemini_0", "plan", "step 1 started"),
		g("bash", `{"command":"ls"}`), toolRes("gemini_0", "bash", "files"),
	}
	carry := MidTurnCarry(msgs)
	var names []string
	for _, m := range carry {
		if m.Role == deepseek.RoleAssistant {
			names = append(names, m.ToolCalls[0].Function.Name)
		}
	}
	if strings.Join(names, ",") != "propose,plan" {
		t.Fatalf("carried batches = %v, want only propose,plan", names)
	}
	steps, cur, _ := plan.ReconstructFromTranscript(msgs)
	steps2, cur2, _ := plan.ReconstructFromTranscript(append([]deepseek.Message{msgs[0]}, carry...))
	if len(steps) != len(steps2) || cur != cur2 {
		t.Fatalf("plan state changed: %v/%d vs %v/%d", steps, cur, steps2, cur2)
	}
}
