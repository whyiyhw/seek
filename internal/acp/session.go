// The session cwd comes from session/new or session/load, never the process
// cwd. AnchorSession must cover both conventions: policy-anchored tools
// (Policy.Reanchor) and git exec, which inherits the process cwd (os.Chdir).
package acp

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/whyiyhw/seek/internal/paths"
)

// Reanchorer is the subset of *permission.Policy the session cwd contract
// needs.
type Reanchorer interface {
	Reanchor(cwd string) error
}

// Anchor is the resolved per-session working directory.
type Anchor struct {
	// Abs is the absolute project root the session runs in.
	Abs string
	// ProjectID is paths.ProjectID(Abs) — the 16-hex namespace under
	// ~/.seek/projects/ that archives project-scoped state.
	ProjectID string
	// Name is filepath.Base(Abs) — the human-facing project name, used
	// as the ACP sessionId only under --no-save (no durable id there).
	Name string
}

// ResolveAnchor validates a cwd without touching process or policy, used for
// later sessions: anchoring at session/new would yank the cwd from under
// another session's running turn.
func ResolveAnchor(cwd string) (Anchor, error) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return Anchor{}, fmt.Errorf("acp: resolve session cwd %q: %w", cwd, err)
	}
	fi, serr := os.Stat(abs)
	if serr != nil {
		if errors.Is(serr, fs.ErrNotExist) {
			return Anchor{}, fmt.Errorf("acp: session cwd %q: %w (%w)", abs, ErrCwdGone, serr)
		}
		return Anchor{}, fmt.Errorf("acp: session cwd %q: %w", abs, serr)
	}
	if !fi.IsDir() {
		return Anchor{}, fmt.Errorf("acp: session cwd %q: %w (not a directory)", abs, ErrCwdGone)
	}
	return Anchor{Abs: abs, ProjectID: paths.ProjectID(abs), Name: filepath.Base(abs)}, nil
}

// ErrCwdGone marks a session cwd that no longer exists; session/load degrades
// on it (history viewable, not runnable).
var ErrCwdGone = errors.New("working directory no longer exists")

// cwdGone reports whether abs is missing or not a directory.
func cwdGone(abs string) bool {
	fi, err := os.Stat(abs)
	return errors.Is(err, fs.ErrNotExist) || (err == nil && !fi.IsDir())
}

// StartDirMismatch returns a warning when sessionCwd differs from the process
// start dir, against which memory, prompt, skills, hooks and mcp.json were
// resolved; "" otherwise.
func StartDirMismatch(startDir, sessionCwd string) string {
	if startDir == "" {
		return ""
	}
	canon := func(p string) string {
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return filepath.Clean(p)
	}
	a, b := canon(startDir), canon(sessionCwd)
	if a == b {
		return ""
	}
	return fmt.Sprintf("acp: WARNING session cwd %s differs from process start dir %s — project memory/system prompt/skills/hooks/mcp.json come from the start dir; run one `seek acp` per project with that dir as its working directory", b, a)
}

// AnchorSession moves the process cwd and the policy to cwd together. Empty
// means the current directory; an unusable cwd fails session/new.
func AnchorSession(cwd string, policy Reanchorer) (Anchor, error) {
	// filepath.Abs("") resolves to the process cwd — the "default stays
	// the current directory" branch falls out of the same code path.
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return Anchor{}, fmt.Errorf("acp: resolve session cwd %q: %w", cwd, err)
	}
	// Process anchor first: covers git exec + the walking tools. A
	// deleted/unreadable dir errors here instead of half-anchoring.
	if err := os.Chdir(abs); err != nil {
		if cwdGone(abs) {
			return Anchor{}, fmt.Errorf("acp: session cwd %q: %w (%w)", abs, ErrCwdGone, err)
		}
		return Anchor{}, fmt.Errorf("acp: session cwd %q: %w", abs, err)
	}
	// Policy anchor second: read/edit/write/bash + the cwd-inside write
	// whitelist follow. Tools hold the *Policy by pointer, so the
	// re-anchor reaches all of them without rebuilding the registry.
	if policy != nil {
		if err := policy.Reanchor(abs); err != nil {
			return Anchor{}, fmt.Errorf("acp: reanchor policy to %q: %w", abs, err)
		}
	}
	return Anchor{Abs: abs, ProjectID: paths.ProjectID(abs), Name: filepath.Base(abs)}, nil
}
