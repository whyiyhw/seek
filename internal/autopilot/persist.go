package autopilot

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/whyiyhw/seek/internal/verifier"
)

// Each completed run appends one JSON line to
// SEEK_HOME/autopilot/reports.jsonl; local only.

const (
	capGoalRunes = 256
	// capJudgeErrRunes bounds each persisted judge error — same budget
	// logic, aligned with the eval lane's judge_reason cap spirit.
	capJudgeErrRunes = 200
	// capJudgeErrs bounds how many judge errors ride on one row. Rows
	// are per-run; a run is capped by Caps.MaxTasks (default 8), but
	// caps are caller-configurable, so the row caps itself.
	capJudgeErrs = 8
)

// ReportLine is one persisted run. No omitempty: readers must not have to tell
// absent from zero.
type ReportLine struct {
	TS      string  `json:"ts"`      // RFC3339 UTC, run end
	Goal    string  `json:"goal"`    // capped at capGoalRunes
	Verdict string  `json:"verdict"` // run rollup: pass | doubt | fail | none
	Pass    int     `json:"pass"`    // VerifiedPass
	Doubt   int     `json:"doubt"`   // VerifiedDoubt
	Fail    int     `json:"fail"`    // VerifiedFail
	Done    int     `json:"done"`
	Failed  int     `json:"failed"`
	Tasks   int     `json:"tasks"` // len(Outcomes)
	Model   string  `json:"model"`
	Tokens  int     `json:"tokens"`   // TotalTokens (prompt+completion, cache hits included)
	CostUSD float64 `json:"cost_usd"` // TotalCostUSD via internal/pricing
	// git Δ summed over the run's local commits (the morning-review
	// footprint, v8 柱 R R1).
	Files      int `json:"files"`
	Insertions int `json:"insertions"`
	Deletions  int `json:"deletions"`
	// JudgeErrors is an empty slice, never nil or omitted, when no judge call
	// failed.
	JudgeErrors []string `json:"judge_errors"`
}

// OverallVerdict folds the counts, fail over doubt over pass; "none" means
// nothing was judged and must not read as pass.
func (r Report) OverallVerdict() string {
	switch {
	case r.VerifiedFail > 0:
		return verifier.Fail
	case r.VerifiedDoubt > 0:
		return verifier.Doubt
	case r.VerifiedPass > 0:
		return verifier.Pass
	default:
		return "none"
	}
}

// Line projects a Report into its persistent row. model is the run's
// lane (Report itself doesn't carry it — the caller wired the fleet
// and knows it); ts is the run end (injected so tests can pin it).
func (r Report) Line(model string, ts time.Time) ReportLine {
	ln := ReportLine{
		TS:      ts.UTC().Format(time.RFC3339),
		Goal:    capRunes(r.Goal, capGoalRunes),
		Verdict: r.OverallVerdict(),
		Pass:    r.VerifiedPass,
		Doubt:   r.VerifiedDoubt,
		Fail:    r.VerifiedFail,
		Done:    r.Done,
		Failed:  r.Failed,
		Tasks:   len(r.Outcomes),
		Model:   model,
		Tokens:  r.TotalTokens,
		CostUSD: r.TotalCostUSD,
	}
	for _, o := range r.Outcomes {
		ln.Files += o.Files
		ln.Insertions += o.Insertions
		ln.Deletions += o.Deletions
		if o.Verdict != nil && o.Verdict.JudgeError != "" && len(ln.JudgeErrors) < capJudgeErrs {
			// The cap limits only the judge errors; breaking out of the loop
			// would truncate the diff totals.
			ln.JudgeErrors = append(ln.JudgeErrors, capRunes(o.Verdict.JudgeError, capJudgeErrRunes))
		}
	}
	if ln.JudgeErrors == nil {
		ln.JudgeErrors = []string{} // always-present key, empty not absent
	}
	return ln
}

// appendLock serialises in-process appends to the ledger (same shape
// as subagent's indexLock). Cross-process concurrency falls to the
// O_APPEND single-write discipline below.
var appendLock sync.Mutex

// AppendReportLine writes one row in a single O_APPEND Write so concurrent
// appenders cannot interleave. Callers log a failure and carry on.
func AppendReportLine(path string, ln ReportLine) error {
	body, err := json.Marshal(ln)
	if err != nil {
		return fmt.Errorf("autopilot: marshal report line: %w", err)
	}
	body = append(body, '\n')

	appendLock.Lock()
	defer appendLock.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("autopilot: mkdir report ledger parent: %w", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("autopilot: open report ledger: %w", err)
	}
	defer f.Close()
	if _, err := f.Write(body); err != nil {
		return fmt.Errorf("autopilot: write report ledger: %w", err)
	}
	return nil
}

// capRunes truncates s to at most n runes (rune-safe, no ellipsis —
// the ledger keeps raw prefixes, display truncation is Body()'s job).
func capRunes(s string, n int) string {
	if len(s) <= n {
		return s // fast path: bytes <= runes always
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
