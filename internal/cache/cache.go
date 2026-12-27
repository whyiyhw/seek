// Package cache tracks prefix-cache usage across a session. Per-turn cost is
// locked in at Record time, so a model switch or pricing-tier change never
// re-prices past turns.
package cache

import (
	"fmt"
	"slices"
	"sync"

	"github.com/whyiyhw/seek/internal/pricing"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// turnRecord is the per-turn data the Tracker keeps. Cost is pre-computed
// at Record time and never re-derived afterwards — see package doc.
type turnRecord struct {
	Usage deepseek.Usage
	Model string
	Tier  pricing.Tier
	Cost  float64
}

// Tracker accumulates usage and cost; safe for concurrent use. The resume base
// and child trackers count in Cumulative but not Last, else ctx% exceeds 100%.
type Tracker struct {
	mu        sync.Mutex
	turns     []turnRecord
	baseUsage deepseek.Usage // cumulative from prior session; included in Cumulative() only
	baseCost  float64        // dollar cost of baseUsage
	extraCost float64        // flat per-call costs (Search API) — cost-only, never a turn
	children  []*Tracker     // adopted subagent Trackers (see AdoptChild)
	hasBase   bool           // SetBase has been called — gates AdoptChild's double-count guard
}

// New returns an empty Tracker.
func New() *Tracker { return &Tracker{} }

// SetBase loads cumulative usage from a prior session (--resume / --continue).
// The usage and its estimated cost contribute to Cumulative()/CumulativeCost()
// but are excluded from Last()/LastCost(). Must be called before any Record
// call — in practice this happens at startup before the TUI begins.
func (t *Tracker) SetBase(u deepseek.Usage, model string, tier pricing.Tier) {
	cost := pricing.Cost(model, tier, u)
	t.mu.Lock()
	t.baseUsage = u
	t.baseCost = cost
	t.hasBase = true
	t.mu.Unlock()
}

// Seal folds recorded turns into the base: totals are unchanged and Last goes
// empty, so ctx% re-bases after /compact. It deliberately leaves hasBase
// unset.
func (t *Tracker) Seal() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, r := range t.turns {
		t.baseUsage.PromptTokens += r.Usage.PromptTokens
		t.baseUsage.CompletionTokens += r.Usage.CompletionTokens
		t.baseUsage.TotalTokens += r.Usage.TotalTokens
		t.baseUsage.PromptCacheHitTokens += r.Usage.PromptCacheHitTokens
		t.baseUsage.PromptCacheMissTokens += r.Usage.PromptCacheMissTokens
		t.baseCost += r.Cost
	}
	t.turns = nil
}

// Record appends a turn, locking in its cost at the given model and tier.
func (t *Tracker) Record(u deepseek.Usage, model string, tier pricing.Tier) {
	cost := pricing.Cost(model, tier, u)
	t.mu.Lock()
	t.turns = append(t.turns, turnRecord{Usage: u, Model: model, Tier: tier, Cost: cost})
	t.mu.Unlock()
}

// AdoptChild rolls a subagent's Tracker into this one's totals; the same
// pointer twice is a no-op. It panics on a child with children, or one with
// prior usage after SetBase (double count). child.mu and t.mu are never held
// together.
func (t *Tracker) AdoptChild(child *Tracker) {
	if t == nil || child == nil || child == t {
		return
	}
	child.mu.Lock()
	nested := len(child.children) > 0
	// Capture under child.mu so a concurrent Record / SetBase on the
	// child can't race the double-count guard below. Cheap — same
	// critical section we already entered for the nested check.
	childHasUsage := len(child.turns) > 0 || child.baseUsage.TotalTokens > 0
	child.mu.Unlock()
	if nested {
		panic("cache: AdoptChild on a Tracker that already has children — v5 forbids spawn depth > 1")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if slices.Contains(t.children, child) {
		return
	}
	// A resumed parent's base already includes prior children; adopting one
	// with usage double-counts. Pointer dedup runs first.
	if t.hasBase && childHasUsage {
		panic("cache: AdoptChild on a non-fresh child after parent SetBase — double-count risk (parent's baseUsage already includes prior-session children)")
	}
	t.children = append(t.children, child)
}

// Cumulative includes the SetBase base and adopted children; t.mu is released
// before recursing into children.
func (t *Tracker) Cumulative() deepseek.Usage {
	t.mu.Lock()
	sum := t.baseUsage
	for _, r := range t.turns {
		sum.PromptTokens += r.Usage.PromptTokens
		sum.CompletionTokens += r.Usage.CompletionTokens
		sum.TotalTokens += r.Usage.TotalTokens
		sum.PromptCacheHitTokens += r.Usage.PromptCacheHitTokens
		sum.PromptCacheMissTokens += r.Usage.PromptCacheMissTokens
	}
	children := append([]*Tracker(nil), t.children...)
	t.mu.Unlock()
	for _, c := range children {
		cu := c.Cumulative()
		sum.PromptTokens += cu.PromptTokens
		sum.CompletionTokens += cu.CompletionTokens
		sum.TotalTokens += cu.TotalTokens
		sum.PromptCacheHitTokens += cu.PromptCacheHitTokens
		sum.PromptCacheMissTokens += cu.PromptCacheMissTokens
	}
	return sum
}

// RecordFlatCost adds a per-call dollar cost with no token turn; it is not
// persisted across resume. See docs/pitfalls.md "flat search cost is not
// resumed".
func (t *Tracker) RecordFlatCost(usd float64) {
	if usd == 0 {
		return
	}
	t.mu.Lock()
	t.extraCost += usd
	t.mu.Unlock()
}

// CumulativeCost returns total USD: recorded turns, base, flat costs and
// adopted children.
func (t *Tracker) CumulativeCost() float64 {
	t.mu.Lock()
	sum := t.baseCost + t.extraCost
	for _, r := range t.turns {
		sum += r.Cost
	}
	children := append([]*Tracker(nil), t.children...)
	t.mu.Unlock()
	for _, c := range children {
		sum += c.CumulativeCost()
	}
	return sum
}

// Last returns the most recent turn's Usage, or zero if none.
func (t *Tracker) Last() deepseek.Usage {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.turns) == 0 {
		return deepseek.Usage{}
	}
	return t.turns[len(t.turns)-1].Usage
}

// LastCost returns the locked-in cost of the most recent turn, or 0.
func (t *Tracker) LastCost() float64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.turns) == 0 {
		return 0
	}
	return t.turns[len(t.turns)-1].Cost
}

// Turns returns a copy of per-turn Usage history.
func (t *Tracker) Turns() []deepseek.Usage {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]deepseek.Usage, len(t.turns))
	for i, r := range t.turns {
		out[i] = r.Usage
	}
	return out
}

// HitRatio returns the session-wide prefix-cache hit ratio (0..1).
func (t *Tracker) HitRatio() float64 { return t.Cumulative().HitRatio() }

// SavedTokens estimates input tokens that paid the cheap rate instead of the
// expensive one.
func (t *Tracker) SavedTokens() int { return t.Cumulative().PromptCacheHitTokens }

// Summary produces a multi-line text report suitable for the CLI stats
// footer. Layout is intentionally fixed-width so the same text can ship
// to the TUI status bar with minimal massaging.
func (t *Tracker) Summary() string {
	c := t.Cumulative()
	turns := len(t.Turns())
	if turns == 0 {
		return "cache: no turns recorded"
	}
	return fmt.Sprintf(
		"cache: %d turn(s); prompt %d (hit %d / miss %d, ratio %s); completion %d; total %d",
		turns,
		c.PromptTokens,
		c.PromptCacheHitTokens,
		c.PromptCacheMissTokens,
		deepseek.FormatHitRatio(c),
		c.CompletionTokens,
		c.TotalTokens,
	)
}
