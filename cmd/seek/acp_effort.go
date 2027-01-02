package main

// The effort select changes only request params, never prompt bytes. It is
// shown only on lanes whose wire takes reasoning_effort (DeepSeek, OpenCode
// Go, OpenDesign).

import (
	"fmt"
	"os"
	"strings"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/modelcap"
)

const acpEffortConfigID = "effort"

// acpEffortEnvVar sets the ACP lane's starting effort for every session
// (flags never reach this lane — flag.Parse stops at "acp").
const acpEffortEnvVar = "SEEK_ACP_EFFORT"

// "off" is the wire id for the agent's "" (no reasoning_effort override — the
// model's own default).
var acpEffortChoices = []struct{ value, effort, name, desc string }{
	{"off", "", "Off", "No override: the model's default thinking behaviour."},
	{"high", "high", "High", "Thinking on, reasoning_effort=high."},
	{"max", "max", "Max", "Thinking on, reasoning_effort=max (slowest, most expensive; 64k completion cap)."},
}

// ok=false for a value the select does not list (e.g. "low" from a CLI-made
// transcript): the option is then not served rather than showing a
// currentValue missing from its options.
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
		Description:  "Reasoning effort for the next turns (same as the TUI's /effort).",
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
// (acp_effort.go's policy): the DeepSeek first-class lane and the two gateway
// lanes, whose constructors opt in with SetReasoningEffort.
func acpEffortLane(lane string) bool {
	return lane == "deepseek" || lane == modelcap.LaneOpenCode || lane == modelcap.LaneOpenDesign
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

// The live agent changes only when st is installed; a backgrounded session's
// effort is applied by activate at its next turn. st.sess carries it for the
// transcript header (saveTurn re-reads the agent's value anyway).
func (b *acpBackend) setEffort(st *acpSession, installed bool, value string) (acp.SetConfigOptionResult, error) {
	if _, ok := b.effortOptionFor(st); !ok {
		return acp.SetConfigOptionResult{}, fmt.Errorf("effort is not available on this session's lane (%q) — only deepseek, opencode and opendesign take a reasoning effort", b.acpSessionLane(st))
	}
	effort, ok := acpEffortFromValue(value)
	if !ok {
		return acp.SetConfigOptionResult{}, fmt.Errorf("unknown effort value %q (want off|high|max)", value)
	}
	st.effort = effort
	st.unsaved = true
	if st.sess != nil {
		st.sess.Effort = effort
	}
	if installed {
		b.ag.SetEffort(effort)
	}
	fmt.Fprintf(os.Stderr, "acp: effort set session=%s effort=%s\n", st.id, value)
	return acp.SetConfigOptionResult{ConfigOptions: b.menuFor(st)}, nil
}

func acpModelRowMeta(lane string) map[string]any {
	if acpEffortLane(lane) {
		return nil
	}
	return map[string]any{"supportsReasoningEffort": false}
}
