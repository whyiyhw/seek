package agent

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/whyiyhw/seek/pkg/deepseek"
	"github.com/whyiyhw/seek/pkg/llm"
)

// Every reminder suffix a writer can append; recognition keys on the
// opening, so each kind must hold under all of them.
var reminderSuffixes = []string{
	"",
	modeReminderFor("yolo", true),
	modeReminderFor("plan", true),
	modeReminderFor("plan-analyze", true),
	modeReminderFor("plan-analyze", false),
	modeReminderFor("plan-execute", true),
	modeReminderFor("plan-execute", false),
	modeReminderFor("yolo", true) + workflowReminder,
}

func TestMachineUserKind_RecognizesEveryKind(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		body string
		want MachineKind
	}{
		{"[image: /p/a.png — from read call_1, attached natively · 1x1 · 3 bytes]", MachineToolImage},
		{autoContinueText, MachineContinue},
		{truncationNoticePrefix + fmt.Sprintf("（max_tokens=%d），共 %d 个调用未被执行。", 8192, 2), MachineTruncation},
		// internal/guidance, both rules (legacy and current wording are the same).
		{"You have issued this exact call 3 times and it failed each time: `bash` with arguments {}.", MachineGuidance},
		{"The last 3 tool calls all failed. That is usually a sign the current approach is wrong", MachineGuidance},
		{"The last 12 tool calls all failed.", MachineGuidance},
		{"Here is a summary of our earlier conversation. Continue from this context:\n\nwe fixed X", MachineCompact},
		{"The goal is NOT yet met: tests pass\nKeep working toward the goal.", MachineGoal},
		{"[compact: mid-turn] Context was compacted in the middle of the current task.", MachineCompactMidTurn},
		{"<context>\n[agent: background done sub-sid=s1]\n</context>", MachineContext},
		{"<context source=\"memory.soul\">\nprefers terse\n</context>", MachineContext},
		{"<context type=\"hook\" name=\"ci\">\ngreen\n</context>", MachineContext},
	} {
		for _, suf := range reminderSuffixes {
			m := deepseek.Message{Role: deepseek.RoleUser, Content: tc.body + suf}
			if got := MachineUserKind(m); got != tc.want {
				t.Errorf("%q + %q: kind %q, want %q", tc.body, suf, got, tc.want)
			}
			if !IsMachineUserMessage(m) {
				t.Errorf("%q + %q: IsMachineUserMessage false", tc.body, suf)
			}
		}
	}
}

func TestMachineUserKind_HumanWordsStayHuman(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		"",
		"continue",        // the old machine wording, and a human's: ambiguous, so human
		"Continue please", //
		"[WIP] fix the flaky test",
		"[image: shot.png — attached natively · 1x1 · 3 bytes]", // a human attachment
		"[auto] go",
		"The last time this failed it was the cache",
		"The last  tool calls all failed.",
		"<context type=\"file\" path=\"a.go\">\npackage a\n</context>", // ACP: a file the human attached
		"<contextual> question",
		"please continue: " + autoContinueText, // the marker only counts as the opening
	} {
		for _, suf := range reminderSuffixes {
			m := deepseek.Message{Role: deepseek.RoleUser, Content: body + suf}
			if got := MachineUserKind(m); got != "" {
				t.Errorf("human %q + %q classified as %q", body, suf, got)
			}
		}
	}
	// Only user-role messages are candidates.
	for _, role := range []string{deepseek.RoleAssistant, deepseek.RoleTool, deepseek.RoleSystem} {
		if IsMachineUserMessage(deepseek.Message{Role: role, Content: autoContinueText}) {
			t.Errorf("role %s classified as a machine user message", role)
		}
	}
}

// AutoContinue writes the marked continue (with the session's mode
// reminder), and it reads back as a machine turn.
func TestAutoContinue_EmitsMarkedContinue(t *testing.T) {
	t.Parallel()
	prov := &scriptedProvider{scripts: [][]llm.Event{
		{llm.TextDelta{Delta: "part one"}, llm.TurnDone{FinishReason: "stop"}},
		{llm.TextDelta{Delta: "part two"}, llm.TurnDone{FinishReason: "stop"}},
	}}
	a, err := New(Config{Provider: prov, Model: "glm-5.3", AutoContinue: true, MaxTurns: 2, ModeLabel: "yolo", AskTools: true})
	if err != nil {
		t.Fatal(err)
	}
	if res := drainAgent(a.Prompt(context.Background(), "go")); len(res.errors) != 0 {
		t.Fatalf("errors: %v", res.errors)
	}
	var users []deepseek.Message
	for _, m := range a.Messages() {
		if m.Role == deepseek.RoleUser {
			users = append(users, m)
		}
	}
	if len(users) != 2 {
		t.Fatalf("user turns = %+v, want the prompt + one auto-continue", users)
	}
	if want := autoContinueText + modeReminderFor("yolo", true); users[1].Content != want {
		t.Errorf("auto-continue = %q, want %q", users[1].Content, want)
	}
	if MachineUserKind(users[1]) != MachineContinue || IsMachineUserMessage(users[0]) {
		t.Errorf("kinds: auto-continue %q, prompt %q", MachineUserKind(users[1]), MachineUserKind(users[0]))
	}
}

// capturingProvider records each request's messages and answers "ok".
type capturingProvider struct {
	mu   sync.Mutex
	reqs [][]llm.Message
}

func (c *capturingProvider) Name() string { return "capturing" }

func (c *capturingProvider) ChatStream(_ context.Context, req llm.ChatRequest) (<-chan llm.Event, error) {
	c.mu.Lock()
	c.reqs = append(c.reqs, append([]llm.Message(nil), req.Messages...))
	c.mu.Unlock()
	ch := make(chan llm.Event, 2)
	ch <- llm.TextDelta{Delta: "ok"}
	ch <- llm.TurnDone{FinishReason: "stop"}
	close(ch)
	return ch, nil
}

// A resumed session written before c_eegyfs carries the machine's bare
// "continue". It resumes without error, is re-sent byte-identical (old
// messages are never edited), and reads as the human's — the documented
// limitation, since nothing in its bytes says otherwise.
func TestResume_OldStyleContinueStaysHuman(t *testing.T) {
	t.Parallel()
	old := []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "fix it" + modeReminderFor("yolo", true)},
		{Role: deepseek.RoleAssistant, Content: "half done"},
		{Role: deepseek.RoleUser, Content: "continue" + modeReminderFor("yolo", true)},
		{Role: deepseek.RoleAssistant, Content: "done"},
	}
	prov := &capturingProvider{}
	a, err := New(Config{Provider: prov, Model: "glm-5.3", ModeLabel: "yolo", AskTools: true})
	if err != nil {
		t.Fatal(err)
	}
	a.Reset(old)
	if res := drainAgent(a.Prompt(context.Background(), "next")); len(res.errors) != 0 {
		t.Fatalf("errors: %v", res.errors)
	}
	if len(prov.reqs) != 1 || len(prov.reqs[0]) < len(old) {
		t.Fatalf("requests = %+v", prov.reqs)
	}
	for i, m := range old {
		if got := prov.reqs[0][i]; got.Role != m.Role || got.Content != m.Content {
			t.Errorf("resumed message %d re-sent as %q, want %q", i, got.Content, m.Content)
		}
	}
	if IsMachineUserMessage(a.Messages()[2]) {
		t.Errorf("old bare continue classified as machine: %q", a.Messages()[2].Content)
	}
}
