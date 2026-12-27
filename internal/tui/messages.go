package tui

import (
	"time"

	"github.com/whyiyhw/seek/internal/askuser"
	"github.com/whyiyhw/seek/internal/goal"
	"github.com/whyiyhw/seek/internal/memory"
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// approvalRequestMsg carries an inline approval prompt from the policy
// askFn. The TUI takes over input until the user answers, then writes
// the boolean to req.Reply.
type approvalRequestMsg struct {
	req permission.ApprovalRequest
}

type askUserRequestMsg struct {
	req askuser.Request
}

// Reply fires once the user has answered all questions or cancelled mid-batch;
// remaining questions get Cancelled placeholders.
type askUserBatchRequestMsg struct {
	req askuser.BatchRequest
}

// agentEventMsg wraps a single event from agent.Prompt's channel. The
// TUI polls one event per tea.Cmd to stay friendly with Bubble Tea's
// single-msg-per-Cmd model.
type agentEventMsg struct{ Event agent.Event }

// streamEndMsg fires when the agent's event channel is closed (turn
// complete, error, or context cancellation).
type streamEndMsg struct{}

// goalStartMsg is emitted by the /goal command to kick off the first goal
// turn from Update (the command handler sets state; submit happens here so
// the new streaming Model isn't lost). M-goal.2.
type goalStartMsg struct{}

// goalVerdictMsg carries the judge's assessment of a finished goal turn
// back into Update, off the UI thread. M-goal.2.
type goalVerdictMsg struct {
	v   goal.Verdict
	err error
}

// statusTickMsg keeps the status bar live so the off-peak window shifts
// in real time. We tick once a minute — enough resolution given the
// off-peak boundary is a minute granularity.
type statusTickMsg struct{}

// bannerTickMsg advances the welcome-banner letter-reveal animation by
// one frame (0→1→2→3→4). Each tick fires ~150ms after the previous one;
// frame 4 triggers one final render and stops.
type bannerTickMsg struct{}

// compactDoneMsg fires when /compact's async Summarise call returns.
// Update() handles it by swapping the agent's history via Reset and
// persisting the now-compacted session.
type compactDoneMsg struct {
	summary string
	usage   deepseek.Usage
	// "manual" (/compact) or "auto" (maybeAutoCompact).
	trigger string
	// elapsed is the wall-clock span of the summariser attempt (hook +
	// LLM call), written to the ui-trace row's dur_ms. Zero when the
	// producer did not measure it (tests constructing the msg by hand).
	elapsed time.Duration
	err     error
}

type distillDoneMsg struct {
	candidates []memory.Candidate
	err        error
}

// NewerTag is empty when up to date or when the check silently failed.
type versionCheckDoneMsg struct {
	NewerTag string
}

// AlreadyLatest is the nothing-to-do no-op, not an error.
type upgradeDoneMsg struct {
	NewTag        string
	AlreadyLatest bool
	DryRun        bool
	Err           error
}

// observeDoneMsg fires when an async memory_observe filter completes.
// The TUI renders a scrollback notification line.
type observeDoneMsg struct {
	Name    string
	Tagline string
	OK      bool
	Err     string
}

// Text="" means no useful prediction: Update clears any pending placeholder.
type suggestionReadyMsg struct {
	Text string
	// Turn is the assistant turn this prediction was made for, used to drop
	// stale predictions.
	Turn int
}

// Title="" means the generator failed/returned junk — the session keeps its
// derived first-user-line label. SID/Title guards against a stale result
// landing after /clear or /branch swapped the session underneath.
type titleReadyMsg struct {
	SID   string
	Title string
}
