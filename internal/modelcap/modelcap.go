// Package modelcap answers capability questions about a model id — today "does
// this model accept image input" (Vision), "does it accept document file
// input" (Files), and "which provider lane speaks this id" (lane.go's LaneOf).
//
// Grants are ADDITIVE by design — there is no way to revoke a model's
// capability. A false can't be told apart from a missing field (a catalogue
// cache written by an older binary has no capability key at all), so "revoke
// everything the fresh list doesn't mention" would demote working models on
// the first start after an upgrade. The static table is the deny-by-default
// floor; the catalogue may only promote.
//
// Unknown ids are NOT capable: sending an attachment to a model that answers
// 400 costs the whole turn, while the in-band note costs a line of prose.
package modelcap

import "sync"

type dimension struct {
	static map[string]bool
	mu     sync.RWMutex
	grants map[string]bool // model id → capability granted (promotions only)
}

// Grants only add, never revoke. Locked because a background refresh writes
// while per-turn gates read.
func (d *dimension) set(m map[string]bool) {
	clean := make(map[string]bool, len(m))
	for id, ok := range m {
		if id != "" && ok {
			clean[id] = true
		}
	}
	d.mu.Lock()
	if len(clean) == 0 {
		d.grants = nil
	} else {
		d.grants = clean
	}
	d.mu.Unlock()
}

// has answers the capability question: a grant wins over the static
// table; an id in neither is not capable.
func (d *dimension) has(model string) bool {
	if model == "" {
		return false
	}
	d.mu.RLock()
	granted := d.grants[model]
	d.mu.RUnlock()
	return granted || d.static[model]
}

// Explicit ids only, never substring matching: vendors rotate suffixes and a
// pattern would drift into a 400.
var visionModels = map[string]bool{
	// DeepSeek: V4.1 Flash made vision native on the default model
	// (2026-09-10). Retired ids (-flash-vision-exp and friends) are
	// plain unknowns and stay absent.
	"deepseek-flash": true,
	// The OpenCode Go and OpenDesign wire id for the same model.
	"deepseek-v4.1-flash": true,
	// The second-tier lanes' curated defaults and their picker siblings
	// (internal/tui commands.go knownModelsForProvider, cmd/seek
	// acpLaneModels).
	"claude-sonnet-4-20250514":   true,
	"claude-3-5-sonnet-20241022": true,
	"gpt-4o":                     true,
	"gpt-4o-mini":                true,
	"gemini-2.0-flash":           true,
	"gemini-1.5-pro":             true,
	// Each row was probed with a real image. deepseek-v4.1-flash-eco is here
	// although the gateway declares it text-only: it answered the image.
	"deepseek-v4.1-flash-eco": true,
	"glm-5.3-flash":           true,
	"glm-5.3-flashx":          true,
	"claude-haiku-5.5":        true,
	"gpt-6-luna":              true,
	"kimi-k2.7-code":          true,
	"minimax-m3.1-flash":      true,
	"mimo-v2.6-flash":         true,
	"mimo-v2.6-pro":           true,
	// OpenCode Go 2026-12-28 catalogue modalities.input (image/jpeg, …).
	"glm-5.4":                  true,
	"minimax-m4":               true,
	"deepseek-v4.1-flash-fast": true,
	// kimi-k3 / kimi-k3.1-pro / kimi-k3.2-flash: declared image+video on both
	// gateways; k3.2-flash and k3.2-flash-eco also probed with a real blue PNG
	// on OpenDesign 2026-12-28 (answered "blue").
	"kimi-k3":             true,
	"kimi-k3.1-pro":       true,
	"kimi-k3.2-flash":     true,
	"kimi-k3.2-flash-eco": true,
	// OpenDesign 2026-12-28 gateway input_modalities includes image.
	"claude-opus-4.8":   true,
	"claude-opus-5":     true,
	"claude-sonnet-5":   true,
	"claude-sonnet-5.5": true,
	"claude-sonnet-5.6": true,
	"gpt-5.6-luna":      true,
	"gpt-5.6-sol":       true,
	"gpt-5.6-terra":     true,
	"gpt-6-sol":         true,
	"gpt-6.1-sol":       true,
	"gpt-6.1-terra":     true,
	"gpt-6.2-sol":       true,
	"grok-4.5":          true,
	"grok-4.6":          true,
	"grok-4.7":          true,
	"qwen4-max":         true,
	"hy4":               true,
	"hy4-flash":         true,
	"hy4.1-flash":       true,
}

// Which document formats each wire accepts is a transport fact (pkg/llm), not
// decided here.
var fileModels = map[string]bool{
	"deepseek-flash":             true,
	"deepseek-v4.1-flash":        true,
	"claude-sonnet-4-20250514":   true,
	"claude-3-5-sonnet-20241022": true,
	"gpt-4o":                     true,
	"gpt-4o-mini":                true,
	"gemini-2.0-flash":           true,
	"gemini-1.5-pro":             true,
	// KNOWN LIMITATION: the table is keyed by wire id, and OpenDesign silently
	// drops the `file` part for deepseek-v4.1-flash, so a document there
	// reaches the model as nothing (docs/pitfalls).
	"claude-haiku-5.5": true,
	"glm-5.3-flashx":   true,
	"gpt-6-luna":       true,
}

var (
	vision = dimension{static: visionModels}
	files  = dimension{static: fileModels}
)

// Sanctioned caller: internal/opencatalog.
func SetVision(m map[string]bool) { vision.set(m) }

// Vision reports whether model natively accepts image content parts.
// A grant wins over the static table; an id in neither is not vision.
func Vision(model string) bool { return vision.has(model) }

// SetFiles installs the runtime document-input grants (same contract
// as SetVision; sanctioned caller internal/opencatalog).
func SetFiles(m map[string]bool) { files.set(m) }

// Files reports whether model natively accepts document file input on
// its lane. A grant wins over the static table; an id in neither is
// not file-capable.
func Files(model string) bool { return files.has(model) }
