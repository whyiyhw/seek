package agent

import (
	"context"
	"sync"
	"testing"

	"github.com/whyiyhw/seek/pkg/llm"
)

// effortCapturingProvider records the ReasoningEffort of every request and
// answers "ok".
type effortCapturingProvider struct {
	mu   sync.Mutex
	reqs []llm.ChatRequest
}

func (c *effortCapturingProvider) Name() string { return "effort-capturing" }

func (c *effortCapturingProvider) ChatStream(_ context.Context, req llm.ChatRequest) (<-chan llm.Event, error) {
	c.mu.Lock()
	c.reqs = append(c.reqs, req)
	c.mu.Unlock()
	ch := make(chan llm.Event, 2)
	ch <- llm.TextDelta{Delta: "ok"}
	ch <- llm.TurnDone{FinishReason: "stop"}
	close(ch)
	return ch, nil
}

// TestSecondTierLaneForwardsEffort: the agent's Effort rides
// llm.ChatRequest.ReasoningEffort on the second-tier path (the OpenCode Go
// lane's client opts into forwarding it; other adapters drop it). "" stays
// "" so every lane that never sets an effort keeps its pre-knob bytes.
func TestSecondTierLaneForwardsEffort(t *testing.T) {
	for _, effort := range []string{"", "high", "max"} {
		prov := &effortCapturingProvider{}
		a, err := New(Config{Provider: prov, Model: "deepseek-v4.1-flash", Effort: effort})
		if err != nil {
			t.Fatal(err)
		}
		if res := drainAgent(a.Prompt(context.Background(), "hi")); len(res.errors) != 0 {
			t.Fatalf("effort %q: errors %v", effort, res.errors)
		}
		prov.mu.Lock()
		got := prov.reqs[0].ReasoningEffort
		prov.mu.Unlock()
		if got != effort {
			t.Errorf("request ReasoningEffort = %q, want %q", got, effort)
		}
		// SetEffort between turns moves the next request too.
		a.SetEffort("high")
		if res := drainAgent(a.Prompt(context.Background(), "again")); len(res.errors) != 0 {
			t.Fatalf("effort %q second turn: errors %v", effort, res.errors)
		}
		prov.mu.Lock()
		got = prov.reqs[len(prov.reqs)-1].ReasoningEffort
		prov.mu.Unlock()
		if got != "high" {
			t.Errorf("after SetEffort: request ReasoningEffort = %q, want high", got)
		}
	}
}
