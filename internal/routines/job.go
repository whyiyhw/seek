package routines

import (
	"encoding/json"
	"fmt"
	"regexp"
	"time"
)

// The snake_case keys are a persisted schema: renaming one silently loses
// values on Load.
type Job struct {
	Name        string    `json:"name"`
	Schedule    Schedule  `json:"schedule"`
	Prompt      string    `json:"prompt"`
	ProjectRoot string    `json:"project_root,omitempty"`
	Created     time.Time `json:"created_at"`
	NextRun     time.Time `json:"next_run_at,omitzero"`
	LastRun     time.Time `json:"last_run_at,omitzero"`
	LastRunID   string    `json:"last_run_id,omitempty"`
	LastStatus  string    `json:"last_status,omitempty"`
	LastError   string    `json:"last_error,omitempty"`
	MaxRuns     int       `json:"max_runs,omitempty"`
	RunCount    int       `json:"run_count,omitempty"`
	Yolo        bool      `json:"yolo,omitempty"`
	Notify      string    `json:"notify,omitempty"`
	// Autopilot makes the tick fire `seek autopilot run <prompt>` instead
	// of `seek -p <prompt>` (v7 柱 N: scheduled unattended orchestration).
	Autopilot bool `json:"autopilot,omitempty"`
	// Goal makes the tick fire `seek goal run <prompt>` — a scheduled
	// single-agent loop-until-condition-met (M-goal.4). Mutually exclusive
	// with Autopilot in practice; if both set, Autopilot wins in the tick.
	Goal bool `json:"goal,omitempty"`
}

type jobWire struct {
	Name        string    `json:"name"`
	Schedule    string    `json:"schedule"`
	Prompt      string    `json:"prompt"`
	ProjectRoot string    `json:"project_root,omitempty"`
	Created     time.Time `json:"created_at"`
	NextRun     time.Time `json:"next_run_at,omitzero"`
	LastRun     time.Time `json:"last_run_at,omitzero"`
	LastRunID   string    `json:"last_run_id,omitempty"`
	LastStatus  string    `json:"last_status,omitempty"`
	LastError   string    `json:"last_error,omitempty"`
	MaxRuns     int       `json:"max_runs,omitempty"`
	RunCount    int       `json:"run_count,omitempty"`
	Yolo        bool      `json:"yolo,omitempty"`
	Notify      string    `json:"notify,omitempty"`
	// Autopilot makes the tick fire `seek autopilot run <prompt>` instead
	// of `seek -p <prompt>` (v7 柱 N: scheduled unattended orchestration).
	Autopilot bool `json:"autopilot,omitempty"`
	// Goal makes the tick fire `seek goal run <prompt>` (M-goal.4).
	Goal bool `json:"goal,omitempty"`
}

// MarshalJSON serialises Job with Schedule flattened to its
// Raw string. Round-trips via UnmarshalJSON.
func (j Job) MarshalJSON() ([]byte, error) {
	w := jobWire{
		Name:        j.Name,
		Schedule:    j.Schedule.Raw,
		Prompt:      j.Prompt,
		ProjectRoot: j.ProjectRoot,
		Created:     j.Created,
		NextRun:     j.NextRun,
		LastRun:     j.LastRun,
		LastRunID:   j.LastRunID,
		LastStatus:  j.LastStatus,
		LastError:   j.LastError,
		MaxRuns:     j.MaxRuns,
		RunCount:    j.RunCount,
		Yolo:        j.Yolo,
		Notify:      j.Notify,
		Autopilot:   j.Autopilot,
		Goal:        j.Goal,
	}
	return json.Marshal(w)
}

func (j *Job) UnmarshalJSON(data []byte) error {
	var w jobWire
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	s, err := ParseSchedule(w.Schedule)
	if err != nil {
		return fmt.Errorf("routines: job %q has invalid schedule: %w", w.Name, err)
	}
	*j = Job{
		Name:        w.Name,
		Schedule:    s,
		Prompt:      w.Prompt,
		ProjectRoot: w.ProjectRoot,
		Created:     w.Created,
		NextRun:     w.NextRun,
		LastRun:     w.LastRun,
		LastRunID:   w.LastRunID,
		LastStatus:  w.LastStatus,
		LastError:   w.LastError,
		MaxRuns:     w.MaxRuns,
		RunCount:    w.RunCount,
		Yolo:        w.Yolo,
		Notify:      w.Notify,
		Autopilot:   w.Autopilot,
		Goal:        w.Goal,
	}
	return nil
}

// Filesystem-safe on purpose: names appear in runs/<name>.lock paths.
var validNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

func ValidateName(name string) error {
	if name == "" {
		return fmt.Errorf("routines: job name required")
	}
	if !validNameRe.MatchString(name) {
		return fmt.Errorf("routines: job name %q invalid: must match ^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$ (alnum + dash + underscore, starts alnum, max 64 chars)", name)
	}
	return nil
}

// Status constants for LastStatus + run record events. Wire
// format (read by routinescli list / TUI panel): renaming would
// break existing jobs.jsonl entries.
const (
	StatusScheduled = "scheduled"
	StatusCompleted = "completed"
	StatusFailed    = "failed"
	StatusKilled    = "killed"
)

const (
	NotifyAlways    = "always"
	NotifyOnFailure = "on_failure"
	NotifyNever     = "never"
)

// ValidateNotify returns nil iff s is one of the three known
// values OR empty (defaults to always). Public so CLI can
// pre-flight.
func ValidateNotify(s string) error {
	switch s {
	case "", NotifyAlways, NotifyOnFailure, NotifyNever:
		return nil
	}
	return fmt.Errorf("routines: notify %q invalid: must be always | on_failure | never", s)
}
