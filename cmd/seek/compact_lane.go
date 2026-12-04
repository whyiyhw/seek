package main

// print-lane auto-compact (card c_to53xf).
//
// WHY THIS EXISTS AT ALL — the root cause, so nobody reads this as a drive-by
// generalisation: before this file, auto_compact fired only in the interactive
// TUI. docs/guide-budget.md §2.5 said so: the `-p` / `-json` / ACP lanes have
// no turn-end idle point to judge. `seek serve` runs every message as
// `seek -p <msg> --json --no-cron-tick`, so with the web settings panel's
// auto_compact ON, a web conversation never compacted — the setting looked
// live and wasn't.
//
// The print lane does have an equivalent judgement point: PROCESS END. The
// answer has already been printed; the run's last turn is final; there is no
// queued message, no steer, no /goal loop, nothing that could be swapped out
// from under an in-flight turn. That is exactly the TUI's "true rest", one
// shape over.
//
// What deliberately does NOT change: internal/controlplane/executor.go. Its
// agent_end.session_id is sourced from the child's own agent_end line, and the
// router's binding write-back follows it (router.go "res.SessionID !=
// b.SessionID → b.SessionID = res.SessionID"). So a compaction that re-points
// the run to a forked child needs only for the end line to carry the NEW id —
// the plane follows by construction. Do not "help" it from the executor.
//
// Unlike the TUI there is no compactedMsgs re-entry latch here, and none is
// needed: that latch guards a single long-lived process whose tracker has
// already measured the big history. Each print-lane process judges only ITS
// OWN last turn, and the run that follows a compaction is `-resume <child>`,
// whose context is the 2-message bootstrap pair — its prompt is far below a
// trigger that was sized for the history the pair replaced. The len > 2 gate
// is what catches the degenerate "child resumed and nothing added yet" case.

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

// summariseCeiling bounds the summariser call — the same 60s ceiling the
// TUI's startCompactCmd uses. Process exit waits on it, so it is a hard bound,
// not a hope: a stuck upstream turns the run into "answer delivered, plus one
// line of warning".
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

// maybeCompactAtProcessEnd runs the judgement and, when it fires, the whole
// compaction. It returns (nil, zero) when nothing fired — including every
// "must not" case below — and (nil, zero, err) when the attempt failed, with
// the caller's session untouched.
//
// Gates, each of which has a real failure behind it:
//
//   - threshold > 0                         — feature off unless configured;
//   - !noSave                              — no snapshot = no way back;
//   - sess != nil && store != nil          — the same pair the TUI requires;
//   - len(ag.Messages()) > 2               — [system, one user msg] has
//     nothing to summarise (the TUI's gate, same number);
//   - last turn's prompt+completion ≥ at   — the TUI's contextUsed reading
//     (tracker.Last()); a resumed session starts at 0 and needs one real
//     measurement, which is the honest reading there too;
//   - ctx.Err() == nil                     — a cancelled/timed-out run must
//     not rewrite history.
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
	// usage) stays honest. No Seal: nothing follows this run in-process, and
	// the child session's own tracker re-bases on resume from the header.
	tracker.Record(usage, model, pricing.CurrentTier(time.Now()))

	// fill stamps what the header owns per lane; Messages is compact's. Turns
	// /ToolCalls are deliberately left alone: the snapshot keeps the values
	// the last saveTurn wrote, and Session.Fork has already zeroed them on the
	// child — pre-compact work is history, not credit.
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
