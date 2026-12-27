package hooksconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/whyiyhw/seek/internal/atomicfile"
)

// Trust is keyed on (ProjectPath, SHA256): changing the file expires it.
type TrustEntry struct {
	ProjectPath string `json:"project_path"`
	SHA256      string `json:"sha256"`
	// ApprovedAt is RFC3339 — not strictly needed by the gate logic but
	// invaluable for `seek hooks trust --list` and forensic debugging.
	ApprovedAt string `json:"approved_at"`
}

// Concurrent-safe.
type TrustStore struct {
	mu      sync.RWMutex
	path    string
	entries map[string]TrustEntry // key = ProjectPath
}

// NewTrustStore opens (or initialises) the trust file at the given
// path. ENOENT is fine — first invocation just starts with an empty
// map and writes on the first Approve.
func NewTrustStore(path string) (*TrustStore, error) {
	s := &TrustStore{
		path:    path,
		entries: make(map[string]TrustEntry),
	}
	body, err := atomicfile.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, fmt.Errorf("hooksconfig: read trust file %s: %w", path, err)
	}
	if len(body) == 0 {
		return s, nil
	}
	var raw struct {
		Entries []TrustEntry `json:"entries"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		// A corrupt trust file is treated as "nothing trusted", so the user
		// re-approves instead of every trusted project being disabled.
		return s, fmt.Errorf("hooksconfig: trust file %s unreadable, treating as empty: %w", path, err)
	}
	for _, e := range raw.Entries {
		s.entries[e.ProjectPath] = e
	}
	return s, nil
}

func (s *TrustStore) IsTrusted(projectPath, currentSha string) bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.entries[projectPath]
	if !ok {
		return false
	}
	return e.SHA256 == currentSha
}

func (s *TrustStore) Approve(projectPath, sha, approvedAt string) error {
	if s == nil {
		return errors.New("hooksconfig: nil TrustStore")
	}
	s.mu.Lock()
	s.entries[projectPath] = TrustEntry{
		ProjectPath: projectPath,
		SHA256:      sha,
		ApprovedAt:  approvedAt,
	}
	s.mu.Unlock()
	return s.save()
}

// Reset removes the entry for a given project — used by
// `seek hooks trust --reset`. ResetAll wipes the whole store. Both
// persist immediately.
func (s *TrustStore) Reset(projectPath string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	delete(s.entries, projectPath)
	s.mu.Unlock()
	return s.save()
}

func (s *TrustStore) ResetAll() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	s.entries = make(map[string]TrustEntry)
	s.mu.Unlock()
	return s.save()
}

// List returns a stable-ordered copy of all entries — used by
// `seek hooks trust` (no arg = list).
func (s *TrustStore) List() []TrustEntry {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TrustEntry, 0, len(s.entries))
	for _, e := range s.entries {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ProjectPath < out[j].ProjectPath })
	return out
}

// save serialises the entries to JSON and writes atomically via a
// .tmp rename. Concurrent saves are serialised by the caller's lock
// release — we re-acquire the read lock here.
func (s *TrustStore) save() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entries := make([]TrustEntry, 0, len(s.entries))
	for _, e := range s.entries {
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ProjectPath < entries[j].ProjectPath })
	payload := struct {
		Entries []TrustEntry `json:"entries"`
	}{Entries: entries}
	body, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return fmt.Errorf("hooksconfig: marshal trust: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("hooksconfig: mkdir trust dir: %w", err)
	}
	if err := atomicfile.Write(s.path, body, 0o644); err != nil {
		return fmt.Errorf("hooksconfig: write trust: %w", err)
	}
	return nil
}

func Sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
