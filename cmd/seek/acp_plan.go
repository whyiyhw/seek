package main

import (
	"github.com/whyiyhw/seek/internal/acp"
	plantool "github.com/whyiyhw/seek/internal/tools/plan"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// acpPlanPriority is every entry's priority: seek's plan steps carry no
// importance ranking, and the field is required. "medium" claims nothing.
const acpPlanPriority = "medium"

// acpPlanSkippedSuffix marks a skipped step. The protocol has no skipped
// status; the step is settled (not pending), so it maps to completed and
// keeps the distinction in its text.
const acpPlanSkippedSuffix = " (skipped)"

// acpPlanUpdate maps the plan tool's snapshot to a `plan` update. nil or
// empty steps yield `entries: []` — the client replaces its plan with
// each update, so that is how a cleared plan reaches it.
func acpPlanUpdate(steps []agent.PlanStep) acp.PlanUpdate {
	entries := make([]acp.PlanEntry, 0, len(steps))
	for _, st := range steps {
		content, status := st.Text, acp.PlanPending
		switch plantool.Status(st.Status) {
		case plantool.StatusInProgress:
			status = acp.PlanInProgress
		case plantool.StatusCompleted:
			status = acp.PlanCompleted
		case plantool.StatusSkipped:
			status = acp.PlanCompleted
			content += acpPlanSkippedSuffix
		}
		entries = append(entries, acp.PlanEntry{Content: content, Priority: acpPlanPriority, Status: status})
	}
	return acp.NewPlanUpdate(entries)
}

// acpReplayPlan is the replay half: the folded plan of msgs as one
// update, ok=false when the transcript holds no approved plan (nothing to
// show — an empty update would only add a blank todo row on the client).
func acpReplayPlan(sessionID string, msgs []deepseek.Message) (acp.SessionUpdate, bool) {
	steps, _, _ := plantool.ReconstructFromTranscript(msgs)
	if len(steps) == 0 {
		return acp.SessionUpdate{}, false
	}
	out := make([]agent.PlanStep, len(steps))
	for i, st := range steps {
		out[i] = agent.PlanStep{Text: st.Text, Status: string(st.Status)}
	}
	return acp.SessionUpdate{SessionID: sessionID, Update: acpPlanUpdate(out)}, true
}
