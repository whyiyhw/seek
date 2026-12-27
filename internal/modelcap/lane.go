package modelcap

// The wire id is the only key at display time, so ids shared by both gateways
// resolve to the Go lane; an opendesign session on a shared id shows the wrong
// lane chip.

import "github.com/whyiyhw/seek/internal/pricing"

// The ids are the --provider config names.
const (
	LaneOpenCode   = "opencode"
	LaneOpenDesign = "opendesign"
)

// laneLabels pairs each lane id (the config provider name) with the
// human-readable label display surfaces render. Chinese labels match the
// web page's language; ids stay ASCII for any future keyed consumer.
var laneLabels = []struct{ id, label, prefix string }{
	{"deepseek", "DeepSeek 直连", "deepseek-"},
	{"glm", "GLM", "glm-"},
	{"anthropic", "Anthropic", "claude-"},
	{"openai", "OpenAI", "gpt-"},
	{"gemini", "Gemini", "gemini-"},
}

// Go-pool ids that resolve to their first-tier lane, whose rate card applies;
// mirrors opencatalog.directLaneIDs.
var sharedFirstTier = map[string]string{
	"glm-5.3":         "glm",
	"deepseek-v4-pro": "deepseek",
}

// goPoolIDs is the OpenCode Go lane's menu, indexed once at init.
var goPoolIDs = func() map[string]bool {
	m := make(map[string]bool, len(pricing.OpenCodeGoModels))
	for _, row := range pricing.OpenCodeGoModels {
		m[row.ID] = true
	}
	return m
}()

// openDesignIDs is the OpenDesign Cloud lane's menu, indexed once at
// init. Checked AFTER goPoolIDs so a shared id keeps resolving to the Go
// lane (see the known-ambiguity note above).
var openDesignIDs = func() map[string]bool {
	m := make(map[string]bool, len(pricing.OpenDesignModels))
	for _, row := range pricing.OpenDesignModels {
		m[row.ID] = true
	}
	return m
}()

// LaneOf reports the provider lane speaking model's wire id and its
// display label. Both are "" for an unknown id (or empty model) — callers
// hide the lane surface rather than guess.
func LaneOf(model string) (lane, label string) {
	if model == "" {
		return "", ""
	}
	if id, ok := sharedFirstTier[model]; ok {
		return id, laneLabel(id)
	}
	if goPoolIDs[model] {
		return LaneOpenCode, "OpenCode 网关"
	}
	if openDesignIDs[model] {
		return LaneOpenDesign, "OpenDesign 网关"
	}
	for _, l := range laneLabels {
		if len(model) > len(l.prefix) && model[:len(l.prefix)] == l.prefix {
			return l.id, l.label
		}
	}
	return "", ""
}

// Serves reports whether the lane's own menu carries model. Startup gates must
// use it, not LaneOf, which resolves shared ids to opencode. First-tier lanes
// return false.
func Serves(lane, model string) bool {
	if lane == "" || model == "" {
		return false
	}
	switch lane {
	case LaneOpenCode:
		return goPoolIDs[model]
	case LaneOpenDesign:
		return openDesignIDs[model]
	}
	return false
}

// The gateway lanes are answered here: an empty-prefix row in laneLabels would
// break LaneOf's prefix matching.
func LaneLabel(id string) string {
	switch id {
	case LaneOpenCode:
		return "OpenCode 网关"
	case LaneOpenDesign:
		return "OpenDesign 网关"
	}
	for _, l := range laneLabels {
		if l.id == id {
			return l.label
		}
	}
	return ""
}

// laneLabel is the internal spelling LaneOf uses for first-tier ids.
func laneLabel(id string) string { return LaneLabel(id) }
