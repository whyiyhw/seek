package main

// acp_effort.go — the reasoning-effort select on the ACP lane (c_zbxkgu
// item 3). Paseo sessions used to run at the process default ("max")
// forever: the TUI's /effort had no protocol counterpart. The select rides
// the same configOptions channel as the model dropdown, with the schema's
// `thought_level` category — the one Paseo's ACP provider reads for its
// thinking picker (acp-agent.js deriveSessionThinking / setThinkingOption).
//
// What effort changes on the wire: DeepSeek request PARAMS only —
// `reasoning_effort`, `thinking`, and the derived `max_tokens` (pkg/agent
// turnMaxTokens). Messages, system prompt and tool schemas are untouched,
// so no prompt byte moves and nothing in history is rewritten.
//
// Per-lane policy: shown on the lanes whose wire takes a reasoning effort —
// the first-class DeepSeek lane and the OpenCode Go lane (its gateway
// accepts `reasoning_effort` verbatim on every Chat-Completions pool model,
// probed 2026-12-20, and the openai client there opts into forwarding it).
// On every other second-tier lane the effort value reaches no reasoning
// parameter and only nudges the derived completion cap — a "thinking
// level" picker there would be a control that does nothing visible, so it
// is hidden and a set request for it is rejected. Model rows of those
// lanes carry `_meta.supportsReasoningEffort=false` so Paseo hides its
// per-model thinking picker too.

import (
	"fmt"
	"os"
	"strings"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/modelcap"
)

// acpEffortConfigID is the configId of the effort select.
const acpEffortConfigID = "effort"

// acpEffortEnvVar sets the ACP lane's starting effort for every session
// (flags never reach this lane — flag.Parse stops at "acp").
const acpEffortEnvVar = "SEEK_ACP_EFFORT"

// acpEffortChoices is the TUI /effort surface (off | high | max), in the
// TUI picker's order. "off" is the wire id for the agent's "" (no
// reasoning_effort override — the model's own default). `low` stays a
// one-shot CLI rung (--effort low), exactly as in the TUI.
var acpEffortChoices = []struct{ value, effort, name, desc string }{
	{"off", "", "Off", "No override: the model's default thinking behaviour."},
	{"high", "high", "High", "Thinking on, reasoning_effort=high."},
	{"max", "max", "Max", "Thinking on, reasoning_effort=max (slowest, most expensive; 64k completion cap)."},
}

// acpEffortValue maps an agent effort ("" | high | max) to its select id.
// ok=false for a value the select does not list (e.g. "low" restored from
// a CLI-made transcript): the option is then not served rather than
// showing a currentValue missing from its own options.
func acpEffortValue(effort string) (string, bool) {
	for _, c := range acpEffortChoices {
		if c.effort == effort {
			return c.value, true
		}
	}
	return "", false
}

// acpEffortFromValue maps a select id back to the agent effort.
func acpEffortFromValue(v string) (string, bool) {
	for _, c := range acpEffortChoices {
		if c.value == v {
			return c.effort, true
		}
	}
	return "", false
}

// acpEffortFromEnv reads SEEK_ACP_EFFORT. ok=false when unset/blank; an
// unknown value is reported on stderr and ignored (the lane keeps its
// default) — a typo in a host's env block must not stop a headless spawn.
func acpEffortFromEnv(getenv func(string) string) (string, bool) {
	raw := strings.ToLower(strings.TrimSpace(getenv(acpEffortEnvVar)))
	if raw == "" {
		return "", false
	}
	if raw == "none" {
		raw = "off"
	}
	if e, ok := acpEffortFromValue(raw); ok {
		return e, true
	}
	fmt.Fprintf(os.Stderr, "acp: ignoring %s=%q — want off|high|max\n", acpEffortEnvVar, raw)
	return "", false
}

// acpEffortOption builds the effort select for one session's current
// effort. ok=false when the effort is not one the select lists.
func acpEffortOption(effort string) (acp.ConfigOption, bool) {
	cur, ok := acpEffortValue(effort)
	if !ok {
		return acp.ConfigOption{}, false
	}
	opts := make([]acp.ConfigSelectOption, len(acpEffortChoices))
	for i, c := range acpEffortChoices {
		opts[i] = acp.ConfigSelectOption{Value: c.value, Name: c.name, Description: c.desc}
	}
	return acp.ConfigOption{
		ID:           acpEffortConfigID,
		Name:         "Effort",
		Category:     "thought_level",
		Description:  "DeepSeek reasoning effort for the next turns (same as the TUI's /effort).",
		Type:         "select",
		CurrentValue: cur,
		Options:      opts,
	}, true
}

// acpSessionLane is the provider lane st's turns run on: the provider half
// of its model pick when the dropdown is served, else the lane that owns
// its model id. "" = unknown.
func (b *acpBackend) acpSessionLane(st *acpSession) string {
	if st != nil {
		if prov, _, ok := strings.Cut(st.menuValue, ":"); ok && prov != "" {
			return prov
		}
		if st.sess != nil && st.sess.Model != "" {
			lane, _ := modelcap.LaneOf(st.sess.Model)
			return lane
		}
	}
	if b.ag != nil {
		lane, _ := modelcap.LaneOf(b.ag.Model())
		return lane
	}
	return ""
}

// acpEffortLane reports whether a lane's wire takes a reasoning effort
// (acp_effort.go's policy): the DeepSeek first-class lane and the OpenCode
// Go gateway lane. Both forward the session's effort pick to the request
// (pkg/agent's runTurnDeepSeek / runTurnLLM → openai client opted in).
func acpEffortLane(lane string) bool {
	return lane == "deepseek" || lane == modelcap.LaneOpenCode
}

// effortOptionFor is the effort select for st, or ok=false when it is not
// served (a lane without a reasoning parameter, or an effort the select
// cannot show).
func (b *acpBackend) effortOptionFor(st *acpSession) (acp.ConfigOption, bool) {
	if st == nil || !acpEffortLane(b.acpSessionLane(st)) {
		return acp.ConfigOption{}, false
	}
	return acpEffortOption(st.effort)
}

// setEffort applies an effort pick to st (between turns — the transport
// rejects set_config_option while any prompt is in flight). The live
// agent changes only when st is installed; a backgrounded session's
// effort is applied by activate at its next turn. st.sess carries it for
// the transcript header (saveTurn re-reads the agent's value anyway).
func (b *acpBackend) setEffort(st *acpSession, installed bool, value string) (acp.SetConfigOptionResult, error) {
	if _, ok := b.effortOptionFor(st); !ok {
		return acp.SetConfigOptionResult{}, fmt.Errorf("effort is not available on this session's lane (%q) — only the DeepSeek lanes (deepseek, opencode) take a reasoning effort", b.acpSessionLane(st))
	}
	effort, ok := acpEffortFromValue(value)
	if !ok {
		return acp.SetConfigOptionResult{}, fmt.Errorf("unknown effort value %q (want off|high|max)", value)
	}
	st.effort = effort
	if st.sess != nil {
		st.sess.Effort = effort
	}
	if installed {
		b.ag.SetEffort(effort)
	}
	fmt.Fprintf(os.Stderr, "acp: effort set session=%s effort=%s\n", st.id, value)
	return acp.SetConfigOptionResult{ConfigOptions: b.menuFor(st)}, nil
}

// acpModelRowMeta marks a model row whose lane takes no reasoning effort
// (Paseo: ACPModelReasoningSchema.supportsReasoningEffort=false hides the
// per-model thinking picker). Rows on the effort-capable lanes carry none
// and inherit the session's thought_level option (acpEffortLane).
func acpModelRowMeta(lane string) map[string]any {
	if acpEffortLane(lane) {
		return nil
	}
	return map[string]any{"supportsReasoningEffort": false}
}
