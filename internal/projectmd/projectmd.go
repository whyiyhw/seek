// Package projectmd loads the project's AGENTS.md for the system prompt. The
// walk never climbs into home or past a repo root, so no file silently becomes
// a machine-wide instruction source.
package projectmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

// Filename is the conventional file we look for. Exported so tests
// and the /skills-equivalent introspection commands can reference it
// without hardcoding the string.
const Filename = "AGENTS.md"

// gitMarker is the working-tree marker: a directory carrying it is a
// project root, and the walk stops there.
const gitMarker = ".git"

const maxAscend = 5

// maxBytes is the hard ceiling on what is injected into the system prompt.
const maxBytes = 64 * 1024

// Result is what Load returns. Path is empty when no file was found
// (not an error — most projects won't have one), and also when a
// home-level file was refused (Skipped names it in that case).
type Result struct {
	Content  string
	Path     string // absolute path of the file we read; empty if none
	Bytes    int    // raw byte count, before any truncation marker
	Truncate bool   // true if we cut Content off at maxBytes
	Skipped  string // home-level AGENTS.md the walk refused to inject
}

// Load walks up from startDir looking for AGENTS.md inside the project
// only. It returns a Result and any read error that wasn't "not found".
// A missing file is the common case — Result{Path: ""} with nil error.
func Load(startDir string) (Result, error) {
	if startDir == "" {
		// Fall back to cwd if the caller didn't pass one. Useful for
		// tests; production always passes the resolved working dir.
		var err error
		startDir, err = os.Getwd()
		if err != nil {
			return Result{}, err
		}
	}

	spelled, err := filepath.Abs(startDir)
	if err != nil {
		return Result{}, err
	}
	// Walk physical paths (macOS /tmp and /var are symlinks), or cwd and $HOME
	// spelled differently never match and the home rule is bypassed.
	start := canonical(spelled)
	homeSpelled := homeDir()
	home := canonical(homeSpelled)

	res, err := walk(start, projectLimit(start, home), home)
	if err != nil {
		return Result{}, err
	}
	res.Path = respell(spelled, start, res.Path)
	if res.Path == "" {
		// A home-level file is out of scope from BELOW home. Report it
		// so the user learns where cross-project rules go instead of
		// wondering why their file does nothing.
		res.Skipped = refusedHomeFile(home, start, homeSpelled)
	}
	return res, nil
}

// A path not reachable by climbing is returned unchanged.
func respell(spelled, start, found string) string {
	if found == "" || spelled == start {
		return found
	}
	rel, err := filepath.Rel(start, found)
	if err != nil {
		return found
	}
	up := 0
	for rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		up++
		rel = strings.TrimPrefix(rel, "..")
		rel = strings.TrimPrefix(rel, string(filepath.Separator))
		if rel == "" {
			break
		}
	}
	base := spelled
	for range up {
		parent := filepath.Dir(base)
		if parent == base {
			return found // climbed past the spelled root: no mapping
		}
		base = parent
	}
	if rel == "" {
		return base
	}
	return filepath.Join(base, rel)
}

// Never climbs into home from below; a non-empty limit (the working-tree root)
// ends the walk.
func walk(start, limit, home string) (Result, error) {
	dir := start
	for range maxAscend {
		if sameDir(dir, home) && !sameDir(dir, start) {
			// Reached home from below: its file is not this project's,
			// and nothing above home is a project either.
			break
		}

		candidate := filepath.Join(dir, Filename)
		data, err := os.ReadFile(candidate)
		if err == nil {
			return shape(candidate, data), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return Result{}, fmt.Errorf("projectmd: %s: %w", candidate, err)
		}

		if limit != "" && sameDir(dir, limit) {
			// Reached the project root without a hit: above this is
			// somebody else's project.
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			// Hit filesystem root before we found anything.
			break
		}
		dir = parent
	}
	return Result{}, nil
}

// Home stops the scan: a dotfiles repo at ~ must not act as a root for
// directories beneath it.
func projectLimit(start, home string) string {
	if sameDir(start, home) {
		// Running IN home: home is the boundary, repo or not — nothing
		// above home is a project, and a dotfiles repo at home is not
		// one either.
		return start
	}
	for d := start; ; {
		if sameDir(d, home) {
			return ""
		}
		if _, err := os.Stat(filepath.Join(d, gitMarker)); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
}

// homeDir returns the user's home directory, cleaned, or "" when it
// can't be resolved (os.UserHomeDir honours $HOME / %USERPROFILE%).
func homeDir() string {
	h, err := os.UserHomeDir()
	if err != nil || h == "" {
		return ""
	}
	return filepath.Clean(h)
}

// canonical resolves symlinks when it can; a path that does not exist
// (or a platform that refuses) is returned unchanged. Only for identity
// comparisons, never for reading.
func canonical(p string) string {
	if p == "" {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(r)
	}
	return p
}

func refusedHomeFile(home, start, homeSpelled string) string {
	if home == "" || sameDir(home, start) {
		return ""
	}
	if _, err := os.Stat(filepath.Join(home, Filename)); err != nil {
		return ""
	}
	return filepath.Join(homeSpelled, Filename)
}

// sameDir compares two directory paths for identity. Case folding on
// Windows only: elsewhere /Home/x and /home/x are different directories,
// and folding them would widen the search window.
func sameDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	return runtime.GOOS == "windows" && strings.EqualFold(a, b)
}

func shape(path string, data []byte) Result {
	r := Result{
		Path:  path,
		Bytes: len(data),
	}
	if len(data) > maxBytes {
		b := data[:maxBytes]
		// Trim to avoid splitting a multi-byte UTF-8 rune, at most 3 bytes.
		for i := 0; i < 3 && len(b) > 0 && !utf8.Valid(b); i++ {
			b = b[:len(b)-1]
		}
		r.Content = string(b) +
			fmt.Sprintf("\n\n…[truncated %d bytes; AGENTS.md is too large — keep it under %d KB]\n",
				len(data)-len(b), maxBytes/1024)
		r.Truncate = true
	} else {
		r.Content = string(data)
	}
	return r
}

// Returns "" when r.Path is empty.
func (r Result) Section() string {
	if r.Path == "" {
		return ""
	}
	return fmt.Sprintf("# Project instructions (from %s)\n\n%s\n", r.Path, r.Content)
}
