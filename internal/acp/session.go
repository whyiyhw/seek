// session.go owns the ACP session's working-directory contract
// (feature-paseo-provider.md §2.2 D-1, feature-acp.md backlog ⑥).
//
// The session's working directory arrives as session/new's (and
// session/load's) `cwd` parameter. Paseo 0.20.x spawns one `seek acp`
// per agent IN the agent's cwd and sends the same dir; only its
// model/controls probes start at "/" (one session/new, never a prompt).
// Older headless drivers spawned seek without a cwd at all, so the
// parameter is authoritative, never the inherited process cwd.
// AnchorSession is the single place that turns the parameter into the
// session's actual working directory. It must cover BOTH
// path-resolution conventions alive in the tool layer:
//
//   - policy-anchored: read/edit/write (Policy.Resolve) and bash
//     (cmd.Dir = Policy.CWD()) → covered by Policy.Reanchor;
//   - process-anchored: grep/list_dir walk and git exec inherit the
//     PROCESS cwd → covered by os.Chdir.
//
// Skipping either half leaves some of the toolbox running in the
// daemon's cwd — the "not degraded, all wrong" failure mode D-1 warns
// about. Zed is unaffected: it spawns seek IN the project dir and sends
// the same dir as cwd, so the anchor is a behavioural no-op there.
package acp

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/whyiyhw/seek/internal/paths"
)

// Reanchorer is the subset of *permission.Policy the session cwd
// contract needs. permission.Policy satisfies it structurally; the
// indirection keeps package acp composable without importing the
// permission layer (transport composes via the Backend, not the other
// way round).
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

// ResolveAnchor validates a session cwd WITHOUT touching the process or
// the policy — the record-only half of AnchorSession for the SECOND and
// later sessions (ACP·P1-2, backlog ③): anchoring the live process per
// session/new would yank the cwd out from under whichever session's turn
// is running (session/new has no in-flight check, by design). The
// recorded anchor becomes effective at that session's next turn — the
// backend's activate runs the full AnchorSession there, under the turn
// gate. Failure contract matches AnchorSession's: a cwd that cannot be
// used fails loud at session/new time, so no session starts pointing at
// a directory that isn't there.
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

// ErrCwdGone marks a session cwd that no longer exists (or is no longer
// a directory) — e.g. Paseo resuming an archived agent whose worktree
// was deleted. session/load degrades on it (history viewable, session
// not runnable) instead of failing the whole load.
var ErrCwdGone = errors.New("working directory no longer exists")

// cwdGone reports whether abs is missing or not a directory.
func cwdGone(abs string) bool {
	fi, err := os.Stat(abs)
	return errors.Is(err, fs.ErrNotExist) || (err == nil && !fi.IsDir())
}

// StartDirMismatch returns a stderr warning when sessionCwd resolves to
// a different directory than startDir (the `seek acp` process start
// dir, against which memory, the system prompt, skills, hooks and
// mcp.json were resolved), or "" when they match or startDir is
// unknown. Both sides go through EvalSymlinks so /tmp vs /private/tmp
// is a match. Callers emit it once per session/new or session/load —
// never per turn.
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

// AnchorSession resolves session/new's cwd parameter into an Anchor
// and makes it effective: process cwd + policy re-anchor move together,
// so every tool — whichever convention it resolves paths by — lands in
// the session directory. An empty cwd anchors to the CURRENT directory
// (the pre-D-1 behaviour, and what Zed-equivalent clients get for
// free). A cwd that cannot be chdir'd into fails loud: session/new
// returns the error and no session starts, rather than silently
// running in the daemon's directory.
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
