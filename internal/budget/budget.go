// Package budget exposes per-model context-window limits and warning
// thresholds. The table is compiled in (no TTY probes); internal/opencatalog
// may refresh it through SetLimits.
package budget

import "sync"

// contextLimits is the context size in tokens per model; unlisted models get
// Default.
var contextLimits = map[string]int{
	"deepseek-flash": 1_000_000,
	// M6 additions (already declared so the surface doesn't shift
	// when the second-tier providers light up).
	"claude-3-5-sonnet-20241022": 200_000,
	"claude-sonnet-4-20250514":   200_000,
	"gpt-4o":                     128_000,
	"gpt-4o-mini":                128_000,
	"gemini-2.0-flash":           1_000_000,
	"gemini-1.5-pro":             2_000_000,
	// GLM lane (per-agent routing, feature-orchestration.md D9):
	// glm-5.3 on open.bigmodel.cn ships a single 1M-context tier —
	// same source as the pricing table's GLM row.
	"glm-5.3":                  1_000_000,
	"deepseek-v4.1-flash":      1_000_000,
	"deepseek-v4-pro":          1_000_000,
	"glm-5.3-flash":            1_000_000,
	"glm-5.4":                  1_000_000,
	"glm-5.3-fast":             1_000_000,
	"kimi-k3":                  1_048_576,
	"kimi-k3.1-pro":            1_048_576,
	"kimi-k3.1-pro-fast":       1_048_576,
	"kimi-k3.2-flash":          1_048_576,
	"kimi-k2.7-code":           262_144, // left both menus (still probed live on OpenDesign)
	"minimax-m3.1-flash":       1_000_000,
	"minimax-m4":               1_000_000,
	"mimo-v2.6-flash":          1_048_576,
	"mimo-v2.6-pro":            1_048_576,
	"longcat-2.5":              1_000_000,
	"hy4":                      1_048_576,
	"hy4-flash":                1_048_576,
	"step-5":                   1_000_000,
	"deepseek-v4.1-flash-fast": 1_000_000,
	// Free (time-limited) pool rows — same source, same field.
	"beam-contributor":        1_048_576,
	"iceman-contributor-free": 1_048_576,
	"deepseek-v4.1-flash-eco": 1_048_000,
	"glm-5.3-flashx":          1_000_000,
	"claude-haiku-5.5":        1_000_000,
	"gpt-6-luna":              1_050_000,
	// OpenDesign Cloud menu rows (2026-12-28 GET /v1/models context_limit).
	"kimi-k3.2-flash-eco": 1_048_000,
	"claude-opus-4.8":     1_000_000,
	"claude-opus-5":       1_000_000,
	"claude-sonnet-5":     1_000_000,
	"claude-sonnet-5.5":   1_000_000,
	"claude-sonnet-5.6":   1_000_000,
	"gpt-5.6-luna":        1_050_000,
	"gpt-5.6-sol":         1_050_000,
	"gpt-5.6-terra":       1_050_000,
	"gpt-6-sol":           1_050_000,
	"gpt-6.1-sol":         1_050_000,
	"gpt-6.1-terra":       1_050_000,
	"gpt-6.2-sol":         1_050_000,
	"grok-4.5":            500_000,
	"grok-4.6":            500_000,
	"grok-4.7":            500_000,
	"qwen3.7-max":         1_000_000,
	"qwen4-max":           1_000_000,
	"hy4.1-flash":         1_048_000,
	"muse-ember-1.0":      1_048_000,
	"muse-ember-1.1":      1_048_000,
	"muse-spark-1.3":      1_048_000,
	"muse-wonder":         1_048_000,
	"seed-2.1-lite":       1_048_000,
	"seed-2.1-pro":        1_048_000,
	"seed-2.1-turbo":      262_000,
	"seed-2.2-turbo":      1_048_000,
}

// Default is the window assumed for an unknown model.
const Default = 128_000

// Guarded because Limit runs on the render path while a background refresh may
// be installing overrides.
var (
	overrideMu sync.RWMutex
	overrides  map[string]int
)

// SetLimits installs a runtime limit override; nil clears it. Sanctioned
// caller: internal/opencatalog (see the package comment). Values <= 0 are
// dropped — a zero window would make Classify divide by zero.
func SetLimits(m map[string]int) {
	clean := make(map[string]int, len(m))
	for id, v := range m {
		if v > 0 {
			clean[id] = v
		}
	}
	overrideMu.Lock()
	defer overrideMu.Unlock()
	if len(clean) == 0 {
		overrides = nil
		return
	}
	overrides = clean
}

// Known returns model's explicit window without the Default fallback, to tell
// catalogued from guessed.
func Known(model string) (int, bool) {
	overrideMu.RLock()
	defer overrideMu.RUnlock()
	if v, ok := overrides[model]; ok {
		return v, true
	}
	v, ok := contextLimits[model]
	return v, ok
}

// Limit returns the context window size for a model. Unknown models
// fall back to Default.
func Limit(model string) int {
	if v, ok := Known(model); ok {
		return v
	}
	return Default
}

// outputLimits is the completion-token ceiling per model; exceeding it is a
// hard 400. An absent model is unknown, not zero.
var outputLimits = map[string]int{
	// DeepSeek V4.1 Flash — "1M context / 384K max output"
	// (pkg/deepseek/types.go's model comment, api-docs.deepseek.com).
	// Same number on the OpenCode Go gateway's own row.
	"deepseek-flash":      384_000,
	"deepseek-v4.1-flash": 384_000,
	"deepseek-v4-pro":     384_000,
	// Curated second-tier defaults. These are the rows that actually
	// bite: each caps output BELOW pkg/agent's 64K effort budget, so
	// without an entry /effort max would 400 them.
	"claude-sonnet-4-20250514":   64_000,
	"claude-3-5-sonnet-20241022": 8_192,
	"gpt-4o":                     16_384,
	"gpt-4o-mini":                16_384,
	"gemini-2.0-flash":           8_192,
	"gemini-1.5-pro":             8_192,
	// OpenDesign Cloud lane rows whose caps are below 64K (or shared models
	// whose OpenDesign max_completion_tokens is 32K while the Go pool reports
	// higher — the lower number is the only safe compiled floor when the
	// dynamic catalogue is not installed).
	"claude-haiku-5.5":    64_000,
	"glm-5.3-flash":       32_000,
	"kimi-k3":             32_000,
	"kimi-k3.1-pro":       32_000,
	"kimi-k3.1-pro-fast":  32_000,
	"kimi-k3.2-flash":     32_000,
	"kimi-k3.2-flash-eco": 32_000,
	"minimax-m4":          32_000,
	"hy4":                 64_000,
	"hy4-flash":           64_000,
	"hy4.1-flash":         32_000,
	"claude-opus-4.8":     32_000,
	"claude-opus-5":       32_000,
	"claude-sonnet-5":     32_000,
	"claude-sonnet-5.6":   32_000,
	"gpt-5.6-luna":        32_000,
	"gpt-5.6-sol":         32_000,
	"gpt-5.6-terra":       32_000,
	"gpt-6-sol":           32_000,
	"gpt-6.2-sol":         32_000,
	"grok-4.5":            32_000,
	"grok-4.6":            32_000,
	"qwen3.7-max":         32_000,
	"qwen4-max":           32_000,
	"muse-spark-1.3":      32_000,
	"muse-wonder":         32_000,
	"seed-2.1-lite":       32_000,
	"seed-2.1-pro":        32_000,
	"seed-2.1-turbo":      32_000,
	"seed-2.2-turbo":      32_000,
}

var (
	outputMu       sync.RWMutex
	overrideOutput map[string]int
)

// SetOutputLimits installs a runtime completion-cap override; nil clears
// it. Sanctioned caller: internal/opencatalog. Values <= 0 are dropped
// (an absent cap and a zero cap must not be confused).
func SetOutputLimits(m map[string]int) {
	clean := make(map[string]int, len(m))
	for id, v := range m {
		if v > 0 {
			clean[id] = v
		}
	}
	outputMu.Lock()
	defer outputMu.Unlock()
	if len(clean) == 0 {
		overrideOutput = nil
		return
	}
	overrideOutput = clean
}

// OutputLimit returns a model's completion-token ceiling; on false, keep your
// own budget rather than clamp to a guess.
func OutputLimit(model string) (int, bool) {
	outputMu.RLock()
	defer outputMu.RUnlock()
	if v, ok := overrideOutput[model]; ok {
		return v, true
	}
	v, ok := outputLimits[model]
	return v, ok
}

// Severity describes how worried seek should be about a given token
// usage relative to the model's context window.
type Severity int

const (
	SeverityOK Severity = iota
	SeverityWarn
	SeverityCritical
)

// Warning thresholds as fractions of the window; kept low so /compact is
// suggested early enough to act on.
const (
	WarnFraction     = 0.60
	CriticalFraction = 0.75
)

// warnRatioOfCritical puts the warning at 80% of the critical point; with the
// compiled defaults that reproduces WarnFraction.
const warnRatioOfCritical = 0.8

// AutoCompactAt returns the trigger in tokens: an explicit count wins, else
// fraction of the model's window; <= 0 means disabled. fraction > 1 never
// fires, deliberately unclamped.
func AutoCompactAt(model string, tokens int, fraction float64) int {
	if tokens > 0 {
		return tokens
	}
	if fraction <= 0 {
		return 0
	}
	limit := Limit(model)
	if limit <= 0 {
		return 0
	}
	return int(float64(limit) * fraction)
}

// ClassifyAt is Classify with an explicit critical threshold in tokens;
// criticalAt <= 0 falls back to Classify.
func ClassifyAt(model string, usedTokens, criticalAt int) Severity {
	if criticalAt <= 0 {
		return Classify(model, usedTokens)
	}
	switch {
	case usedTokens >= criticalAt:
		return SeverityCritical
	case float64(usedTokens) >= warnRatioOfCritical*float64(criticalAt):
		return SeverityWarn
	default:
		return SeverityOK
	}
}

// Classify returns the severity for usedTokens against the given
// model's limit.
func Classify(model string, usedTokens int) Severity {
	limit := Limit(model)
	if limit <= 0 {
		return SeverityOK
	}
	frac := float64(usedTokens) / float64(limit)
	switch {
	case frac >= CriticalFraction:
		return SeverityCritical
	case frac >= WarnFraction:
		return SeverityWarn
	default:
		return SeverityOK
	}
}

// Fraction returns the raw usedTokens/limit ratio, clipped to [0,1+]
// (callers shouldn't depend on it being capped — overshoot is a
// signal).
func Fraction(model string, usedTokens int) float64 {
	limit := Limit(model)
	if limit <= 0 {
		return 0
	}
	return float64(usedTokens) / float64(limit)
}
