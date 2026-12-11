package session

import (
	"testing"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

// TestFirstUserTitle_SkipsMachineUserTurns: with memory on, a session's
// first user message is the injected <context source="memory.soul">
// block, so the fallback title read "<context source=…>". Seek-written
// user turns are skipped; a human who typed "continue" still titles the
// session, and a session with no human turn gets no label.
func TestFirstUserTitle_SkipsMachineUserTurns(t *testing.T) {
	for _, tc := range []struct {
		name string
		msgs []deepseek.Message
		want string
	}{
		{"memory context then human", []deepseek.Message{
			{Role: deepseek.RoleUser, Content: "<context source=\"memory.soul\">\nSOUL\n</context>"},
			{Role: deepseek.RoleUser, Content: "fix the reconnect loop\nmore detail"},
		}, "fix the reconnect loop"},
		{"hook and subagent notice then human", []deepseek.Message{
			{Role: deepseek.RoleUser, Content: "<context type=\"hook\" name=\"x\">\nhi\n</context>"},
			{Role: deepseek.RoleUser, Content: "<context>\n[agent: background completed]\n</context>"},
			{Role: deepseek.RoleUser, Content: "review the diff"},
		}, "review the diff"},
		{"human continue still titles", []deepseek.Message{
			{Role: deepseek.RoleUser, Content: "continue"},
		}, "continue"},
		{"compact summary skipped", []deepseek.Message{
			{Role: deepseek.RoleUser, Content: "Here is a summary of our earlier conversation. Continue from this context:\n\nS"},
			{Role: deepseek.RoleAssistant, Content: "ok"},
			{Role: deepseek.RoleUser, Content: "next step"},
		}, "next step"},
		{"only machine turns → no label", []deepseek.Message{
			{Role: deepseek.RoleUser, Content: "<context source=\"memory.soul\">\nSOUL\n</context>"},
			{Role: deepseek.RoleUser, Content: "[auto-continue] Continue from where you left off."},
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := NewStoreAt(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			sess := New("m", "/tmp", "", false, false)
			sess.Messages = tc.msgs
			if err := st.Save(sess); err != nil {
				t.Fatal(err)
			}
			if got := FirstUserTitle(st.Dir(), sess.ID); got != tc.want {
				t.Fatalf("FirstUserTitle = %q, want %q", got, tc.want)
			}
		})
	}
}
