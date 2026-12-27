package main

// Print-lane auto-compact, judged once at process end. The control plane
// follows the forked session through agent_end.session_id, so the executor
// must not be changed to help it.

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/whyiyhw/seek/internal/cache"
	"github.com/whyiyhw/seek/internal/compact"
	"github.com/whyiyhw/seek/internal/hooks"
	"github.com/whyiyhw/seek/internal/pricing"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/agent"
)

// Process exit waits on it, so it is a hard bound, not a hope: a stuck
// upstream turns the run into "answer delivered, plus one line of warning".
const summariseCeiling = 60 * time.Second

// endCompact is the once-per-run wiring of the process-end judgement. The
// zero value is DISABLED (nil resolver), which is what the unit tests that
// call runJSON/runPrint directly rely on.
type endCompact struct {
	// threshold resolves the configured trigger for a model, 0 = off.
	// cmd/seek passes config.Load().AutoCompactThreshold — the same
	// resolver, and the same $SEEK_AUTO_COMPACT override, the TUI reads.
	threshold func(model string) int
	// hooks fires PreCompact before the summariser, like the TUI does.
	// nil skips it (tests / a lane built without a registry).
	hooks *hooks.Registry
	// noSave mirrors --no-save: no snapshot, so no fork, so no compaction.
	// Auto-compaction must never destroy the only copy of a history.
	noSave bool
}

// compactReport is what the caller needs after a successful compaction.
type compactReport struct {
	SnapshotID       string
	ChildID          string
	PromptTokens     int
	CompletionTokens int
}

// maybeCompactAtProcessEnd returns (nil, zero) when nothing fired — including every "must not" case
// below — and (nil, zero, err) when the attempt failed, with the caller's
// session untouched.
func (e endCompact) maybeCompactAtProcessEnd(
	ctx context.Context,
	ag *agent.Agent,
	tracker *cache.Tracker,
	model string,
	sess *session.Session,
	store *session.Store,
) (*session.Session, compactReport, error) {
	if e.threshold == nil || e.noSave || ag == nil || tracker == nil {
		return nil, compactReport{}, nil
	}
	at := e.threshold(model)
	if at <= 0 || sess == nil || store == nil {
		return nil, compactReport{}, nil
	}
	if ctx.Err() != nil {
		return nil, compactReport{}, nil
	}
	if len(ag.Messages()) <= 2 {
		return nil, compactReport{}, nil
	}
	last := tracker.Last()
	if used := last.PromptTokens + last.CompletionTokens; used < at {
		return nil, compactReport{}, nil
	}

	e.hooks.NotifyPreCompact(ctx, hooks.PreCompactEvent{Trigger: "auto"})

	sumCtx, cancel := context.WithTimeout(ctx, summariseCeiling)
	defer cancel()
	summary, usage, err := ag.Summarise(sumCtx)
	if err != nil {
		return nil, compactReport{}, err
	}

	// The summariser call is a real billed request; fold it into the tracker
	// so the stats footer (and any consumer reading the session's header
	// usage) stays honest.
	tracker.Record(usage, model, pricing.CurrentTier(time.Now()))

	// Turns /ToolCalls are deliberately left alone: the snapshot keeps the
	// values the last saveTurn wrote, and Session.Fork has already zeroed them
	// on the child — pre-compact work is history, not credit.
	fill := func(s *session.Session) {
		s.Usage = tracker.Cumulative()
		s.Model = model
		s.Effort = ag.Effort()
	}

	child, ferr := compact.ForkSnapshot(sess, store, ag, summary, fill, nil)
	if ferr != nil {
		return child, compactReport{}, ferr
	}
	return child, compactReport{
		SnapshotID:       sess.ID,
		ChildID:          child.ID,
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens,
	}, nil
}

// warnCompactFailure writes the ONE stderr line the card asks for. The answer
// has already been printed and the exit code stays whatever it was — a failed
// compaction is a value-add that didn't happen, not a failed run.
func warnCompactFailure(err error) { warnCompactFailureTo(os.Stderr, err) }

func warnCompactFailureTo(w io.Writer, err error) {
	fmt.Fprintf(w, "warning: auto-compact after this run failed (session left unchanged): %v\n", err)
}

// noticeCompact reproduces the TUI's success wording on stderr, so a human
// piping print mode sees the same sentence a TUI user sees in scrollback.
func noticeCompact(r compactReport) {
	fmt.Fprintf(os.Stderr,
		"compacted: snapshot %s → continuing on %s (%d prompt + %d completion tokens)\n",
		r.SnapshotID, r.ChildID, r.PromptTokens, r.CompletionTokens)
}
