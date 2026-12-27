// Package memory is the storage layer for seek's memory: L (~/.seek/soul.md,
// cross-project) and M (~/.seek/projects/<id>/, per project). S, the session, is
// internal/session's.
package memory

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/whyiyhw/seek/internal/atomicfile"
	"github.com/whyiyhw/seek/internal/paths"
)

// SchemaVersion is the wire version of Entry / Manifest. Bumped only on
// breaking changes; readers tolerant of additive fields don't bump.
const SchemaVersion = 1

// LastRecalledAt is never zero (initialised to CreatedAt) so decay scoring
// always has an anchor.
type Entry struct {
	SchemaVersion  int       `json:"schema_version"`
	Name           string    `json:"name"`
	Tagline        string    `json:"tagline"`
	Content        string    `json:"content"`
	Tags           []string  `json:"tags,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	LastRecalledAt time.Time `json:"last_recalled_at"`
	RecallCount    int       `json:"recall_count"`
	Pinned         bool      `json:"pinned,omitempty"`
	Stale          bool      `json:"stale,omitempty"`
	// Injection counts as use: it joins the max() anchor in Score() so
	// continuously-injected entries don't go stale. Zero if never injected.
	LastInjectedAt time.Time `json:"last_injected_at,omitzero"`
	// `omitzero`, not `omitempty`, which does nothing for time.Time.
	StaleSince      time.Time `json:"stale_since,omitzero"`
	SourceSessionID string    `json:"source_session_id,omitempty"`

	AutoSourced bool `json:"auto_sourced,omitempty"`

	// At autoPromoteObservations, Add flips AutoSourced to false.
	ObserveCount int `json:"observe_count,omitempty"`
}

type Manifest struct {
	SchemaVersion int       `json:"schema_version"`
	ProjectID     string    `json:"project_id"`
	AbsPath       string    `json:"abs_path"`
	FirstSeen     time.Time `json:"first_seen"`
	LastSeen      time.Time `json:"last_seen"`
}

// IndexEntry is the (name, tagline) pair used to build the M-index that
// PrePromptHook injects on every Prompt (PRD §5). Sorted by Name in
// Project.Index — byte stability is load-bearing for prefix-cache.
type IndexEntry struct {
	Name    string
	Tagline string
}

// projectID is a thin wrapper around paths.ProjectID kept for
// backward compatibility with this package's test helpers. New
// code should prefer paths.ProjectID directly.
func projectID(absPath string) string {
	return paths.ProjectID(absPath)
}

// isValidProjectID enforces the 16-lowercase-hex shape so a malformed
// .seek/project-id (hand-edited file, foreign tool, truncated write)
// can't punch a hole in the projects directory tree.
func isValidProjectID(s string) bool {
	if len(s) != 16 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// Several seek processes write these files concurrently, so the temp name must
// be unique; read-modify-write is still last-writer-wins.
func atomicWrite(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return atomicfile.Write(path, data, 0o644)
}

// ErrNotFound is returned by Project.TouchRecall when the named entry
// doesn't exist. Add / Remove are idempotent and do NOT return this.
var ErrNotFound = errors.New("memory: entry not found")
