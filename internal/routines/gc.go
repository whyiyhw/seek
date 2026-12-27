package routines

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	DefaultRunsKeepRecent = 100

	// DefaultRunsMaxAge: 30 days. Long enough for monthly
	// review patterns; short enough that a runaway @every 1m
	// job (~43k runs/month) won't quietly fill 100MB+ of JSONL.
	DefaultRunsMaxAge = 30 * 24 * time.Hour

	DefaultMalformedKeepRecent = 20

	// DefaultMalformedMaxAge: 14 days. Short by design — a
	// quarantined payload that survived a fortnight without
	// inspection isn't going to be inspected.
	DefaultMalformedMaxAge = 14 * 24 * time.Hour
)

// gcEntry holds a directory entry with mtime cached, so sort
// doesn't restat every comparison. Pre-filtered by extension.
type gcEntry struct {
	name  string // basename, e.g. "20260528-100000-abc.jsonl"
	path  string // absolute path
	mtime time.Time
}

// Per-file failures don't abort the sweep. Caller must hold tick.lock, or a
// freshly written file could be deleted.
func gcByAgeAndCount(dir, suffix string, keepRecent int, maxAge time.Duration, now time.Time) (int, error) {
	if keepRecent <= 0 && maxAge <= 0 {
		return 0, nil
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// Directory missing = nothing to GC. Tick may run
			// before any cron job has fired (runs/ dir not yet
			// created); that's normal, not an error.
			return 0, nil
		}
		return 0, fmt.Errorf("routines: gc readdir %s: %w", dir, err)
	}

	// Filter to plain files matching suffix. We use d.Info() for
	// mtime since ReadDir returns DirEntry without it.
	filtered := make([]gcEntry, 0, len(entries))
	for _, d := range entries {
		if !d.Type().IsRegular() {
			continue // skip subdirs (e.g. .malformed/), symlinks
		}
		name := d.Name()
		if !strings.HasSuffix(name, suffix) {
			continue // skip e.g. <job>.lock files mixed in runsDir
		}
		info, err := d.Info()
		if err != nil {
			// Race with concurrent unlink — d existed at ReadDir
			// but disappeared before Info. Skip silently; the
			// file isn't there to GC anyway.
			continue
		}
		filtered = append(filtered, gcEntry{
			name:  name,
			path:  filepath.Join(dir, name),
			mtime: info.ModTime(),
		})
	}

	if len(filtered) == 0 {
		return 0, nil
	}

	// Sort by mtime DESCENDING (newest first). The "keep recent"
	// axis is now a simple "keep the first keepRecent of this
	// list"; the "max age" axis is a per-entry threshold check.
	slices.SortFunc(filtered, func(a, b gcEntry) int {
		if a.mtime.After(b.mtime) {
			return -1
		}
		if a.mtime.Before(b.mtime) {
			return 1
		}
		// Same mtime (coarse filesystem clock): the greater name is kept,
		// since run IDs embed a timestamp.
		if a.name > b.name {
			return -1
		}
		if a.name < b.name {
			return 1
		}
		return 0
	})

	removed := 0
	var errs []error
	cutoff := time.Time{}
	if maxAge > 0 {
		cutoff = now.Add(-maxAge)
	}
	for i, e := range filtered {
		drop := false
		if keepRecent > 0 && i >= keepRecent {
			drop = true
		}
		if !drop && maxAge > 0 && e.mtime.Before(cutoff) {
			drop = true
		}
		if !drop {
			continue
		}
		if err := os.Remove(e.path); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				// Lost a race with someone else (manual rm,
				// another GC pass). Not our problem.
				continue
			}
			errs = append(errs, fmt.Errorf("remove %s: %w", e.path, err))
			continue
		}
		removed++
	}
	if len(errs) > 0 {
		return removed, errors.Join(errs...)
	}
	return removed, nil
}

// Zero means the package default; KeepRecent -1 disables the count axis.
type GCRunsOptions struct {
	Dir        string        // required
	KeepRecent int           // 0 → DefaultRunsKeepRecent; -1 → disabled
	MaxAge     time.Duration // 0 → DefaultRunsMaxAge; -1 → disabled
	Now        time.Time     // 0 → time.Now()
}

// The `.jsonl` suffix filter is what keeps live `<name>.lock` files in the
// same directory untouched.
func GCRuns(opts GCRunsOptions) (int, error) {
	if opts.Dir == "" {
		return 0, errors.New("routines: GCRuns: Dir required")
	}
	keep := opts.KeepRecent
	switch {
	case keep == 0:
		keep = DefaultRunsKeepRecent
	case keep < 0:
		keep = 0 // disabled
	}
	maxAge := opts.MaxAge
	switch {
	case maxAge == 0:
		maxAge = DefaultRunsMaxAge
	case maxAge < 0:
		maxAge = 0 // disabled
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	return gcByAgeAndCount(opts.Dir, ".jsonl", keep, maxAge, now)
}

// GCMalformedOptions mirrors GCRunsOptions for the
// triggers/.malformed/<trigger-id>.json sweep.
type GCMalformedOptions struct {
	Dir        string
	KeepRecent int
	MaxAge     time.Duration
	Now        time.Time
}

func GCMalformedTriggers(opts GCMalformedOptions) (int, error) {
	if opts.Dir == "" {
		return 0, errors.New("routines: GCMalformedTriggers: Dir required")
	}
	keep := opts.KeepRecent
	switch {
	case keep == 0:
		keep = DefaultMalformedKeepRecent
	case keep < 0:
		keep = 0
	}
	maxAge := opts.MaxAge
	switch {
	case maxAge == 0:
		maxAge = DefaultMalformedMaxAge
	case maxAge < 0:
		maxAge = 0
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	return gcByAgeAndCount(opts.Dir, ".json", keep, maxAge, now)
}
