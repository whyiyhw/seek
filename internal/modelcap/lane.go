package modelcap

// Lane determination: which provider lane speaks a given model wire id.
// The web ContextMeter's lane chip (W5 card c_oyp2qf) is the first display
// consumer; the question is the same shape as Vision — "a model-level fact
// a surface needs without knowing any provider package" — so it lives here
// next to the capability table, per the AGENTS.md rule that model facts
// don't live in whichever provider package shipped them first.
//
// The wire id is the only key available at the point of display (the serve
// process never sees the child's --provider; it only sees agent_start's
// model id), so lane membership is resolved BY ID:
//
//   - shared ids first ("glm-5.3", "deepseek-v4-pro" also sit in the Go
//     pool but their rate card belongs to the first-tier lane — the same
//     tie-break internal/opencatalog's directLaneIDs makes for pricing);
//   - then the Go pool (pricing.OpenCodeGoModels — the lane's menu, the
//     one authoritative list; no second table here);
//   - then the OpenDesign pool (pricing.OpenDesignModels), for the ids it
//     does not share with the Go lane;
//   - then vendor prefixes for the curated second-tier defaults;
//   - anything else is unknown (""), and the display surface hides.
//
// KNOWN AMBIGUITY: the two subscription gateways share most of their
// menu (deepseek-v4.1-flash, glm-5.3-flash, kimi-k2.7-code, …), and the
// wire id is the only key a display surface has. Shared ids resolve to
// the Go lane, which is the OLDER claim and keeps this function's
// existing answers byte-identical; a session actually running on
// --provider=opendesign with a shared id therefore shows the wrong lane
// chip. Telling them apart needs the provider name threaded into the
// event, not a smarter table here.

import "github.com/whyiyhw/seek/internal/pricing"

// Lane ids for the two subscription-gateway lanes. Exported because a
// caller that only has a model id must be able to ask "does this id carry
// a gateway lane?" without re-spelling the strings: c_dxrjjl's ACP startup
// gate and internal/subagent's cross-lane refusal both compare against
// these. The ids are the config provider names (--provider values).
const (
	// LaneOpenCode is the OpenCode Go subscription lane.
	LaneOpenCode = "opencode"
	// LaneOpenDesign is the OpenDesign Cloud subscription lane.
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

// sharedFirstTier lists Go-pool ids whose rate card belongs to a
// first-tier lane (opencatalog.directLaneIDs, mirrored here because that
// map is unexported and about pricing installs, not display). They resolve
// to their first-tier lane even though the pool also carries them.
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

// Serves reports whether the lane's own MENU carries model — the
// routing companion to LaneOf. The two questions are different, and the
// difference is load-bearing for c_dxrjjl:
//
//   - LaneOf answers "which lane OWNS this wire id?" and resolves shared
//     ids to their older claim (opencode), because a display surface only
//     has the id;
//   - Serves answers "can this lane actually address it?" — both
//     subscription gateways carry deepseek-v4.1-flash / deepseek-v4-pro /
//     kimi-k2.7-code / …, so an OpenDesign session on a shared id is
//     perfectly valid even though LaneOf names the Go lane.
//
// A startup gate must use this, not LaneOf alone: refusing
// --provider=opendesign + deepseek-v4.1-flash would reject the OpenDesign
// lane's own default model. First-tier lanes resolve false — their menus
// live in their provider packages, and a gateway id sent there is exactly
// the mismatch worth refusing.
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

// LaneLabel resolves a lane id (the config provider name) to its
// display label ("" when unknown). The two subscription gateways have no
// vendor prefix, so they are answered here rather than from laneLabels
// (which drives prefix matching in LaneOf and must not gain a
// empty-prefix row). Consumers: the ACP/web model dropdowns' lane
// headers and the settings panel's provider select (c_o4v4h7).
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
