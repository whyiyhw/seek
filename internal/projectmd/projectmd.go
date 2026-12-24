// Package projectmd discovers and loads the per-project instructions
// file that seek auto-appends to the system prompt at startup.
//
// Convention: `AGENTS.md` — the neutral, tool-agnostic filename that
// Cursor, Aider, and others have converged on. We deliberately don't
// also load CLAUDE.md or .cursorrules — picking one canonical source
// avoids drift questions ("which one wins when they disagree?") and
// keeps the startup story easy to explain. Users who want their
// existing CLAUDE.md to be picked up can rename or symlink it.
//
// Scope is the PROJECT, not a depth count. The project is the working
// directory itself, extended up to the nearest working-tree root — a
// directory holding a `.git` entry (directory, or file: worktrees and
// submodules have a file). The walk stops there, at most maxAscend
// levels, first hit wins:
//
//   - Above a repo is somebody else's project, so a repo nested under
//     ~/code no longer inherits ~/code/AGENTS.md.
//   - With no repo marker anywhere above, the documented 5-level walk
//     stands: a plain non-git tree of directories keeps sharing the
//     parent file it always shared. What changes is that the walk never
//     reaches home from below, and never crosses a repo root — the two
//     ways a file came to act as a machine-wide instruction source
//     without anyone designing it.
//   - The walk never climbs INTO the home directory, git-tracked
//     dotfiles repo or not. Cross-project rules belong in
//     ~/.seek/soul.md, which has a token budget and exactly one writer
//     (`seek -dream`); AGENTS.md has neither. Result.Skipped names such
//     a file so the wiring layer can say so out loud instead of
//     dropping it in silence.
//
// Running IN home is not climbing into it: ~/AGENTS.md then is the
// working directory's own file, same as any other, and is read
// normally.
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

// maxAscend caps how far up the directory tree we walk. Five levels
// is enough to find a project root from any reasonable subdirectory
// (src/foo/bar/baz still reaches the root) without scanning all the
// way to "/" on machines where seek is launched from a deep path.
const maxAscend = 5

// maxBytes is the hard ceiling on how much we'll inject into the
// system prompt. A multi-MB file would obliterate the context window
// and probably indicates the user pointed us at the wrong file
// (e.g. a CHANGELOG). 64 KB is well above the realistic ceiling for
// human-written project instructions and well below what a 128K-1M
// model can stomach.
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
	// Walk PHYSICAL paths: on macOS /tmp and /var are symlinks into
	// /private, and a cwd and a $HOME spelled differently would never
	// match — silently re-opening the home hole this rule closes. The
	// reported path is translated back to the caller's spelling, so a
	// project's root and its AGENTS.md don't read as two different
	// directories.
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

// respell maps a physical path back to the spelling the caller used
// (physical start → spelled start), keeping the same number of levels
// climbed, so a candidate found in an ancestor lands in the spelled
// tree too. A path that is not reachable by climbing (a sibling, or a
// different volume) is returned unchanged.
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

// walk climbs from start for at most maxAscend levels: first hit wins.
// It never climbs INTO home from below (a stray ~/AGENTS.md is not a
// machine-wide file), and a non-empty limit — the working-tree root —
// ends it, because above a repo root is somebody else's project.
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
			// Real read error (permission, IO) — surface it rather
			// than silently skipping. A misconfigured AGENTS.md that
			// can't be read is probably a thing the user wants to
			// know about.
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

// projectLimit returns the working-tree root at or above start (the
// directory the walk may not climb past), or "" when there is none —
// a plain non-git tree then keeps the documented 5-level walk. Home
// stops the scan: a dotfiles repo at ~ must not behave like a root for
// the directories beneath it, and running IN home bounds it at home
// itself, so nothing above home is ever read.
//
// The scan is itself unbounded (one Stat per level, the chain git
// walks): a repo root is a fact on disk, not a guess about depth.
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

// refusedHomeFile names home's AGENTS.md when the walk refused to reach
// it — i.e. when the working directory is below home and the file
// exists. Reported in home's spelled form so the message matches what
// the user sees in their shell.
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
		// Drop trailing bytes to avoid splitting a multi-byte UTF-8
		// character. The loop caps at 3 iterations (max continuation
		// bytes for a 4-byte rune) and bails if the input contains
		// invalid UTF-8 beyond a simple truncated rune.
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

// Section formats Content as a system-prompt-ready block, with the
// source path labelled so the model knows where the instructions
// came from. Returns "" when r.Path is empty so callers can simply
// concatenate without a nil check.
func (r Result) Section() string {
	if r.Path == "" {
		return ""
	}
	return fmt.Sprintf("# Project instructions (from %s)\n\n%s\n", r.Path, r.Content)
}
