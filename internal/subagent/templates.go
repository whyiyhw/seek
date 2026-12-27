package subagent

import (
	"github.com/whyiyhw/seek/internal/agenttypes"
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/sysprompt"
)

// Template is the spawn-time configuration for one subagent Type: a tool
// subset, a permission Restriction, and an Extra clause that goes into the
// child system prompt after the standard subagent role intro.
type Template struct {
	// Type identifies which built-in this is.
	Type Type

	// ToolNames is the explicit whitelist of tool names the child
	// Registry exposes to the LLM. Empty slice means "inherit
	// everything from parent registry minus `agent` and `ask_user`
	// (those are excluded for all templates — see method-level
	// docs on Filter)".
	//
	// `agent` is excluded so the child cannot nest-spawn (v5 hard
	// cap of depth = 1; see PRD §2 anti-goals + Tracker.AdoptChild
	// nesting panic as defense in depth). `ask_user` is excluded
	// because subagent picker disambiguation UX isn't in v5 —
	// subagents pass decisions back via summary, not by talking to
	// the user directly.
	ToolNames []string

	// Restriction is fed to permission.Policy.Spawn when the
	// Manager constructs the child policy. Nil-pointer fields mean
	// "inherit from parent"; explicit pointers tighten the
	// corresponding axis. Loosening is rejected at Spawn time —
	// these values are vetted to be either equal-or-stricter.
	Restriction permission.Restriction

	// Extra is the type-specific clause appended to the standard subagent role
	// intro in the child system prompt.
	Extra string
}

var planAnalyzeWorkflow = permission.WorkflowPlanAnalyze

// New built-ins added there flow through automatically; they must also extend
// the LLM-side `agent` tool schema's `subagent_type` enum (PRD §3.1).
var templates = builtinsToTemplates(agenttypes.Builtins())

// Workflow "plan-analyze" (the only legal tightening, enforced by
// agenttypes.Parse for files and by the D13 gate for every source) becomes the
// shared Restriction pointer; Definition.Body becomes Template.Extra verbatim
// — it lands in child system prompts, so "verbatim" is a prefix-cache
// contract, not a style choice.
func builtinsToTemplates(defs []*agenttypes.Definition) map[Type]Template {
	m := make(map[Type]Template, len(defs))
	for _, d := range defs {
		m[Type(d.Name)] = defToTemplate(d)
	}
	return m
}

// TemplateFor returns the Template for the given Type, or ok=false if Type is
// not a built-in.
//
// The returned Template is a shallow copy; callers can read its fields freely
// without affecting other Spawns.
func TemplateFor(t Type) (Template, bool) {
	tmpl, ok := templates[t]
	return tmpl, ok
}

// Role builds the sysprompt.SubagentRole that gets fed to
// sysprompt.ComposeSubagent.
//
// Living here (not in sysprompt) keeps sysprompt unaware of subagent types —
// sysprompt's public API takes a generic SubagentRole with pre-built strings;
// the per-type wording lives next to the rest of the template config.
func (t Template) Role(description string) sysprompt.SubagentRole {
	return sysprompt.SubagentRole{
		Description: description,
		Extra:       t.Extra,
	}
}

// Filter returns the tool name allow-list for this template against the
// parent's registered tool names.
//
// Universal exclusions (apply to ALL templates):
//
//   - "agent": v5 limits spawn depth = 1.
//
//   - "ask_user": disambiguation UX for subagent pickers isn't in
//     v5 (PRD §3.6 + §9 backlog).
//
// Template-specific:
//
//   - ToolNames != nil → strict whitelist intersected with parent
//     names (parent might not have every name in our hardcoded
//     list; not every parent registry carries every named tool).
//
//   - ToolNames == nil → inherit all parent names except the
//     universal exclusions.
//
// The flip side: a DELETED tool also drops out silently, so retiring one
// listed in agenttypes/builtin.go must edit that list in the same change —
// enforced by internal/guards TestGuardBuiltinAgentTools_RealTree.
func (t Template) Filter(parentNames []string) []string {
	exclude := map[string]bool{
		"agent":    true,
		"ask_user": true,
	}
	if t.ToolNames == nil {
		// Inherit-mode: parent minus universal exclusions.
		out := make([]string, 0, len(parentNames))
		for _, n := range parentNames {
			if !exclude[n] {
				out = append(out, n)
			}
		}
		return out
	}
	parentSet := make(map[string]bool, len(parentNames))
	for _, n := range parentNames {
		parentSet[n] = true
	}
	out := make([]string, 0, len(t.ToolNames))
	for _, n := range t.ToolNames {
		if parentSet[n] && !exclude[n] {
			out = append(out, n)
		}
	}
	return out
}
