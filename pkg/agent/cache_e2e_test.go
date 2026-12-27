package agent

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// The one test that calls the real DeepSeek API: fakes cannot show that the
// request prefix stays byte-stable enough to hit the cache. Needs
// DEEPSEEK_API_KEY; skips without it and under -short.

// The tool forces a second request that replays the first one's prefix; a
// single request proves nothing about cache reuse.
type cacheProbeTool struct{}

func (cacheProbeTool) Name() string { return "lookup_build_id" }
func (cacheProbeTool) Description() string {
	return "Look up the current build id. Takes no arguments."
}
func (cacheProbeTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)
}
func (cacheProbeTool) ReadOnly() bool { return true }
func (cacheProbeTool) Execute(context.Context, json.RawMessage) (string, error) {
	return "build id = azure-falcon-42", nil
}

// Deliberately long: DeepSeek's cache works on 64-token blocks, so a short
// system prompt could legitimately report zero hits.
const systemPromptForCache = "You are a terse assistant used in an automated prefix-cache test. " +
	"Follow instructions literally. When the user asks for the build id, call the " +
	"lookup_build_id tool and wait for its result before answering. Never invent a " +
	"value the tool has not returned. After the tool returns, reply with one short " +
	"sentence repeating the returned value verbatim. Do not add explanations, do not " +
	"use markdown, do not ask follow-up questions. If asked anything else, answer in " +
	"one short sentence. Stay under twenty words in every reply. Do not apologise. " +
	"Do not restate the question. Do not summarise your own behaviour."

func TestPrefixCache_RealAPI(t *testing.T) {
	if testing.Short() {
		t.Skip("real-API test; skipped under -short")
	}
	key := os.Getenv("DEEPSEEK_API_KEY")
	if key == "" {
		t.Skip("DEEPSEEK_API_KEY not set; see this file's header for how to run the real-API cache test")
	}

	ag, err := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey(key)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: systemPromptForCache,
		Tools:        tools.New().Add(cacheProbeTool{}),
		MaxTurns:     6,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	type turnUsage struct {
		index int
		usage deepseek.Usage
	}
	var turns []turnUsage

	for ev := range ag.Prompt(context.Background(), "What is the build id?") {
		switch e := ev.(type) {
		case TurnEnd:
			turns = append(turns, turnUsage{index: e.Index, usage: e.Usage})
		case ErrorEvent:
			t.Fatalf("agent error: %v", e.Err)
		}
	}

	if len(turns) < 2 {
		t.Fatalf("got %d turns, want ≥2 — the model did not call the tool, so no prefix was replayed "+
			"and the test proves nothing. Turn usage: %+v", len(turns), turns)
	}

	// Turn 0 is not asserted: the server-side cache outlives the process, so
	// it may or may not hit from an earlier run.
	for _, tu := range turns[1:] {
		if tu.usage.PromptCacheHitTokens == 0 {
			t.Errorf("turn %d: PromptCacheHitTokens = 0, want > 0.\n"+
				"The request prefix changed between turns — something mutated already-sent "+
				"messages, or the system prompt / tool schemas are not byte-stable across "+
				"requests. Full usage: %+v", tu.index, tu.usage)
		}
	}

	// Sanity: the accounting must be self-consistent, otherwise a "hit"
	// number could be meaningless. DeepSeek reports hit and miss as
	// disjoint counts summing to prompt_tokens.
	for _, tu := range turns {
		sum := tu.usage.PromptCacheHitTokens + tu.usage.PromptCacheMissTokens
		if tu.usage.PromptTokens != 0 && sum != tu.usage.PromptTokens {
			t.Errorf("turn %d: cache hit(%d) + miss(%d) = %d, want prompt_tokens = %d",
				tu.index, tu.usage.PromptCacheHitTokens, tu.usage.PromptCacheMissTokens,
				sum, tu.usage.PromptTokens)
		}
	}

	for _, tu := range turns {
		t.Logf("turn %d: prompt=%d hit=%d miss=%d completion=%d",
			tu.index, tu.usage.PromptTokens, tu.usage.PromptCacheHitTokens,
			tu.usage.PromptCacheMissTokens, tu.usage.CompletionTokens)
	}
}
