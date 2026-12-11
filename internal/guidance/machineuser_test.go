package guidance

import (
	"testing"

	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// Every rule's advice, on both lanes, must read back as a machine turn:
// pkg/agent recognizes guidance by these openings (no marker on the
// wire). A new rule or a reworded one fails here, not in a distill run
// that records the hint as a user preference (card c_eegyfs).
func TestAdvice_RecognizedAsMachineUserMessage(t *testing.T) {
	t.Parallel()
	same := func(g *Guide) string {
		var got string
		for i := 0; i < 3; i++ {
			got = g.Advise(turn(i, 20, call("bash", `{"command":"go build ./..."}`, true)))
		}
		return got
	}
	distinct := func(g *Guide) string {
		g.Advise(turn(0, 10, call("read", `{"path":"a.go"}`, true)))
		g.Advise(turn(1, 10, call("read", `{"path":"b.go"}`, true)))
		return g.Advise(turn(2, 10, call("read", `{"path":"c.go"}`, true)))
	}
	for _, ask := range []bool{true, false} {
		for name, drive := range map[string]func(*Guide) string{RuleRetryLoop: same, RuleFailureRun: distinct} {
			g := New().WithAskTools(ask)
			text := drive(g)
			if text == "" || g.LastRule != name {
				t.Fatalf("%s (ask=%v) did not fire: rule %q", name, ask, g.LastRule)
			}
			m := deepseek.Message{Role: deepseek.RoleUser, Content: text}
			if k := agent.MachineUserKind(m); k != agent.MachineGuidance {
				t.Errorf("%s (ask=%v): kind %q for %q", name, ask, k, text)
			}
		}
	}
}
