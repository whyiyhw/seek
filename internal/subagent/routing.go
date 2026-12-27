package subagent

import (
	"fmt"
	"strings"

	"github.com/whyiyhw/seek/internal/modelcap"
	"github.com/whyiyhw/seek/internal/pricing"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// Key availability is NOT resolved here — Manager validates names against this
// table; the Runner (cmd/seek's buildSubagentRunner) maps the resolved name
// onto a live client via its injected route table and fails the spawn with a
// structured error when the lane has no configured API key.

// Provider lane names accepted by the `agent` tool's provider param.
// Wire-format strings — additions must extend the tool schema's enum
// AND the route table in cmd/seek in lock-step.
const (
	// ProviderDeepSeek is the first-class DeepSeek lane (pkg/deepseek
	// client, cache metadata).
	ProviderDeepSeek = "deepseek"
	// ProviderGLM is Zhipu's GLM lane (pkg/llm/compatible on the
	// pinned bigmodel.cn endpoint, default glm-5.3).
	ProviderGLM      = "glm"
	ProviderOpenCode = "opencode"
	// Its menu overlaps the Go lane's on several wire ids — that is fine here,
	// because routing is keyed by (provider, model): both lanes list the
	// shared ids under their own entry.
	ProviderOpenDesign = "opendesign"
)

// providerOrder is the deterministic lane order used for MODEL-ONLY
// inference (a spawn that names a model but no provider). It exists
// because knownModels is a map: iterating it made the inferred lane
// depend on Go's map order, which is randomised per run — and now that
// two lanes share several wire ids (deepseek-v4.1-flash, deepseek-v4-pro,
// kimi-k2.7-code, …) a randomised answer would route the same call to
// different gateways on different runs. The order is the OLDER claim
// first, matching modelcap.LaneOf's documented tie-break for shared ids.
var providerOrder = []string{ProviderDeepSeek, ProviderGLM, ProviderOpenCode, ProviderOpenDesign}

// Slice order matters: the first entry is the lane's default model (used when
// provider is given without model).
//
// A model id must appear under its OWN provider entry — ids from another lane
// are rejected so a call can never silently bill the wrong rate card
// (pricing.Cost keys off the model id; deepseek ids on the GLM lane would fall
// to the DeepSeek-Flash fallback and misprice). Listing the same id under both
// subscription lanes is legal and intended: ResolveRoute validates the
// (provider, model) PAIR, so naming the provider is what picks the gateway.
var knownModels = map[string][]string{
	// The official API accepts a closed set of names; v4-pro must be here, or
	// a cross-lane "pass provider=deepseek" hint would be refused again.
	ProviderDeepSeek:   {deepseek.ModelV41Flash, pricing.ModelV4Pro},
	ProviderGLM:        {pricing.ModelGLM53},
	ProviderOpenCode:   menuIDs(pricing.OpenCodeGoModels),
	ProviderOpenDesign: menuIDs(pricing.OpenDesignModels),
}

// menuIDs expands a lane menu into the routing table's shape, preserving row
// order so the lane's own default (row 0) stays the provider-only default.
// Legal for the reason above: the entry is a routing ALLOW-LIST of (provider,
// model) pairs, not a claim about which lane owns an id.
func menuIDs(rows []pricing.LaneModel) []string {
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.ID)
	}
	return out
}

// Route is the resolved per-spawn routing decision. Empty Provider
// means "inherit the parent session's provider/model unchanged" — the
// pre-routing path, byte-identical to v0.6.0 behaviour.
type Route struct {
	Provider string
	// Model is the resolved model id ("" = inherit parent's session
	// model; non-empty whenever Provider is non-empty).
	Model string
}

// ResolveRoute validates the raw provider/model params from a spawn
// call and fills in defaults:
//
//   - both empty          → inherit parent (Route{})
//   - provider only       → lane's default model
//   - model only          → provider inferred from the model id
//   - both                → model must belong to the named provider
//
// Unknown provider names and model ids that don't appear in the table
// return an error — surfaced by Manager.Spawn as a wire-format
// [agent: failed reason=spawn_error] result BEFORE any index event is
// written (the spawn never happened).
func ResolveRoute(provider, model string) (Route, error) {
	if provider == "" && model == "" {
		return Route{}, nil
	}
	if provider == "" {
		// The lane authority comes FIRST (modelcap.LaneOf) because a bare id
		// carries no lane: the two subscription menus overlap on most wire
		// ids, and LaneOf applies the documented tie-breaks (shared first-tier
		// ids, then the older gateway claim) — the same answer every display
		// surface shows.
		//
		// Beyond the menus, LaneOf's vendor-prefix fallback is what lets the
		// first-tier lanes keep their FREE-FORM ids: a model-only
		// "deepseek-v4-flash" (a retired id the official API still
		// server-routes) resolves to deepseek even though no entry lists it,
		// which is exactly what ACP's lane restore relies on (applyLane
		// re-points the lane from the session's model id).
		if lane, _ := modelcap.LaneOf(model); lane != "" {
			if _, routable := knownModels[lane]; routable {
				return Route{Provider: lane, Model: model}, nil
			}
		}
		// Fallback: table scan in providerOrder (NOT map order) so a
		// table-only id — one LaneOf has never heard of — always infers the
		// same lane. A model that belongs to no lane is an error (not a
		// parent-model guess): the caller named a model seek can't route.
		for _, p := range providerOrder {
			for _, m := range knownModels[p] {
				if m == model {
					return Route{Provider: p, Model: m}, nil
				}
			}
		}
		return Route{}, fmt.Errorf("unknown model %q — known: %s", model, allKnownModels())
	}
	models, ok := knownModels[provider]
	if !ok {
		return Route{}, fmt.Errorf("unknown provider %q — valid: %s", provider, strings.Join(providerOrder, ", "))
	}
	if model == "" {
		return Route{Provider: provider, Model: models[0]}, nil
	}
	for _, m := range models {
		if m == model {
			return Route{Provider: provider, Model: m}, nil
		}
	}
	// The leading phrase stays "does not belong to provider" — it is wire
	// format to callers that substring-match it.
	//
	// "pass provider=" is emitted ONLY when following it succeeds (c_tnzudu
	// ③): a refusal that advises an action which is itself refused is a dead
	// end wearing a hint's clothes.
	if lane, _ := modelcap.LaneOf(model); lane != "" && lane != provider {
		if laneListsModel(lane, model) {
			return Route{}, fmt.Errorf("model %q does not belong to provider %q — it belongs to lane %q; pass provider=%q (a gateway wire id sent to another lane answers an upstream error that costs the whole turn). %q offers: %s",
				model, provider, lane, lane, provider, joinModels(models))
		}
		return Route{}, fmt.Errorf("model %q does not belong to provider %q — the id belongs to lane %q, but no subagent route entry lists it, so naming that lane would not help. %q offers: %s",
			model, provider, lane, provider, joinModels(models))
	}
	return Route{}, fmt.Errorf("model %q does not belong to provider %q — known: %s",
		model, provider, joinModels(models))
}

// laneListsModel reports whether lane's OWN routing entry carries model —
// i.e. whether "pass provider=<lane>" is actually actionable. Model-only
// inference can name a lane that cannot spawn the id by name (see the
// cross-lane refusal above), so the hint and the table must agree; this is
// the one place that answers it, so a menu row added later can never leave
// a stale hint behind.
func laneListsModel(lane, model string) bool {
	models, ok := knownModels[lane]
	if !ok {
		return false
	}
	for _, m := range models {
		if m == model {
			return true
		}
	}
	return false
}

// Walks providerOrder so the text is stable run to run — the map it reads from
// is not. Ids carried by more than one lane (the subscription menus overlap
// heavily) are printed once: the list is a hint about what exists, and
// repeating a member per lane buries it.
func allKnownModels() string {
	var out strings.Builder
	seen := make(map[string]bool, 64)
	for _, p := range providerOrder {
		for _, m := range knownModels[p] {
			if seen[m] {
				continue
			}
			seen[m] = true
			if out.Len() > 0 {
				out.WriteString(", ")
			}
			out.WriteString(m)
		}
	}
	return out.String()
}

func joinModels(models []string) string {
	var out strings.Builder
	for i, m := range models {
		if i > 0 {
			out.WriteString(", ")
		}
		out.WriteString(m)
	}
	return out.String()
}
