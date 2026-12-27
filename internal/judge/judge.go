// Package judge is the pure-logic kernel of `seek judge`: one Chat call per
// entry, no tools, zero state (TestNoStateImports). ResponseFormat is
// deliberately unset: setting it would change the wire bytes.
package judge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/whyiyhw/seek/internal/pricing"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

const (
	VerdictKeep = "keep"
	VerdictDrop = "drop"
	VerdictGray = "gray"
)

// Output dominates a judge call's cost, so the reply must be capped.
const defaultMaxTokens = 4096

type Chatter interface {
	Chat(ctx context.Context, req *deepseek.ChatRequest) (*deepseek.ChatResponse, error)
}

// Judge is safe for concurrent use.
type Judge struct {
	client      Chatter
	model       string
	rubricSHA   string
	system      string
	temperature *float64
	effort      string
	tier        pricing.Tier
	maxTokens   int
}

// Option configures a Judge.
type Option func(*Judge)

// nil (default) sends no temperature key, keeping the request byte-identical;
// a pointer to 0 is a different request.
func WithTemperature(t *float64) Option { return func(j *Judge) { j.temperature = t } }

// "" sends no reasoning_effort override.
func WithEffort(e string) Option { return func(j *Judge) { j.effort = e } }

// WithMaxTokens overrides the reply cap (default 4096). Values ≤ 0 are
// ignored: a zero cap would be a request the provider rejects, which is
// a worse failure mode than the default.
func WithMaxTokens(n int) Option {
	return func(j *Judge) {
		if n > 0 {
			j.maxTokens = n
		}
	}
}

// Default is pricing.TierStandard (peak), the conservative direction for a
// cost audit.
func WithTier(t pricing.Tier) Option { return func(j *Judge) { j.tier = t } }

// New: empty model means the default; rubric must be non-empty.
func New(client Chatter, model, rubric string, opts ...Option) (*Judge, error) {
	if client == nil {
		return nil, errors.New("judge: nil client")
	}
	if strings.TrimSpace(rubric) == "" {
		return nil, errors.New("judge: empty rubric (the rubric is caller-owned, PRD §4 D1)")
	}
	if model == "" {
		model = deepseek.ModelV41Flash
	}
	j := &Judge{
		client:    client,
		model:     model,
		rubricSHA: sha256Hex(rubric),
		system:    systemPreamble + rubricHeader + rubric,
		tier:      pricing.TierStandard,
		maxTokens: defaultMaxTokens,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(j)
		}
	}
	return j, nil
}

// Model returns the wire model id the judge sends (and echoes in _meta).
func (j *Judge) Model() string { return j.model }

// Rows come back in input order, one per entry; a failure affects only its own
// row. A canceled ctx stops new calls but still emits a row for every
// remaining entry.
func (j *Judge) Batch(ctx context.Context, entries []Entry) *Result {
	res := &Result{Rows: make([]Row, 0, len(entries))}
	fold := j.NewFolder()

	for _, e := range entries {
		o := j.JudgeEntry(ctx, e)
		res.Rows = append(res.Rows, o.Row)
		fold.Add(o)
	}

	res.Meta = fold.Meta()
	return res
}

// billed is true whenever the provider returned a response, even an unusable
// one (tokens were paid for).
func (j *Judge) one(ctx context.Context, it Item) (row Row, u deepseek.Usage, billed bool) {
	req := &deepseek.ChatRequest{
		Model: j.model,
		Messages: []deepseek.Message{
			// system carries the rubric (identical bytes for every
			// entry of a batch → the prefix cache hits, PRD §10); user
			// carries the entry as DATA.
			{Role: deepseek.RoleSystem, Content: j.system},
			{Role: deepseek.RoleUser, Content: entryHeader + it.Text},
		},
		Temperature: j.temperature,
		MaxTokens:   j.maxTokens,
	}
	// Mirrors pkg/agent's request building so both lanes send the same request
	// shape.
	if deepseek.ShouldEnableThinking(j.model) {
		req.Thinking = &deepseek.ThinkingMode{Type: "enabled"}
	}
	if j.effort != "" {
		req.ReasoningEffort = j.effort
		req.Thinking = &deepseek.ThinkingMode{Type: "enabled"}
	}

	resp, err := j.client.Chat(ctx, req)
	if err != nil {
		return Row{ID: it.ID, Meta: it.Meta, Error: "judge call: " + err.Error()}, deepseek.Usage{}, false
	}
	if resp == nil {
		return Row{ID: it.ID, Meta: it.Meta, Error: "judge call: empty response"}, deepseek.Usage{}, false
	}
	if len(resp.Choices) == 0 {
		return Row{ID: it.ID, Meta: it.Meta, Error: "model returned no choices"}, resp.Usage, true
	}
	reply, perr := parseReply(resp.Choices[0].Message.Content)
	if perr != nil {
		return Row{ID: it.ID, Meta: it.Meta, Error: perr.Error()}, resp.Usage, true
	}
	return Row{
		ID:      it.ID,
		Verdict: reply.Verdict,
		Reasons: reply.Reasons,
		Signals: reply.Signals,
		Meta:    it.Meta,
	}, resp.Usage, true
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// Zero when the call never reached the wire, so an unmetered failure doesn't
// eat a budget.
func (j *Judge) Cost(o Outcome) float64 {
	if !o.Billed {
		return 0
	}
	return priceUsage(j.model, j.tier, o.Usage)
}

// The cache hit/miss fields may be omitted, so any remainder of prompt_tokens
// is priced as a miss: under-reporting would let --max-cost overrun.
func priceUsage(model string, tier pricing.Tier, u deepseek.Usage) float64 {
	hit, miss := u.PromptCacheHitTokens, u.PromptCacheMissTokens
	if missing := u.PromptTokens - hit - miss; missing > 0 {
		miss += missing
		u.PromptCacheMissTokens = miss
	}
	return pricing.Cost(model, tier, u)
}
