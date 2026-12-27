package memory

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/whyiyhw/seek/internal/atomicfile"
	"github.com/whyiyhw/seek/internal/paths"
)

// Shared across projects; manual `seek -dream` runs do not reset LastDreamAt.
type DreamState struct {
	SchemaVersion      int       `json:"schema_version"`
	LastDreamAt        time.Time `json:"last_dream_at,omitzero"`
	SessionsSinceDream int       `json:"sessions_since_dream"`
}

// dreamStateFile is the path under SEEK_HOME holding DreamState. JSON
// (not JSONL) because it's a single object, not a stream.
const dreamStateFile = "dream-state.json"

// dreamStateSchemaVersion bumps if we ever change the on-disk shape.
const dreamStateSchemaVersion = 1

// Cadence defaults — sized for "dreaming once every couple of weeks at
// most" so the reasoner cost is bounded and the user has time to
// review L-pending entries between runs.
const (
	defaultDreamEverySessions = 20
	defaultDreamEveryDays     = 14
	envDreamSessions          = "SEEK_AUTO_DREAM_SESSIONS"
	envDreamDays              = "SEEK_AUTO_DREAM_DAYS"
	envAutoDream              = "SEEK_AUTO_DREAM"
)

// dreamStatePath returns the absolute path to dream-state.json.
// Exposed for tests that need to inspect or pre-plant state; production
// callers go through LoadDreamState / SaveDreamState.
func dreamStatePath() (string, error) {
	root, err := paths.Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, dreamStateFile), nil
}

// LoadDreamState reads the cadence file. Missing file returns a fresh
// zero-value state (no error) — first-run users should pass through
// without an error path.
func LoadDreamState() (*DreamState, error) {
	path, err := dreamStatePath()
	if err != nil {
		return nil, err
	}
	data, err := atomicfile.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &DreamState{SchemaVersion: dreamStateSchemaVersion}, nil
		}
		return nil, err
	}
	var s DreamState
	if err := json.Unmarshal(data, &s); err != nil {
		// Corrupt state file shouldn't break startup — same philosophy
		// as project manifest parse failures. Reset to a fresh state
		// and overwrite on the next save.
		return &DreamState{SchemaVersion: dreamStateSchemaVersion}, nil
	}
	if s.SchemaVersion == 0 {
		s.SchemaVersion = dreamStateSchemaVersion
	}
	return &s, nil
}

// SaveDreamState writes atomically (atomicWrite tmpfile + rename).
func (s *DreamState) Save() error {
	path, err := dreamStatePath()
	if err != nil {
		return err
	}
	s.SchemaVersion = dreamStateSchemaVersion
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWrite(path, data)
}

// DueResult is the structured verdict from IsDreamDue — exposed so
// callers can log WHY the cadence fired (or didn't) for telemetry.
type DueResult struct {
	Due             bool
	SessionsTrigger bool // SessionsSinceDream >= cap
	DaysTrigger     bool // now - LastDreamAt >= cap
	SessionCap      int
	DayCap          int
	SessionsSeen    int
	SinceLastDream  time.Duration // for telemetry; zero if never dreamed
}

// A zero LastDreamAt counts as just installed, so day 1 does not auto-dream.
func (s *DreamState) IsDreamDue(now time.Time) DueResult {
	sessionCap := readIntEnv(envDreamSessions, defaultDreamEverySessions)
	dayCap := readIntEnv(envDreamDays, defaultDreamEveryDays)

	r := DueResult{
		SessionCap:   sessionCap,
		DayCap:       dayCap,
		SessionsSeen: s.SessionsSinceDream,
	}
	if !s.LastDreamAt.IsZero() {
		r.SinceLastDream = now.Sub(s.LastDreamAt)
	}

	if s.SessionsSinceDream >= sessionCap {
		r.SessionsTrigger = true
	}
	// Days trigger only after LastDreamAt is set — otherwise a fresh
	// install would meet the days condition on session 1.
	if !s.LastDreamAt.IsZero() && now.Sub(s.LastDreamAt) >= time.Duration(dayCap)*24*time.Hour {
		r.DaysTrigger = true
	}
	r.Due = r.SessionsTrigger || r.DaysTrigger
	return r
}

func readIntEnv(name string, fallback int) int {
	v := os.Getenv(name)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

// Enabled by default; manual `seek -dream` ignores this.
func autoDreamEnabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(envAutoDream)))
	if v == "" {
		return true // default: enabled
	}
	return v == "1" || v == "true" || v == "yes" || v == "on"
}
