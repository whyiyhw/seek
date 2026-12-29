// Package pricing models DeepSeek's peak/off-peak windows and flat-rate cards;
// verification dates live in ledger.go. UTC+8 is hardcoded because minimal
// containers often lack tzdata.
package pricing

import (
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

// Tier discriminates DeepSeek's pricing windows.
type Tier int

const (
	TierStandard Tier = iota
	TierOffPeak
)

// ModelPricing is a single rate card. All rates are USD per 1M tokens.
type ModelPricing struct {
	InputMissPerMTok float64 // cache miss
	InputHitPerMTok  float64 // cache hit (~5–10% of miss for DeepSeek)
	OutputPerMTok    float64

	// NoOffPeakDiscount marks flat-rate providers so PricingFor never halves
	// them.
	NoOffPeakDiscount bool
}

// ModelGLM53 is Zhipu's GLM-5.3 as addressed on bigmodel.cn's paas/v4
// endpoint — the default model of seek's --provider=glm lane.
const ModelGLM53 = "glm-5.3"

// A different id from the direct API's deepseek.ModelV41Flash: same model,
// separate rate entry.
const ModelOpenCodeV41Flash = "deepseek-v4.1-flash"

// Same wire id as ModelOpenCodeV41Flash; rate cards are keyed by wire id, so
// both lanes share one entry.
const ModelOpenDesignV41Flash = ModelOpenCodeV41Flash

// OpenCodeGoModel is one row of the Go lane's chat-completions
// catalogue.
type OpenCodeGoModel struct {
	ID string // wire model id — also the standardRates key
	// Label is a short picker description. The TUI renders a 32-column
	// id followed by it, so it must stay short enough for a ~100-col
	// terminal even with the " (current)" suffix.
	Label string
}

type LaneModel = OpenCodeGoModel

// OpenCodeGoModels is the lane's entire menu: ACP's session/new dropdown
// and the TUI /model picker both render from this slice, so a model can't
// exist in one surface and not the other. Verified 2026-12-28 against the
// gateway's public (no key) GET https://opencode.ai/inference/go/v1/models:
// these are the Go-allowance models that speak Chat-Completions — seek's
// compatible-adapter wire. Deliberately absent: Responses-only or
// messages-only rows (grok/gpt/gemini/claude/muse/qwen/gemini-decision/…).
//
// The pool churns on a days-long cadence, and a RETIRED id answers HTTP 410
// (ModelDeprecated) rather than falling back — so a saved session pinning one
// used to die on its first turn. Two defences: this table is refreshed from
// the gateway's own catalogue at session start (internal/opencatalog), and
// pkg/agent migrates a live session onto the replacement the 410 names
// (agent.ModelMigrated).
var OpenCodeGoModels = []OpenCodeGoModel{
	{ModelOpenCodeV41Flash, "1M ctx · vision · lane default"},
	{ModelV4Pro, "1M ctx · pro"},
	{ModelGLM53, "1M ctx · top GLM"},
	{"glm-5.3-flash", "1M ctx · fast GLM"},
	{"glm-5.4", "1M ctx · vision · GLM 5.4"},
	{"kimi-k3", "1M ctx · long output"},
	{"kimi-k3.1-pro", "1M ctx · top Kimi"},
	{"kimi-k3.2-flash", "1M ctx · vision · Kimi flash"},
	{"minimax-m3.1-flash", "1M ctx · fast"},
	{"minimax-m4", "1M ctx · vision · MiniMax M4"},
	{"mimo-v2.6-flash", "1M ctx · fast"},
	{"mimo-v2.6-pro", "1M ctx"},
	{"longcat-2.5", "1M ctx · vision"},
	{"hy4", "1M ctx · vision"},
	{"hy4-flash", "1M ctx · fast"},
	{"step-5", "1M ctx · vision"},
	{"deepseek-v4.1-flash-fast", "1M ctx · vision · fast"},
	{"glm-5.3-fast", "1M ctx · fast GLM"},
	{"kimi-k3.1-pro-fast", "1M ctx · top Kimi fast"},
	// Free (time-limited) rows — $0 cards, no monthly allowance.
	{"beam-contributor", "free · 1M ctx"},
	{"iceman-contributor-free", "free · 1M ctx"},
}

// OpenDesignModels is the lane's menu. Rows are models the key's plan serves
// (probed 2026-12-28 with real completions over Chat Completions): models
// answering 402 model_funding_unavailable (claude-fable-*, claude-opus-5.5+,
// gpt-6*-astra), the legacy v4-flash ids whose price collides with V4.1 Flash,
// dated snapshot aliases, and text-only-on-gateway glm-5.4 are left out.
var OpenDesignModels = []LaneModel{
	{ModelOpenDesignV41Flash, "1M ctx · vision · lane default"},
	{"deepseek-v4.1-flash-eco", "1M ctx · eco quota · batch"},
	{ModelV4Pro, "1M ctx · pro"},
	{"kimi-k3.2-flash", "1M ctx · vision · Kimi flash"},
	{"kimi-k3.2-flash-eco", "1M ctx · vision · Kimi flash eco"},
	{"kimi-k3", "1M ctx · vision · Kimi"},
	{"kimi-k3.1-pro", "1M ctx · vision · Kimi pro"},
	{"glm-5.3-flash", "1M ctx · vision · fast GLM"},
	{"glm-5.3-flashx", "1M ctx · GLM flashx"},
	{"claude-haiku-5.5", "1M ctx · vision"},
	{"claude-opus-4.8", "1M ctx · vision · Opus"},
	{"claude-opus-5", "1M ctx · vision · Opus 5"},
	{"claude-sonnet-5", "1M ctx · vision · Sonnet 5"},
	{"claude-sonnet-5.5", "1M ctx · vision · Sonnet 5.5"},
	{"claude-sonnet-5.6", "1M ctx · vision · Sonnet 5.6"},
	{"gpt-5.6-luna", "1M ctx · vision · GPT Luna"},
	{"gpt-5.6-sol", "1M ctx · vision · GPT Sol"},
	{"gpt-5.6-terra", "1M ctx · vision · GPT Terra"},
	{"gpt-6-luna", "1M ctx · vision"},
	{"gpt-6-sol", "1M ctx · vision · GPT 6 Sol"},
	{"gpt-6.1-sol", "1M ctx · vision · GPT 6.1 Sol"},
	{"gpt-6.1-terra", "1M ctx · vision · GPT 6.1 Terra"},
	{"gpt-6.2-sol", "1M ctx · vision · GPT 6.2 Sol"},
	{"grok-4.5", "500K ctx · vision · Grok"},
	{"grok-4.6", "500K ctx · vision · Grok 4.6"},
	{"grok-4.7", "500K ctx · vision · Grok 4.7"},
	{"qwen3.7-max", "1M ctx · Qwen max"},
	{"qwen4-max", "1M ctx · vision · Qwen4 max"},
	{"hy4", "1M ctx · vision"},
	{"hy4-flash", "1M ctx · vision · fast"},
	{"hy4.1-flash", "1M ctx · vision · fast"},
	{"minimax-m3.1-flash", "1M ctx · fast"},
	{"minimax-m4", "1M ctx · MiniMax M4"},
	{"mimo-v2.6-flash", "1M ctx · fast"},
	{"mimo-v2.6-pro", "1M ctx"},
	{"muse-ember-1.0", "1M ctx · Muse ember"},
	{"muse-ember-1.1", "1M ctx · Muse ember 1.1"},
	{"muse-spark-1.3", "1M ctx · Muse spark"},
	{"muse-wonder", "1M ctx · Muse wonder"},
	{"seed-2.1-lite", "1M ctx · Seed lite"},
	{"seed-2.1-pro", "1M ctx · Seed pro"},
	{"seed-2.1-turbo", "256K ctx · Seed turbo"},
	{"seed-2.2-turbo", "1M ctx · Seed 2.2 turbo"},
}

// Has its own card: the unknown-model fallback would undercharge it at Flash
// prices.
const ModelV4Pro = "deepseek-v4-pro"

// Peak rates, USD (GLM converted at 7.0 CNY/USD). DeepSeek's Chinese page
// lists a different regional card, so compare like currency before bumping.
var standardRates = map[string]ModelPricing{
	deepseek.ModelV41Flash: {
		InputMissPerMTok: 0.30,
		InputHitPerMTok:  0.006,
		OutputPerMTok:    1.20,
	},
	ModelV4Pro: {
		InputMissPerMTok: 1.32,
		InputHitPerMTok:  0.044,
		OutputPerMTok:    3.96,
	},
	ModelGLM53: {
		InputMissPerMTok:  8 / 7.0,  // ¥8
		InputHitPerMTok:   2 / 7.0,  // ¥2
		OutputPerMTok:     28 / 7.0, // ¥28
		NoOffPeakDiscount: true,
	},
	// OpenCode Go is a subscription, so these values are display-only and use
	// the peak figure. Shared ids (glm-5.3, deepseek-v4-pro) keep their
	// direct-lane rows: the registry is keyed by wire id.
	ModelOpenCodeV41Flash: {
		InputMissPerMTok:  0.30,
		InputHitPerMTok:   0.006,
		OutputPerMTok:     1.20,
		NoOffPeakDiscount: true,
	},
	"glm-5.3-flash": {
		InputMissPerMTok:  0.15,
		InputHitPerMTok:   0.03,
		OutputPerMTok:     0.50,
		NoOffPeakDiscount: true,
	},
	"kimi-k3": {
		InputMissPerMTok:  3.00,
		InputHitPerMTok:   0.30,
		OutputPerMTok:     15.00,
		NoOffPeakDiscount: true,
	},
	"kimi-k3.1-pro": {
		InputMissPerMTok:  2.00,
		InputHitPerMTok:   0.20,
		OutputPerMTok:     10.00,
		NoOffPeakDiscount: true,
	},
	"kimi-k3.2-flash": {
		InputMissPerMTok:  0.30,
		InputHitPerMTok:   0.006,
		OutputPerMTok:     1.20,
		NoOffPeakDiscount: true,
	},
	"kimi-k3.2-flash-eco": {
		InputMissPerMTok:  0.30,
		InputHitPerMTok:   0.006,
		OutputPerMTok:     1.20,
		NoOffPeakDiscount: true,
	},
	"glm-5.4": {
		InputMissPerMTok:  1.40,
		InputHitPerMTok:   0.26,
		OutputPerMTok:     4.40,
		NoOffPeakDiscount: true,
	},
	"minimax-m4": {
		InputMissPerMTok:  0.80,
		InputHitPerMTok:   0.05,
		OutputPerMTok:     3.10,
		NoOffPeakDiscount: true,
	},
	"deepseek-v4.1-flash-fast": {
		InputMissPerMTok:  0.30,
		InputHitPerMTok:   0.006,
		OutputPerMTok:     1.20,
		NoOffPeakDiscount: true,
	},
	"glm-5.3-fast": {
		InputMissPerMTok:  2.80,
		InputHitPerMTok:   0.52,
		OutputPerMTok:     8.80,
		NoOffPeakDiscount: true,
	},
	"kimi-k3.1-pro-fast": {
		InputMissPerMTok:  4.00,
		InputHitPerMTok:   0.40,
		OutputPerMTok:     20.00,
		NoOffPeakDiscount: true,
	},
	"kimi-k2.7-code": {
		InputMissPerMTok:  0.95,
		InputHitPerMTok:   0.19,
		OutputPerMTok:     4.00,
		NoOffPeakDiscount: true,
	},
	"minimax-m3.1-flash": {
		InputMissPerMTok:  0.15,
		InputHitPerMTok:   0.015,
		OutputPerMTok:     0.60,
		NoOffPeakDiscount: true,
	},
	"mimo-v2.6-flash": {
		InputMissPerMTok:  0.14,
		InputHitPerMTok:   0.0028,
		OutputPerMTok:     0.28,
		NoOffPeakDiscount: true,
	},
	"mimo-v2.6-pro": {
		InputMissPerMTok:  0.435,
		InputHitPerMTok:   0.003625,
		OutputPerMTok:     0.87,
		NoOffPeakDiscount: true,
	},
	"longcat-2.5": {
		InputMissPerMTok:  0.30,
		InputHitPerMTok:   0.006,
		OutputPerMTok:     1.20,
		NoOffPeakDiscount: true,
	},
	"hy4-flash": {
		InputMissPerMTok:  0.07,
		InputHitPerMTok:   0.003,
		OutputPerMTok:     0.281,
		NoOffPeakDiscount: true,
	},
	"hy4": {
		InputMissPerMTok:  0.834,
		InputHitPerMTok:   0.042,
		OutputPerMTok:     2.501,
		NoOffPeakDiscount: true,
	},
	"hy4.1-flash": {
		InputMissPerMTok:  0.035,
		InputHitPerMTok:   0.0015,
		OutputPerMTok:     0.1405,
		NoOffPeakDiscount: true,
	},
	"step-5": {
		InputMissPerMTok:  1.00,
		InputHitPerMTok:   0.10,
		OutputPerMTok:     2.70,
		NoOffPeakDiscount: true,
	},
	// Free rows need explicit zero cards, or the fallback would price them as
	// Flash.
	"beam-contributor": {
		NoOffPeakDiscount: true,
	},
	"iceman-contributor-free": {
		NoOffPeakDiscount: true,
	},
	// OpenDesign-exclusive rows (checked 2026-12-28 against
	// https://amr-api.open-design.ai/api/v1/public/model-prices; display-only
	// list prices for a monthly allowance).
	"claude-opus-4.8": {
		InputMissPerMTok:  5.00,
		InputHitPerMTok:   0.50,
		OutputPerMTok:     25.00,
		NoOffPeakDiscount: true,
	},
	"claude-opus-5": {
		InputMissPerMTok:  5.00,
		InputHitPerMTok:   0.50,
		OutputPerMTok:     25.00,
		NoOffPeakDiscount: true,
	},
	"claude-sonnet-5": {
		InputMissPerMTok:  2.00,
		InputHitPerMTok:   0.20,
		OutputPerMTok:     10.00,
		NoOffPeakDiscount: true,
	},
	"claude-sonnet-5.5": {
		InputMissPerMTok:  2.00,
		InputHitPerMTok:   0.20,
		OutputPerMTok:     10.00,
		NoOffPeakDiscount: true,
	},
	"claude-sonnet-5.6": {
		InputMissPerMTok:  2.00,
		InputHitPerMTok:   0.10,
		OutputPerMTok:     10.00,
		NoOffPeakDiscount: true,
	},
	"gpt-5.6-luna": {
		InputMissPerMTok:  0.20,
		InputHitPerMTok:   0.02,
		OutputPerMTok:     1.20,
		NoOffPeakDiscount: true,
	},
	"gpt-5.6-sol": {
		InputMissPerMTok:  5.00,
		InputHitPerMTok:   0.50,
		OutputPerMTok:     30.00,
		NoOffPeakDiscount: true,
	},
	"gpt-5.6-terra": {
		InputMissPerMTok:  2.00,
		InputHitPerMTok:   0.20,
		OutputPerMTok:     12.00,
		NoOffPeakDiscount: true,
	},
	"gpt-6-sol": {
		InputMissPerMTok:  2.00,
		InputHitPerMTok:   0.20,
		OutputPerMTok:     10.00,
		NoOffPeakDiscount: true,
	},
	"gpt-6.1-sol": {
		InputMissPerMTok:  2.00,
		InputHitPerMTok:   0.10,
		OutputPerMTok:     10.00,
		NoOffPeakDiscount: true,
	},
	"gpt-6.1-terra": {
		InputMissPerMTok:  1.00,
		InputHitPerMTok:   0.05,
		OutputPerMTok:     5.00,
		NoOffPeakDiscount: true,
	},
	"gpt-6.2-sol": {
		InputMissPerMTok:  2.00,
		InputHitPerMTok:   0.10,
		OutputPerMTok:     10.00,
		NoOffPeakDiscount: true,
	},
	"grok-4.5": {
		InputMissPerMTok:  2.00,
		InputHitPerMTok:   0.50,
		OutputPerMTok:     6.00,
		NoOffPeakDiscount: true,
	},
	"grok-4.6": {
		InputMissPerMTok:  2.00,
		InputHitPerMTok:   0.50,
		OutputPerMTok:     6.00,
		NoOffPeakDiscount: true,
	},
	"grok-4.7": {
		InputMissPerMTok:  2.00,
		InputHitPerMTok:   0.50,
		OutputPerMTok:     6.00,
		NoOffPeakDiscount: true,
	},
	"qwen3.7-max": {
		InputMissPerMTok:  2.50,
		InputHitPerMTok:   0.50,
		OutputPerMTok:     7.50,
		NoOffPeakDiscount: true,
	},
	"qwen4-max": {
		InputMissPerMTok:  1.50,
		InputHitPerMTok:   0.075,
		OutputPerMTok:     4.50,
		NoOffPeakDiscount: true,
	},
	"muse-ember-1.0": {
		InputMissPerMTok:  0.10,
		InputHitPerMTok:   0.004,
		OutputPerMTok:     0.50,
		NoOffPeakDiscount: true,
	},
	"muse-ember-1.1": {
		InputMissPerMTok:  0.10,
		InputHitPerMTok:   0.004,
		OutputPerMTok:     0.50,
		NoOffPeakDiscount: true,
	},
	"muse-spark-1.3": {
		InputMissPerMTok:  1.25,
		InputHitPerMTok:   0.15,
		OutputPerMTok:     4.25,
		NoOffPeakDiscount: true,
	},
	"muse-wonder": {
		InputMissPerMTok:  4.00,
		InputHitPerMTok:   0.20,
		OutputPerMTok:     20.00,
		NoOffPeakDiscount: true,
	},
	"seed-2.1-lite": {
		InputMissPerMTok:  0.11977,
		InputHitPerMTok:   0.02395,
		OutputPerMTok:     0.40423,
		NoOffPeakDiscount: true,
	},
	"seed-2.1-pro": {
		InputMissPerMTok:  0.8983,
		InputHitPerMTok:   0.17966,
		OutputPerMTok:     4.49149,
		NoOffPeakDiscount: true,
	},
	"seed-2.1-turbo": {
		InputMissPerMTok:  0.50,
		InputHitPerMTok:   0.10,
		OutputPerMTok:     2.50,
		NoOffPeakDiscount: true,
	},
	"seed-2.2-turbo": {
		InputMissPerMTok:  0.44765,
		InputHitPerMTok:   0.02238,
		OutputPerMTok:     2.23823,
		NoOffPeakDiscount: true,
	},
	// Display-only list value of an allowance plan. Ids shared with the Go
	// lane are not repeated (keyed by wire id); glm-5.3-flash therefore errs
	// 2× high here.
	"deepseek-v4.1-flash-eco": {
		InputMissPerMTok:  0.30,
		InputHitPerMTok:   0.006,
		OutputPerMTok:     1.20,
		NoOffPeakDiscount: true,
	},
	"glm-5.3-flashx": {
		InputMissPerMTok:  0.37,
		InputHitPerMTok:   0.075,
		OutputPerMTok:     1.25,
		NoOffPeakDiscount: true,
	},
	"claude-haiku-5.5": {
		InputMissPerMTok:  0.10,
		InputHitPerMTok:   0.01,
		OutputPerMTok:     0.50,
		NoOffPeakDiscount: true,
	},
	"gpt-6-luna": {
		InputMissPerMTok:  0.10,
		InputHitPerMTok:   0.01,
		OutputPerMTok:     0.50,
		NoOffPeakDiscount: true,
	},
}

// $0.75 per 1,000; only HTTP-200 calls are billable.
const searchPerCallUSD = 0.75 / 1000

// SearchCost returns the USD cost of n successful Search API calls.
// Failed requests cost nothing — pass only the count that returned 2xx.
func SearchCost(calls int) float64 {
	return float64(calls) * searchPerCallUSD
}

// List price: the temporary discount is deliberately not modelled, so the
// display never undercharges.
const asrPerHourUSD = 0.116

// The API bills per started second; the ceil is internal, so pass raw seconds.
func ASRCost(seconds float64) float64 {
	if seconds <= 0 {
		return 0
	}
	return math.Ceil(seconds) * asrPerHourUSD / 3600
}

// A billing character is one rune, Han counting two
// (deepseek.TTSBillableChars); discounts are not modelled.
const ttsPer10kCharsUSD = 0.45

// The response carries no count, so callers count locally, on successful calls
// only.
func TTSCost(billableChars int) float64 {
	if billableChars <= 0 {
		return 0
	}
	return float64(billableChars) * ttsPer10kCharsUSD / 10_000
}

// Billed once, at upload.
const parsePerPageUSD = 0.225 / 1000

// Returns 0 for pages <= 0; a missing server count must go through
// EstimateParsePages first.
func ParseCost(pages int) float64 {
	if pages <= 0 {
		return 0
	}
	return float64(pages) * parsePerPageUSD
}

// Derived from the API's published caps (100 MiB, 1000 pages), not a measured
// density.
const parseEstBytesPerPage int64 = 100 * (1 << 20) / 1000

// Fallback for when POST /files omits page_count (docs/pitfalls.md "POST
// /files 响应里没有page_count"). The result is a rough estimate and must be
// flagged as one by the caller.
func EstimateParsePages(bytes int64) int {
	if bytes <= 0 {
		return 0
	}
	// Divide-then-round-up (not (bytes+div-1)/div) so a pathological
	// near-MaxInt64 argument cannot overflow. The clamp happens in
	// int64 BEFORE the int conversion, so a 32-bit int can't wrap.
	pages := bytes / parseEstBytesPerPage
	if bytes%parseEstBytesPerPage != 0 {
		pages++
	}
	if pages > 1000 {
		pages = 1000
	}
	return int(pages)
}

const offPeakDiscount = 0.5

// Shanghai (CST = UTC+8) is DeepSeek's reference timezone. Exported so
// tests can construct local times consistently.
var Shanghai = time.FixedZone("CST", 8*60*60)

// Beijing time, weekdays. Chinese public holidays are deliberately ignored,
// which only overestimates cost.
const (
	peak1StartMins = 9 * 60
	peak1EndMins   = 12 * 60
	peak2StartMins = 14 * 60
	peak2EndMins   = 18 * 60
)

// CurrentTier reports the pricing tier in effect at the given instant.
// Pass time.Now() in production; tests pass a fixed instant.
func CurrentTier(now time.Time) Tier {
	b := now.In(Shanghai)
	if wd := b.Weekday(); wd == time.Saturday || wd == time.Sunday {
		return TierOffPeak
	}
	mins := b.Hour()*60 + b.Minute()
	if (mins >= peak1StartMins && mins < peak1EndMins) ||
		(mins >= peak2StartMins && mins < peak2EndMins) {
		return TierStandard
	}
	return TierOffPeak
}

// Runtime overrides win; unknown models fall back to V4.1-Flash rates, which
// is also what retired Flash ids are billed at.
func PricingFor(model string, tier Tier) ModelPricing {
	p, ok := LookupRate(model)
	if !ok {
		p = standardRates[deepseek.ModelV41Flash]
	}
	if tier == TierOffPeak && !p.NoOffPeakDiscount {
		p.InputMissPerMTok *= offPeakDiscount
		p.InputHitPerMTok *= offPeakDiscount
		p.OutputPerMTok *= offPeakDiscount
	}
	return p
}

// Locked because PricingFor runs while a background refresh may be installing
// a new table.
var (
	overrideMu sync.RWMutex
	overrides  map[string]ModelPricing
)

// Installed cards are forced flat-rate: a subscription lane has no peak clock.
func SetModelRates(m map[string]ModelPricing) {
	clean := make(map[string]ModelPricing, len(m))
	for id, card := range m {
		if card.InputMissPerMTok < 0 || card.InputHitPerMTok < 0 || card.OutputPerMTok < 0 {
			continue
		}
		card.NoOffPeakDiscount = true
		clean[id] = card
	}
	overrideMu.Lock()
	defer overrideMu.Unlock()
	if len(clean) == 0 {
		overrides = nil
		return
	}
	overrides = clean
}

// The bool distinguishes a real card from the fallback.
func LookupRate(model string) (ModelPricing, bool) {
	overrideMu.RLock()
	defer overrideMu.RUnlock()
	if p, ok := overrides[model]; ok {
		return p, true
	}
	p, ok := standardRates[model]
	return p, ok
}

// Cost returns the USD cost of running one Usage block at the given
// tier. Cache-hit input tokens are accounted at the (much cheaper) hit
// rate; this is where seek's prefix-cache optimisation shows up.
func Cost(model string, tier Tier, u deepseek.Usage) float64 {
	p := PricingFor(model, tier)
	const million = 1_000_000.0
	return float64(u.PromptCacheMissTokens)*p.InputMissPerMTok/million +
		float64(u.PromptCacheHitTokens)*p.InputHitPerMTok/million +
		float64(u.CompletionTokens)*p.OutputPerMTok/million
}

// TierLabel is a short display string.
func TierLabel(t Tier) string {
	switch t {
	case TierOffPeak:
		return "off-peak -50%"
	default:
		return "peak"
	}
}

func NextTransition(now time.Time) (Tier, time.Time) {
	b := now.In(Shanghai)
	// From a weekend the next transition is Monday 09:00, not the nearest
	// calendar boundary.
	if wd := b.Weekday(); wd == time.Saturday || wd == time.Sunday {
		next := time.Date(b.Year(), b.Month(), b.Day(), 9, 0, 0, 0, Shanghai).AddDate(0, 0, 1)
		for next.Weekday() != time.Monday {
			next = next.AddDate(0, 0, 1)
		}
		return TierStandard, next
	}
	at := func(hour, min int) time.Time {
		return time.Date(b.Year(), b.Month(), b.Day(), hour, min, 0, 0, Shanghai)
	}
	mins := b.Hour()*60 + b.Minute()

	switch {
	case mins < peak1StartMins: // [00:00, 09:00) off-peak → peak 1
		return TierStandard, at(9, 0)
	case mins < peak1EndMins: // [09:00, 12:00) peak 1 → off-peak
		return TierOffPeak, at(12, 0)
	case mins < peak2StartMins: // [12:00, 14:00) off-peak → peak 2
		return TierStandard, at(14, 0)
	case mins < peak2EndMins: // [14:00, 18:00) peak 2 → off-peak
		return TierOffPeak, at(18, 0)
	default: // [18:00, 24:00) off-peak → peak 1 tomorrow
		// Tomorrow may be Saturday (Friday evening) — skip the
		// whole weekend to Monday 09:00.
		next := at(9, 0).AddDate(0, 0, 1)
		for next.Weekday() == time.Saturday || next.Weekday() == time.Sunday {
			next = next.AddDate(0, 0, 1)
		}
		return TierStandard, next
	}
}

func FormatCost(usd float64) string {
	switch {
	case usd == 0:
		return "$0"
	case usd < 0.01:
		return fmt.Sprintf("$%.4f", usd)
	case usd < 1:
		return fmt.Sprintf("$%.3f", usd)
	default:
		return fmt.Sprintf("$%.2f", usd)
	}
}
