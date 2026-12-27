package main

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/whyiyhw/seek/internal/permission"
	plantool "github.com/whyiyhw/seek/internal/tools/plan"
	"github.com/whyiyhw/seek/pkg/agent"
)

// planBridge is the Sink of both the propose and plan tools. The mutex on
// batch is needed because the Ask goroutine writes it and the tool dispatch
// goroutine reads it.

type planBridge struct {
	mu               sync.Mutex
	batch            bool
	lastApproved     []string
	lastArtifactPath string
	lastArtifactErr  error
	// The pending* fields carry propose args from the in-flight Execute call
	// into Approved, which clears them after consuming.
	pendingProblem    string
	pendingWhyNow     string
	pendingDoneWhen   []string
	pendingReviewedBy string
	getAgent          func() *agent.Agent
	planTool          *plantool.Tool
	policy            *permission.Policy
	// sessionID returns the live session ID (closure so /compact / /reset
	// rebuilds don't strand a stale value). Returns "" in --no-save
	// mode; we use that signal to skip artifact writes entirely.
	sessionID func() string
	// projectAbs is the resolved CWD at startup. Fixed for the
	// program's lifetime — /reset doesn't move the project root.
	projectAbs string
	// artifactEnabled gates the write. False in --no-save (user
	// explicitly wants ephemeral; honour that for artifacts too,
	// even though they live outside the session dir).
	artifactEnabled bool
	// now is the clock injected for testability. nil → time.Now.
	now func() time.Time
	// onSubstate, when set (ACP only), moves the workflow synchronously inside
	// the propose call, so the model's next write is checked under the new
	// workflow. Written once before Serve.
	onSubstate func(string)
}

// SetSubstateHook installs onSubstate (see the field). Called once by
// the ACP lane before any turn can run.
func (b *planBridge) SetSubstateHook(fn func(string)) {
	b.mu.Lock()
	b.onSubstate = fn
	b.mu.Unlock()
}

// substate runs the hook, if any, outside the lock.
func (b *planBridge) substate(s string) {
	b.mu.Lock()
	fn := b.onSubstate
	b.mu.Unlock()
	if fn != nil {
		fn(s)
	}
}

// RestoreApprovalMode installs the approval mode recovered from the transcript
// on resume; batch is not persisted, so without it the per-step gate is never
// re-armed.
func (b *planBridge) RestoreApprovalMode(batch bool) {
	b.mu.Lock()
	b.batch = batch
	b.mu.Unlock()
}

func (b *planBridge) Approved(steps []string, batch bool) {
	b.mu.Lock()
	b.batch = batch
	// Snapshot the approved steps for duplicate detection on
	// subsequent propose calls. We copy so a later mutation by
	// callers can't shift our reference.
	b.lastApproved = append(b.lastApproved[:0], steps...)
	problem := b.pendingProblem
	whyNow := b.pendingWhyNow
	doneWhen := append([]string(nil), b.pendingDoneWhen...)
	reviewedBy := b.pendingReviewedBy
	b.pendingProblem = ""
	b.pendingWhyNow = ""
	b.pendingDoneWhen = nil
	b.pendingReviewedBy = ""
	enabled := b.artifactEnabled
	projectAbs := b.projectAbs
	now := b.now
	sessionFn := b.sessionID
	b.mu.Unlock()

	// Write artifact (best-effort). Failure path: stash on the
	// bridge, print to stderr; propose.LastArtifactStatus surfaces
	// it to the model in the next breath. Success: stash path.
	if enabled && problem != "" && len(steps) > 0 {
		if now == nil {
			now = time.Now
		}
		sid := ""
		if sessionFn != nil {
			sid = sessionFn()
		}
		path, werr := plantool.WriteArtifact(plantool.ArtifactMetadata{
			Problem:        problem,
			DoneWhen:       doneWhen,
			Steps:          steps,
			WhyNow:         whyNow,
			ReviewedBy:     reviewedBy,
			SessionID:      sid,
			ProjectAbsPath: projectAbs,
			Batch:          batch,
			ApprovedAt:     now(),
		})
		b.mu.Lock()
		b.lastArtifactPath = path
		b.lastArtifactErr = werr
		b.mu.Unlock()
		if werr != nil {
			fmt.Fprintln(os.Stderr, "plan artifact:", werr)
		}
	} else {
		// Either disabled or insufficient context — clear any prior
		// status so a stale path doesn't get echoed into this turn's
		// result.
		b.mu.Lock()
		b.lastArtifactPath = ""
		b.lastArtifactErr = nil
		b.mu.Unlock()
	}

	if b.policy != nil {
		b.policy.SetPreApproved(false)
	}
	if b.planTool != nil {
		b.planTool.Seed(steps)
	}
	b.substate("execute")
	b.getAgent().EmitEvent(agent.PlanProposalApproved{Steps: steps})
}

func (b *planBridge) OnProposeStart(problem string, _ []string, whyNow string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pendingProblem = problem
	b.pendingWhyNow = whyNow
}

func (b *planBridge) OnProposeCompletion(doneWhen []string, reviewedBy string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pendingDoneWhen = append(b.pendingDoneWhen[:0], doneWhen...)
	b.pendingReviewedBy = reviewedBy
}

// LastArtifactStatus implements propose.ArtifactReporter. Reset
// during Approved (either to a real path/err pair or to zeros),
// returned verbatim here for propose to fold into the tool result.
func (b *planBridge) LastArtifactStatus() (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastArtifactPath, b.lastArtifactErr
}

func (b *planBridge) AdjustRequested(feedback string) {
	b.substate("analyze")
	b.getAgent().EmitEvent(agent.PlanProposalAdjustRequested{Feedback: feedback})
}

func (b *planBridge) Cancelled() {
	b.mu.Lock()
	b.batch = false
	b.lastApproved = nil
	b.pendingProblem = ""
	b.pendingWhyNow = ""
	b.pendingDoneWhen = nil
	b.pendingReviewedBy = ""
	// Clear artifact status too — a previous turn's success path
	// should not leak into the cancel's tool result (currently
	// cancel doesn't call LastArtifactStatus, but defensive).
	b.lastArtifactPath = ""
	b.lastArtifactErr = nil
	b.mu.Unlock()
	if b.policy != nil {
		b.policy.SetPreApproved(false)
	}
	if b.planTool != nil {
		b.planTool.Clear()
	}
	b.substate("")
	b.getAgent().EmitEvent(agent.PlanProposalCancelled{})
}

// The comparison is order-sensitive (re-ordering steps IS a real change) and
// whitespace-trimmed (extra trailing spaces are not).
func (b *planBridge) IsDuplicateOfLastApproved(steps []string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.lastApproved) == 0 || len(b.lastApproved) != len(steps) {
		return false
	}
	for i, s := range steps {
		if strings.TrimSpace(s) != strings.TrimSpace(b.lastApproved[i]) {
			return false
		}
	}
	return true
}

func (b *planBridge) ProgressSummary() string {
	if b.planTool == nil {
		return ""
	}
	steps, _ := b.planTool.Snapshot()
	if len(steps) == 0 {
		return ""
	}
	var done, inProgress, pending, skipped []string
	for i, s := range steps {
		idx := fmt.Sprintf("%d", i+1)
		switch s.Status {
		case plantool.StatusCompleted:
			done = append(done, idx)
		case plantool.StatusInProgress:
			inProgress = append(inProgress, idx)
		case plantool.StatusSkipped:
			skipped = append(skipped, idx)
		default:
			pending = append(pending, idx)
		}
	}
	parts := []string{}
	if len(done) > 0 {
		parts = append(parts, "completed: "+strings.Join(done, ","))
	}
	if len(inProgress) > 0 {
		parts = append(parts, "in_progress: "+strings.Join(inProgress, ","))
	}
	if len(skipped) > 0 {
		parts = append(parts, "skipped: "+strings.Join(skipped, ","))
	}
	if len(pending) > 0 {
		parts = append(parts, "pending: "+strings.Join(pending, ","))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "; ") + "."
}

func (b *planBridge) StepChanged(snapshot []plantool.Step, currentIdx int) {
	b.mu.Lock()
	batch := b.batch
	b.mu.Unlock()

	if b.policy != nil {
		// Gate flips only when batch mode is on. currentIdx >= 0
		// means a step is in progress; -1 means none. In non-batch
		// approval the gate stays closed regardless.
		if batch && currentIdx >= 0 {
			b.policy.SetPreApproved(true)
		} else {
			b.policy.SetPreApproved(false)
		}
	}

	out := make([]agent.PlanStep, len(snapshot))
	for i, st := range snapshot {
		out[i] = agent.PlanStep{Text: st.Text, Status: string(st.Status)}
	}
	b.getAgent().EmitEvent(agent.PlanStepUpdated{Steps: out, CurrentIdx: currentIdx})
}
