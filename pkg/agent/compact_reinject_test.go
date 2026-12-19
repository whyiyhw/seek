package agent

// compact_reinject_test.go — acceptance ③ of card c_e4th3j: end-to-end
// against a fake backend. A /compact resets the agent onto the bootstrap
// pair, and the very next turn's request must carry BOTH the system
// prompt (Reset re-prepends it) and the deterministic rule block on the
// bootstrap ack — while the system-prompt prefix bytes stay identical to
// the pre-compaction request, which is what keeps the prefix cache
// segment reusable across the reset.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/whyiyhw/seek/internal/compact"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// reinjectBackend answers every streaming request "ok" and records the raw
// bodies, so the test can compare a pre-compaction request with the one
// that follows it byte-for-byte on the prefix segment.
type reinjectBackend struct {
	srv  *httptest.Server
	mu   sync.Mutex
	raws [][]byte
}

func newReinjectBackend(t *testing.T) *reinjectBackend {
	t.Helper()
	b := &reinjectBackend{}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		b.mu.Lock()
		b.raws = append(b.raws, raw)
		b.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(b.srv.Close)
	return b
}

// requests returns each recorded request's messages, decoded from the raw
// body; and the raw JSON of each request's FIRST message.
func (b *reinjectBackend) requests(t *testing.T) (msgs [][]deepseek.Message, firstRaw []json.RawMessage) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, raw := range b.raws {
		var req struct {
			Messages []json.RawMessage `json:"messages"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		var decoded []deepseek.Message
		for _, m := range req.Messages {
			var one deepseek.Message
			if err := json.Unmarshal(m, &one); err != nil {
				t.Fatalf("decode message: %v", err)
			}
			decoded = append(decoded, one)
		}
		msgs = append(msgs, decoded)
		if len(req.Messages) > 0 {
			firstRaw = append(firstRaw, req.Messages[0])
		} else {
			firstRaw = append(firstRaw, nil)
		}
	}
	return msgs, firstRaw
}

func newReinjectAgent(t *testing.T, url, sys string) *Agent {
	t.Helper()
	ag, err := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(url)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: sys,
		MaxTurns:     4,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return ag
}

func drainReinjectPrompt(t *testing.T, ag *Agent, text string) {
	t.Helper()
	for ev := range ag.Prompt(context.Background(), text) {
		if e, ok := ev.(ErrorEvent); ok {
			t.Fatalf("prompt %q: %v", text, e.Err)
		}
	}
}

func TestCompact_NextTurnCarriesSystemPromptAndRuleBlock(t *testing.T) {
	b := newReinjectBackend(t)
	sys := "sys prompt: seek project rules live here"
	ag := newReinjectAgent(t, b.srv.URL, sys)

	drainReinjectPrompt(t, ag, "first question")

	// The compaction seam, exactly as the lanes drive it.
	t.Setenv("SEEK_SESSIONS_DIR", t.TempDir())
	store, err := session.NewStore()
	if err != nil {
		t.Fatal(err)
	}
	parent := session.New(ag.Model(), t.TempDir(), sys, false, false)
	if _, err := compact.ForkSnapshot(parent, store, ag, "SUMMARY", nil, nil); err != nil {
		t.Fatalf("ForkSnapshot: %v", err)
	}

	// The compacted history in memory: system + bootstrap pair.
	inMemory := ag.Messages()
	if len(inMemory) != 3 {
		t.Fatalf("compacted history = %d messages, want [system, bootstrap pair]", len(inMemory))
	}
	if inMemory[0].Role != deepseek.RoleSystem || inMemory[0].Content != sys {
		t.Fatalf("Reset did not re-prepend the system prompt: %+v", inMemory[0])
	}
	if !strings.Contains(inMemory[2].Content, compact.ReinjectBlock) {
		t.Fatalf("bootstrap ack lost the rule block: %q", inMemory[2].Content)
	}

	// The very next turn: one request, and it must carry both.
	drainReinjectPrompt(t, ag, "next question")
	reqs, firstRaw := b.requests(t)
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want the pre-compaction turn and the one after it", len(reqs))
	}
	after := reqs[1]
	if len(after) < 4 { // system + user summary + assistant ack + the new user turn
		t.Fatalf("post-compaction request = %d messages: %+v", len(after), after)
	}
	if after[0].Role != deepseek.RoleSystem || after[0].Content != sys {
		t.Fatalf("post-compaction request has no system prompt: %+v", after[0])
	}
	var sawBlock bool
	for _, m := range after {
		if strings.Contains(m.Content, compact.ReinjectBlock) {
			sawBlock = true
			break
		}
	}
	if !sawBlock {
		t.Fatalf("post-compaction request carries no rule block: %+v", after)
	}

	// Prefix stability: the system-prompt segment is byte-identical across
	// the reset — its content is unchanged, so the encoded message object
	// must be too. A block that had touched the system prompt, or anything
	// that made the encoder emit different bytes for it, would break the
	// prefix cache from the first request after every compaction.
	if len(firstRaw) != 2 || firstRaw[0] == nil || firstRaw[1] == nil {
		t.Fatalf("missing first-message snapshots: %d", len(firstRaw))
	}
	if !bytes.Equal(firstRaw[0], firstRaw[1]) {
		t.Fatalf("system-prompt segment changed across compaction:\n%s\n%s",
			firstRaw[0], firstRaw[1])
	}
}

// The rule block restates workflowReminder, which is the same instruction
// in the steady state. Two copies of one rule drift silently — this guard
// is the reason the pair can be two strings rather than one: a reword of
// either fails here, in the package that owns the original.
func TestReinjectBlock_RestatesWorkflowReminder(t *testing.T) {
	line := strings.TrimSpace(workflowReminder)
	if !strings.Contains(compact.ReinjectBlock, line) {
		t.Fatalf("ReinjectBlock no longer restates the per-turn workflow reminder %q:\n%s",
			line, compact.ReinjectBlock)
	}
}
