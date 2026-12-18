package compact

// reinject_test.go — acceptance for card c_e4th3j: the deterministic rule
// block that rides the bootstrap ack, so the rules that live ONLY on
// per-turn injections (workflow reminder, memory/context Prepend) are not
// missing between a compaction and the next user prompt.
//
// The block's workflow line is a second copy of pkg/agent's per-turn
// workflowReminder; the drift guard for that pair lives next to the
// original (pkg/agent/compact_reinject_test.go), which can see both
// constants. Everything asserted here is self-contained.

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

// ① The bootstrap pair's assistant turn carries the block, and it cannot
// be empty: an empty block would silently restore the very gap this
// mechanism exists to close.
func TestBootstrap_AssistantCarriesReinjectBlock(t *testing.T) {
	msgs := Bootstrap("SUMMARY")
	if len(msgs) != 2 {
		t.Fatalf("bootstrap = %d messages, want the 2-message pair", len(msgs))
	}
	asst := msgs[1]
	if asst.Role != deepseek.RoleAssistant {
		t.Fatalf("second bootstrap message role = %q, want assistant", asst.Role)
	}
	if strings.TrimSpace(ReinjectBlock) == "" {
		t.Fatal("ReinjectBlock is empty — the gap would reopen silently")
	}
	if !strings.HasPrefix(asst.Content, BootstrapAssistantReply) {
		t.Errorf("assistant turn no longer opens with the ack: %q", asst.Content)
	}
	if !strings.Contains(asst.Content, ReinjectBlock) {
		t.Errorf("assistant turn does not carry ReinjectBlock: %q", asst.Content)
	}
	// The workflow rule is the part recency matters most for; a block that
	// lost it would look present and still leave the rule missing.
	if !strings.Contains(asst.Content, "grep→read") {
		t.Error("assistant turn lost the workflow rule")
	}
	// The block must not leak into the summary turn: that turn is the
	// machine-recognised compact bootstrap and its bytes are read by
	// transcript tooling.
	if strings.Contains(msgs[0].Content, "[Rules after compaction") {
		t.Errorf("rule block leaked into the summary turn: %q", msgs[0].Content)
	}
}

// ② Byte determinism: the same summary twice must produce identical bytes
// (no clock, no model, no map iteration). This is what lets the block ride
// the prefix-cached history at all, and what makes the two transcripts
// diffable.
func TestBootstrap_ByteDeterministic(t *testing.T) {
	first, err := json.Marshal(Bootstrap("the same summary"))
	if err != nil {
		t.Fatal(err)
	}
	// Repeat rather than compare two calls: a inserted time.Now() would
	// only collide if both calls landed in the same second.
	for range 8 {
		next, err := json.Marshal(Bootstrap("the same summary"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(first, next) {
			t.Fatalf("Bootstrap bytes differ across calls:\n%s\n%s", first, next)
		}
	}
	// Different summaries must still differ — otherwise a block that
	// swallowed the summary would pass the loop above.
	other, err := json.Marshal(Bootstrap("a different summary"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first, other) {
		t.Fatal("Bootstrap ignores the summary")
	}
}

// The block is a prompt: a reword replays to the model on every later
// request of every compacted session, so it is pinned byte-for-byte.
// The workflow line inside it is pkg/agent's per-turn workflowReminder
// restated; pkg/agent/compact_reinject_test.go guards that pair against
// drifting apart (this package cannot see that constant).
func TestReinjectBlock_Pinned(t *testing.T) {
	const want = `[Rules after compaction — session constants, not part of the summary above.]
[Workflow: grep→read(offset,limit≤50). edit→read first.]
- The project's rules (AGENTS.md, skill manifest, permission mode) are still in the system prompt above — compaction re-prepends it. Read them there; do not reconstruct them from the summary.
- Never rewrite a message that was already sent: the prefix cache keys on the exact byte sequence of the whole history.`
	if ReinjectBlock != want {
		t.Fatalf("ReinjectBlock drifted:\n%s", ReinjectBlock)
	}
	if got := BootstrapAssistantContent(); got != BootstrapAssistantReply+"\n\n"+want {
		t.Fatalf("BootstrapAssistantContent drifted:\n%s", got)
	}
}
