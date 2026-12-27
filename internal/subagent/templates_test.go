package subagent

import (
	"slices"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/agenttypes"
	"github.com/whyiyhw/seek/internal/permission"
)

// builtin.go edits must not silently reset every spawned subagent's prompt
// cache.
func TestBuiltinTemplatesByteIdentical(t *testing.T) {
	gp, ok := TemplateFor(TypeGeneralPurpose)
	if !ok || gp.ToolNames != nil || gp.Extra != "" ||
		gp.Restriction.Pref != nil || gp.Restriction.Workflow != nil {
		t.Errorf("general-purpose drifted from historical values: %+v", gp)
	}

	explore, _ := TemplateFor(TypeExplore)
	wantExploreTools := []string{"read", "grep", "list_dir", "git", "webfetch"}
	if !slices.Equal(explore.ToolNames, wantExploreTools) {
		t.Errorf("explore.ToolNames = %v, want %v", explore.ToolNames, wantExploreTools)
	}
	const wantExploreExtra = "You are in research-only mode. You cannot write, edit, or run mutating commands. Return findings as bulleted summary."
	if explore.Extra != wantExploreExtra {
		t.Errorf("explore.Extra drifted (prompt-cache reset):\n got %q\nwant %q", explore.Extra, wantExploreExtra)
	}

	plan, _ := TemplateFor(TypePlan)
	if !slices.Equal(plan.ToolNames, wantExploreTools) {
		t.Errorf("plan.ToolNames = %v, want %v (plan shares explore's read-only subset)", plan.ToolNames, wantExploreTools)
	}
	const wantPlanExtra = "You are in plan-analyze mode. Investigate the task and return a numbered, structured plan in your final summary — explicit steps the parent (or a human reviewer) can execute. You cannot run mutating tools yourself."
	if plan.Extra != wantPlanExtra {
		t.Errorf("plan.Extra drifted (prompt-cache reset):\n got %q\nwant %q", plan.Extra, wantPlanExtra)
	}
}

func TestTemplatesMatchBuiltinNames(t *testing.T) {
	want := []string{string(TypeGeneralPurpose), string(TypeExplore), string(TypePlan)}
	got := make([]string, 0)
	for _, d := range agenttypes.Builtins() {
		got = append(got, d.Name)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("agenttypes.Builtins names = %v, want exactly %v", got, want)
	}
	if len(templates) != len(want) {
		t.Errorf("templates table has %d entries, want %d", len(templates), len(want))
	}
}

func TestTemplateFor_KnownTypes(t *testing.T) {
	for _, ty := range []Type{TypeGeneralPurpose, TypeExplore, TypePlan} {
		tmpl, ok := TemplateFor(ty)
		if !ok {
			t.Errorf("TemplateFor(%s) ok=false", ty)
		}
		if tmpl.Type != ty {
			t.Errorf("TemplateFor(%s).Type = %s", ty, tmpl.Type)
		}
	}
}

func TestTemplateFor_UnknownType(t *testing.T) {
	if _, ok := TemplateFor("bogus"); ok {
		t.Error("TemplateFor(bogus) ok=true, want false")
	}
}

func TestTemplate_ExploreForcesPlanAnalyze(t *testing.T) {
	tmpl, _ := TemplateFor(TypeExplore)
	if tmpl.Restriction.Workflow == nil {
		t.Fatal("explore.Restriction.Workflow must be non-nil (forced PlanAnalyze)")
	}
	if *tmpl.Restriction.Workflow != permission.WorkflowPlanAnalyze {
		t.Errorf("explore.Restriction.Workflow = %s, want plan-analyze", *tmpl.Restriction.Workflow)
	}
}

func TestTemplate_PlanForcesPlanAnalyze(t *testing.T) {
	tmpl, _ := TemplateFor(TypePlan)
	if tmpl.Restriction.Workflow == nil || *tmpl.Restriction.Workflow != permission.WorkflowPlanAnalyze {
		t.Errorf("plan.Restriction.Workflow not pinned to plan-analyze: %+v", tmpl.Restriction.Workflow)
	}
}

func TestTemplate_GeneralPurposeInherits(t *testing.T) {
	tmpl, _ := TemplateFor(TypeGeneralPurpose)
	if tmpl.Restriction.Pref != nil || tmpl.Restriction.Workflow != nil {
		t.Errorf("general-purpose must inherit both axes, got %+v", tmpl.Restriction)
	}
}

func TestTemplate_FilterExcludesAgentAndAskUser(t *testing.T) {
	parent := []string{
		"read", "grep", "write", "edit", "bash", "git",
		"agent", "ask_user", "webfetch", "list_dir",
	}
	for _, ty := range []Type{TypeGeneralPurpose, TypeExplore, TypePlan} {
		t.Run(string(ty), func(t *testing.T) {
			tmpl, _ := TemplateFor(ty)
			got := tmpl.Filter(parent)
			if slices.Contains(got, "agent") {
				t.Errorf("Filter for %s includes `agent` — universal exclusion violated", ty)
			}
			if slices.Contains(got, "ask_user") {
				t.Errorf("Filter for %s includes `ask_user` — universal exclusion violated", ty)
			}
		})
	}
}

// TestTemplate_FilterInheritsForGeneralPurpose: nil ToolNames →
// parent全集 minus universal exclusions.
func TestTemplate_FilterInheritsForGeneralPurpose(t *testing.T) {
	tmpl, _ := TemplateFor(TypeGeneralPurpose)
	parent := []string{"read", "grep", "write", "agent", "ask_user", "bash"}
	got := tmpl.Filter(parent)
	want := []string{"read", "grep", "write", "bash"} // exclusions stripped, order preserved
	if !slices.Equal(got, want) {
		t.Errorf("Filter inherit-mode = %v, want %v", got, want)
	}
}

// TestTemplate_FilterIntersectsWhitelistForExplore: explicit
// whitelist mode intersects with parent (degrades gracefully when
// parent doesn't have all named tools).
func TestTemplate_FilterIntersectsWhitelistForExplore(t *testing.T) {
	tmpl, _ := TemplateFor(TypeExplore)
	parent := []string{"read", "grep", "list_dir"} // no webfetch, no git
	got := tmpl.Filter(parent)
	// Template lists read/grep/list_dir/git/webfetch;
	// parent has read/grep/list_dir; intersection is those 3.
	want := []string{"read", "grep", "list_dir"}
	if !slices.Equal(got, want) {
		t.Errorf("Filter explore = %v, want %v", got, want)
	}
}

// plan must not get write/edit/bash, or read-only degrades to enforcement by
// system prompt alone.
func TestTemplate_FilterPlanIsReadOnly(t *testing.T) {
	tmpl, _ := TemplateFor(TypePlan)
	parent := []string{
		"read", "grep", "list_dir", "git", "webfetch",
		"write", "edit", "bash", // mutating — MUST be filtered out
		"propose", "plan", // parent-session-bound — MUST be filtered out
		"agent", "ask_user", // universally excluded
	}
	got := tmpl.Filter(parent)
	mutating := []string{"write", "edit", "bash"}
	for _, name := range mutating {
		if slices.Contains(got, name) {
			t.Errorf("plan template leaked mutating tool %q — C.2 hard-safety violated", name)
		}
	}
	for _, name := range []string{"propose", "plan"} {
		if slices.Contains(got, name) {
			t.Errorf("plan template includes parent-bound tool %q — would pollute parent's plan panel", name)
		}
	}
	// Positive: the standard read-only five must be present.
	want := []string{"read", "grep", "list_dir", "git", "webfetch"}
	if !slices.Equal(got, want) {
		t.Errorf("Filter plan = %v, want %v", got, want)
	}
}

func TestTemplate_PlanAndExploreHaveSameToolSubset(t *testing.T) {
	plan, _ := TemplateFor(TypePlan)
	explore, _ := TemplateFor(TypeExplore)
	if !slices.Equal(plan.ToolNames, explore.ToolNames) {
		t.Errorf("plan tools %v != explore tools %v — divergence requires PRD §3.6 update",
			plan.ToolNames, explore.ToolNames)
	}
	// Extras MUST differ — that's the whole point of keeping
	// both templates after C.2. If they collapse, drop one.
	if plan.Extra == explore.Extra {
		t.Error("plan.Extra == explore.Extra — templates collapsed; drop one or differentiate")
	}
}

// TestTemplate_RoleBuildsSubagentRole: the Role() method packages
// the description + Extra clause into a sysprompt.SubagentRole
// ready for ComposeSubagent. Verify the round-trip carries content.
func TestTemplate_RoleBuildsSubagentRole(t *testing.T) {
	tmpl, _ := TemplateFor(TypeExplore)
	role := tmpl.Role("find Esc handlers")
	if role.Description != "find Esc handlers" {
		t.Errorf("Role.Description = %q", role.Description)
	}
	if !strings.Contains(role.Extra, "research-only") {
		t.Errorf("Role.Extra missing research-only clause: %q", role.Extra)
	}
}
