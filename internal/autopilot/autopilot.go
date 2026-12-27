// Package autopilot is the deterministic driver for unattended runs: decompose
// a goal, fan tasks out to worktree-isolated subagents, aggregate. Control
// flow lives in Go so fan-out and caps are bounded.
package autopilot

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/whyiyhw/seek/internal/verifier"
)

const (
	defaultMaxTasks      = 8
	defaultMaxConcurrent = 8
	// maxDoneWhenPerTask caps a decomposed task's done_when list —
	// same spirit as the propose tool's maxDoneWhen (12), tightened
	// because a fleet task is smaller than a user-facing plan.
	maxDoneWhenPerTask = 6
)

// Task is one scoped unit of work, produced by Decomposer and handed to
// Fleet to run in its own worktree.
type Task struct {
	ID     string
	Title  string
	Prompt string
	// DoneWhen are the task's checkable completion conditions — the
	// verifier's input (v8 柱 R R2). Produced by the decomposer in
	// the same shape as the propose tool's plan-level done_when.
	DoneWhen []string
}

// Outcome is the result of running one Task.
type Outcome struct {
	Task     Task
	Status   string // "done" | "failed"
	Summary  string // wire-format subagent summary, or the failure reason
	Worktree string // worktree path (kept for morning review); empty on early failure
	Commit   string // short SHA the Fleet committed in the worktree; empty if nothing changed

	// Evidence fields (v8 柱 R R1) — what the run cost and what it
	// changed. Filled by the production Fleet; zero is a legitimate
	// value ("nothing to report"), never a sentinel for error.

	// Tokens is prompt + completion, cache hits included in prompt; 0 on
	// failure paths.
	Tokens int
	// CostUSD is 0 when the model can't be priced; a cost is never guessed.
	CostUSD float64
	// Diff footprint of the local commit (git show --numstat of
	// Commit). All zero when there is no commit (clean tree, failed
	// task) — Commit already distinguishes "no commit" from "commit".
	Files      int
	Insertions int
	Deletions  int

	// Verdict is nil when no verifier was wired, never on a judge failure
	// (that is doubt). It does not change Status.
	Verdict *verifier.Verdict
}

// Report aggregates the whole run.
type Report struct {
	Goal     string
	Outcomes []Outcome
	Done     int
	Failed   int
	// TotalTokens / TotalCostUSD sum the outcome evidence fields so
	// the morning review reads the run's cost at a glance.
	TotalTokens  int
	TotalCostUSD float64
	// Verdict counts (v8 柱 R R2): how many verified tasks the
	// independent judge passed / flagged doubt / failed. The §9.1
	// 存疑率 remeasure reads exactly these.
	VerifiedPass  int
	VerifiedDoubt int
	VerifiedFail  int
}

// Caps bound an unattended run so it can't run away / burn the budget.
// Zero values fall back to defaults (MaxTasks/MaxConcurrent) or "no
// limit" (Timeout).
type Caps struct {
	MaxTasks      int           // hard cap on decomposed tasks (default 8)
	MaxConcurrent int           // simultaneous subagents (default 8)
	Timeout       time.Duration // total wall-clock; 0 = rely on caller ctx
}

func (c Caps) withDefaults() Caps {
	if c.MaxTasks <= 0 {
		c.MaxTasks = defaultMaxTasks
	}
	if c.MaxConcurrent <= 0 {
		c.MaxConcurrent = defaultMaxConcurrent
	}
	return c
}

// Decomposer turns a goal into at most max scoped tasks (one model call).
type Decomposer interface {
	Decompose(ctx context.Context, goal string, max int) ([]Task, error)
}

// Fleet runs one task to completion in an isolated worktree subagent and
// returns its Outcome. A Fleet implementation must honour ctx cancellation
// (return a failed/canceled Outcome promptly).
type Fleet interface {
	Run(ctx context.Context, t Task) Outcome
}

// Driver is the orchestration engine.
type Driver struct {
	decomposer Decomposer
	fleet      Fleet
	caps       Caps
}

// New builds a Driver. caps zero-values fall back to safe defaults.
func New(d Decomposer, f Fleet, caps Caps) *Driver {
	return &Driver{decomposer: d, fleet: f, caps: caps.withDefaults()}
}

// Run decomposes, fans out and aggregates; one task's failure does not abort
// the run, and cancelling ctx reaches every in-flight task.
func (d *Driver) Run(ctx context.Context, goal string) (Report, error) {
	if d.caps.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d.caps.Timeout)
		defer cancel()
	}

	tasks, err := d.decomposer.Decompose(ctx, goal, d.caps.MaxTasks)
	if err != nil {
		return Report{Goal: goal}, fmt.Errorf("autopilot: decompose: %w", err)
	}
	// Enforce the cap even if the decomposer over-produces — never trust
	// the model to respect the limit.
	if len(tasks) > d.caps.MaxTasks {
		tasks = tasks[:d.caps.MaxTasks]
	}
	if len(tasks) == 0 {
		return Report{Goal: goal}, nil
	}

	outcomes := make([]Outcome, len(tasks))
	sem := make(chan struct{}, d.caps.MaxConcurrent)
	var wg sync.WaitGroup
	for i, t := range tasks {
		wg.Add(1)
		go func(i int, t Task) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			// A panicking task must not take down the whole fleet.
			defer func() {
				if r := recover(); r != nil {
					outcomes[i] = Outcome{Task: t, Status: "failed", Summary: fmt.Sprintf("panic: %v", r)}
				}
			}()
			outcomes[i] = d.fleet.Run(ctx, t)
		}(i, t)
	}
	wg.Wait()

	rep := Report{Goal: goal, Outcomes: outcomes}
	for _, o := range outcomes {
		if o.Status == "done" {
			rep.Done++
		} else {
			rep.Failed++
		}
		rep.TotalTokens += o.Tokens
		rep.TotalCostUSD += o.CostUSD
		switch {
		case o.Verdict == nil:
			// no verifier wired — nothing to count
		case o.Verdict.Overall == verifier.Fail:
			rep.VerifiedFail++
		case o.Verdict.Overall == verifier.Doubt:
			rep.VerifiedDoubt++
		default:
			rep.VerifiedPass++
		}
	}
	return rep, nil
}
