package routines

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/whyiyhw/seek/internal/paths"
)

// The mutex only serialises in-process callers; cross-process safety comes
// from tick.lock.
type Store struct {
	path string // jobs.jsonl path; resolved once at OpenStore
	mu   sync.Mutex
}

func OpenStore() (*Store, error) {
	p, err := paths.CronJobs()
	if err != nil {
		return nil, fmt.Errorf("routines: resolve jobs path: %w", err)
	}
	return &Store{path: p}, nil
}

func OpenStoreAt(jobsPath string) *Store {
	return &Store{path: jobsPath}
}

func (s *Store) List() ([]Job, error) {
	if s == nil {
		return nil, errors.New("routines: nil Store")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked()
}

func (s *Store) Get(name string) (Job, error) {
	if s == nil {
		return Job{}, errors.New("routines: nil Store")
	}
	if err := ValidateName(name); err != nil {
		return Job{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, err := s.loadLocked()
	if err != nil {
		return Job{}, err
	}
	for _, j := range jobs {
		if j.Name == name {
			return j, nil
		}
	}
	return Job{}, fmt.Errorf("%w: %s", ErrJobNotFound, name)
}

// ErrJobNotFound is returned by Get / Delete when the named
// job isn't registered. Callers errors.Is against it.
var ErrJobNotFound = errors.New("routines: job not found")

var ErrJobExists = errors.New("routines: job already exists (use Force to overwrite)")

// CreateOptions controls Create's overwrite behaviour. Default
// is "fail on duplicate name" — silent overwrite would lose
// the user's prior prompt without acknowledgement.
type CreateOptions struct {
	Force bool
}

// Without opts.Force a duplicate name returns ErrJobExists; Created is
// preserved on overwrite.
func (s *Store) Create(j Job, opts CreateOptions) error {
	if s == nil {
		return errors.New("routines: nil Store")
	}
	if err := ValidateName(j.Name); err != nil {
		return err
	}
	if err := ValidateNotify(j.Notify); err != nil {
		return err
	}
	if j.Schedule.IsZero() {
		return errors.New("routines: Create: Schedule required (use ParseSchedule first)")
	}
	if j.Prompt == "" {
		return errors.New("routines: Create: Prompt required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	existing, err := s.loadLocked()
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	if j.Created.IsZero() {
		j.Created = now
	}
	if j.NextRun.IsZero() {
		// First fire defaults to NOW + Schedule.Every so the
		// initial wait matches the period. A scheduled job
		// doesn't fire "immediately on registration".
		j.NextRun = j.Schedule.Next(now)
	}
	if j.LastStatus == "" {
		j.LastStatus = StatusScheduled
	}
	if j.Notify == "" {
		j.Notify = NotifyAlways
	}

	// Find existing entry by name. Force=true → overwrite,
	// preserving created_at + run_count. Force=false →
	// ErrJobExists.
	idx := -1
	for i, e := range existing {
		if e.Name == j.Name {
			idx = i
			break
		}
	}
	if idx >= 0 {
		if !opts.Force {
			return fmt.Errorf("%w: %s", ErrJobExists, j.Name)
		}
		// Preserve historical fields on overwrite. The user is
		// updating definition, not resetting accounting.
		j.Created = existing[idx].Created
		j.RunCount = existing[idx].RunCount
		j.LastRun = existing[idx].LastRun
		j.LastRunID = existing[idx].LastRunID
		// LastStatus / LastError reflect prior run; keep them.
		if existing[idx].LastStatus != "" {
			j.LastStatus = existing[idx].LastStatus
		}
		j.LastError = existing[idx].LastError
		existing[idx] = j
	} else {
		existing = append(existing, j)
	}

	return s.saveLocked(existing)
}

// Delete removes the named job. Returns ErrJobNotFound if it
// doesn't exist — callers errors.Is to distinguish "already
// gone" from real I/O errors.
func (s *Store) Delete(name string) error {
	if s == nil {
		return errors.New("routines: nil Store")
	}
	if err := ValidateName(name); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	existing, err := s.loadLocked()
	if err != nil {
		return err
	}
	out := make([]Job, 0, len(existing))
	found := false
	for _, j := range existing {
		if j.Name == name {
			found = true
			continue
		}
		out = append(out, j)
	}
	if !found {
		return fmt.Errorf("%w: %s", ErrJobNotFound, name)
	}
	return s.saveLocked(out)
}

// A job that reaches MaxRuns is deleted, so one-shot jobs don't pile up.
// Returns ErrJobNotFound if it raced with Delete.
func (s *Store) MarkRun(name, runID, status, errMsg string, ranAt time.Time) error {
	if s == nil {
		return errors.New("routines: nil Store")
	}
	if err := ValidateName(name); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	existing, err := s.loadLocked()
	if err != nil {
		return err
	}
	idx := -1
	for i, j := range existing {
		if j.Name == name {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("%w: %s", ErrJobNotFound, name)
	}
	j := existing[idx]
	j.RunCount++
	j.LastRun = ranAt.UTC()
	j.LastRunID = runID
	j.LastStatus = status
	j.LastError = errMsg
	j.NextRun = j.Schedule.Next(ranAt)

	// MaxRuns hit → delete instead of rewrite. The job has
	// completed its lifetime.
	if j.MaxRuns > 0 && j.RunCount >= j.MaxRuns {
		out := append(existing[:idx], existing[idx+1:]...)
		return s.saveLocked(out)
	}

	existing[idx] = j
	return s.saveLocked(existing)
}

// Caller must hold s.mu. Malformed lines are skipped so one bad line doesn't
// make all jobs unreachable.
func (s *Store) loadLocked() ([]Job, error) {
	f, err := os.Open(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("routines: open jobs: %w", err)
	}
	defer f.Close()

	var out []Job
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var j Job
		if err := json.Unmarshal(line, &j); err != nil {
			continue // skip malformed; never fail the whole load
		}
		out = append(out, j)
	}
	if err := scanner.Err(); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("routines: scan jobs: %w", err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Caller must hold s.mu.
func (s *Store) saveLocked(jobs []Job) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("routines: mkdir cron dir: %w", err)
	}

	// The temp file must be in the same dir for an atomic rename, and uniquely
	// named: a fixed name is unsafe under concurrent callers.
	tmp, err := os.CreateTemp(filepath.Dir(s.path), filepath.Base(s.path)+".tmp.*")
	if err != nil {
		return fmt.Errorf("routines: create tmp: %w", err)
	}
	tmpPath := tmp.Name()

	enc := json.NewEncoder(tmp)
	enc.SetEscapeHTML(false) // matches session.Save / subagent.appendEvent
	for _, j := range jobs {
		if err := enc.Encode(j); err != nil {
			tmp.Close()
			os.Remove(tmpPath)
			return fmt.Errorf("routines: encode job %q: %w", j.Name, err)
		}
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return fmt.Errorf("routines: sync tmp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("routines: close tmp: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("routines: rename tmp → jobs: %w", err)
	}
	return nil
}
