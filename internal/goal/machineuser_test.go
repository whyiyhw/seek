package goal

import (
	"testing"

	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// A continuation is machine-written; session readers recognize it by
// its opening (pkg/agent/machineuser.go). Rewording it fails here.
func TestContinuation_RecognizedAsMachineUserMessage(t *testing.T) {
	for _, v := range []Verdict{{}, {Reason: "tests red", Hint: "fix a.go"}} {
		m := deepseek.Message{Role: deepseek.RoleUser, Content: Continuation("tests pass", v)}
		if k := agent.MachineUserKind(m); k != agent.MachineGoal {
			t.Errorf("%q: kind %q, want %q", m.Content, k, agent.MachineGoal)
		}
	}
}
