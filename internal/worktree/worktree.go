// Package worktree manages seek-owned git worktrees for v5 柱 G subagent
// isolation (PRD docs/prd/archive/feature-subagent.md §3.8).
//
// Each worktree lives at ~/.seek/projects/<pid>/worktrees/<wt-id>/ and is
// anchored by a git ref under refs/seek/worktrees/<wt-id>.
//
// Dirty-discard safety net: when exit_worktree is called with
// if_dirty="discard", the current contents are stashed to
// refs/seek/discarded/<ts> BEFORE hard-resetting, giving the user a 48-hour
// window to recover an accidental discard.
package worktree

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/whyiyhw/seek/internal/paths"
)

type Worktree struct {
	// Used for the on-disk dir name AND the git ref namespace, so the two stay
	// aligned.
	ID string
	// Path is the absolute path to the worktree's root directory.
	// Callers pinning a child agent's cwd / tool execution
	// directory hand this to the consumer.
	Path string
	// Auto-generated as "seek/wt/<id>" when the Create caller didn't supply
	// one — the seek/ prefix keeps these branches out of the user's default
	// tab-completion.
	Branch string
	Base   string
}

// CleanupResult is the public outcome of Manager.Cleanup. Status
// is the wire-format-friendly result word ("cleaned" / "kept" /
// "discarded"); the rest is detail the calling tool surfaces.
type CleanupResult struct {
	Status   string // "cleaned" | "kept" | "discarded"
	Changes  int    // dirty file count at cleanup time
	Path     string // worktree path
	Branch   string // worktree branch
	StashRef string // populated when Status == "discarded" and Changes > 0
}

// Concurrency: the active map is mu-protected; git command calls happen
// WITHOUT the lock (they're slow and don't touch the map's invariants).
// Concurrent Create from parallel tool dispatch is safe — each call generates
// a fresh ID + path so they don't collide on filesystem state.
type Manager struct {
	mu     sync.Mutex
	root   string              // abs project working tree path
	runGit GitRunner           // injectable for tests
	active map[string]Worktree // ID → Worktree

	// homeProjectDir caches the resolved ~/.seek/projects/<pid>/
	// directory so we don't re-resolve paths on every Create. Set
	// once at construction; immutable thereafter.
	homeProjectDir string
}

// Root returns the project working tree path this Manager was constructed with
// — the MAIN tree worktrees are branched from.
func (m *Manager) Root() string {
	if m == nil {
		return ""
	}
	return m.root
}

// projectRoot must be the absolute path to the user's project working tree
// (the git repo root); ENOENT or non-git inputs are NOT detected here — the
// failure surfaces when Create runs git from that cwd. Failing late lets
// callers construct a Manager even in non-git directories so the tool
// registration path doesn't need to branch.
func NewManager(projectRoot string) (*Manager, error) {
	return NewManagerWithRunner(projectRoot, runGitReal)
}

// Test seam; production code must use NewManager.
func NewManagerWithRunner(projectRoot string, run GitRunner) (*Manager, error) {
	if run == nil {
		return nil, fmt.Errorf("worktree: NewManagerWithRunner: nil GitRunner")
	}
	abs, err := filepath.Abs(projectRoot)
	if err != nil {
		return nil, fmt.Errorf("worktree: resolve project root: %w", err)
	}
	dir, err := paths.ProjectDir(abs)
	if err != nil {
		return nil, fmt.Errorf("worktree: resolve project dir: %w", err)
	}
	return &Manager{
		root:           abs,
		runGit:         run,
		active:         make(map[string]Worktree),
		homeProjectDir: dir,
	}, nil
}

func newID(now time.Time) string {
	var rnd [3]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return fmt.Sprintf("%s-%06x",
			now.Format("20060102-150405"),
			now.Nanosecond()/1000)
	}
	return fmt.Sprintf("%s-%s",
		now.Format("20060102-150405"),
		hex.EncodeToString(rnd[:]))
}

// Create makes a new worktree branched off `base` (default HEAD). `branch` is
// the branch name; empty string → auto-generate "seek/wt/<id>" under the seek/
// prefix so it stays out of the user's default branch listings.
//
// Failure paths NEVER leave a half-created worktree in m.active.
func (m *Manager) Create(ctx context.Context, branch, base string) (Worktree, error) {
	if m == nil {
		return Worktree{}, errors.New("worktree: nil Manager")
	}
	now := time.Now().UTC()
	id := newID(now)
	worktreePath := filepath.Join(m.homeProjectDir, "worktrees", id)

	if base == "" {
		base = "HEAD"
	}
	baseSha, errOut, err := m.runGit(ctx, m.root, "rev-parse", base)
	if err != nil {
		return Worktree{}, fmt.Errorf("worktree: resolve base %q: %v: %s", base, err, strings.TrimSpace(errOut))
	}
	baseSha = strings.TrimSpace(baseSha)

	if branch == "" {
		branch = "seek/wt/" + id
	}

	// Ensure parent dir exists. `git worktree add` creates the
	// leaf, but it expects the parents to be there.
	if err := os.MkdirAll(filepath.Dir(worktreePath), 0o755); err != nil {
		return Worktree{}, fmt.Errorf("worktree: mkdir parent: %w", err)
	}

	_, addErr, err := m.runGit(ctx, m.root,
		"worktree", "add", "-b", branch, worktreePath, baseSha)
	if err != nil {
		return Worktree{}, fmt.Errorf("worktree: git worktree add: %v: %s", err, strings.TrimSpace(addErr))
	}

	// Pin via refs/seek/worktrees/<id> — same namespace
	// convention as v3 checkpoint, kept out of the default refspec
	// so push doesn't surface it. Failure here is non-fatal: the
	// worktree is usable without the pin; we just log + degrade.
	ref := "refs/seek/worktrees/" + id
	if _, refErr, rerr := m.runGit(ctx, m.root, "update-ref", ref, baseSha); rerr != nil {
		// Best-effort; surface as part of the path's stderr but
		// don't undo the worktree creation. The caller can still
		// use the worktree; user can clean up the ref manually.
		_ = refErr
	}

	wt := Worktree{
		ID:     id,
		Path:   worktreePath,
		Branch: branch,
		Base:   baseSha,
	}
	m.mu.Lock()
	m.active[id] = wt
	m.mu.Unlock()
	return wt, nil
}

// 0 means clean (no `git status --porcelain` output).
func (m *Manager) Status(ctx context.Context, path string) (int, error) {
	if m == nil {
		return 0, errors.New("worktree: nil Manager")
	}
	out, errOut, err := m.runGit(ctx, path, "status", "--porcelain")
	if err != nil {
		return 0, fmt.Errorf("worktree: git status: %v: %s", err, strings.TrimSpace(errOut))
	}
	out = strings.TrimRight(out, "\n")
	if out == "" {
		return 0, nil
	}
	return strings.Count(out, "\n") + 1, nil
}

// Three result shapes per PRD §3.8:
//
//   - "discarded" (ifDirty=discard): dirty contents stashed to
//     refs/seek/discarded/<ts> (NOT in default refspec; GC'd by
//     PruneDiscarded), then hard-reset + git worktree remove.
//
// Cleanup ALWAYS removes the worktree from m.active before returning
// successfully, even on the "kept" path — keeping it in active would mean a
// re-cleanup attempt could hit a stale path.
func (m *Manager) Cleanup(ctx context.Context, path string, ifDirty string) (CleanupResult, error) {
	if m == nil {
		return CleanupResult{}, errors.New("worktree: nil Manager")
	}
	if ifDirty == "" {
		ifDirty = "keep"
	}
	if ifDirty != "keep" && ifDirty != "discard" {
		return CleanupResult{}, fmt.Errorf("worktree: ifDirty must be keep|discard, got %q", ifDirty)
	}

	// Look up the worktree by path. We track active worktrees by
	// ID, but tools call us with Path — scan the map.
	m.mu.Lock()
	var found Worktree
	var foundID string
	for id, w := range m.active {
		if w.Path == path {
			found, foundID = w, id
			break
		}
	}
	m.mu.Unlock()
	// Not finding the worktree in active is NOT fatal — it might
	// be one the user created manually or restored from a prior
	// seek run that crashed mid-cleanup. Proceed with best-effort
	// cleanup using just the path.
	if foundID == "" {
		found = Worktree{Path: path}
	}

	changes, err := m.Status(ctx, path)
	if err != nil {
		return CleanupResult{}, err
	}

	if changes == 0 {
		if err := m.removeWorktree(ctx, found); err != nil {
			return CleanupResult{}, err
		}
		m.unregister(foundID)
		return CleanupResult{Status: "cleaned", Path: path, Branch: found.Branch}, nil
	}

	if ifDirty == "keep" {
		m.unregister(foundID)
		return CleanupResult{
			Status:  "kept",
			Changes: changes,
			Path:    path,
			Branch:  found.Branch,
		}, nil
	}

	// discard path: stash to refs/seek/discarded/<ts> first
	// (rescue net per PRD §3.8 48h GC), then hard-reset + remove.
	stashRef, err := m.stashForDiscard(ctx, path)
	if err != nil {
		// Refuse to discard if we can't make a rescue copy first
		// — surfacing the error gives the user a chance to
		// recover before nuking their work.
		return CleanupResult{}, fmt.Errorf("worktree: rescue stash failed: %w", err)
	}
	if _, resetErr, err := m.runGit(ctx, path, "reset", "--hard"); err != nil {
		return CleanupResult{}, fmt.Errorf("worktree: git reset --hard: %v: %s", err, strings.TrimSpace(resetErr))
	}
	// Also clean untracked files so the subsequent worktree
	// remove sees a pristine tree.
	if _, cleanErr, err := m.runGit(ctx, path, "clean", "-fd"); err != nil {
		return CleanupResult{}, fmt.Errorf("worktree: git clean: %v: %s", err, strings.TrimSpace(cleanErr))
	}
	if err := m.removeWorktree(ctx, found); err != nil {
		return CleanupResult{}, err
	}
	m.unregister(foundID)
	return CleanupResult{
		Status:   "discarded",
		Changes:  changes,
		Path:     path,
		Branch:   found.Branch,
		StashRef: stashRef,
	}, nil
}

// stashForDiscard creates a tree-snapshot commit of the dirty worktree and
// pins it under refs/seek/discarded/<ts>. Uses `git stash create` (no
// stash-list mutation, no working-tree change) — same primitive v3 checkpoint
// uses.
func (m *Manager) stashForDiscard(ctx context.Context, path string) (string, error) {
	out, errOut, err := m.runGit(ctx, path, "stash", "create",
		"seek discarded worktree "+time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return "", fmt.Errorf("git stash create: %v: %s", err, strings.TrimSpace(errOut))
	}
	sha := strings.TrimSpace(out)
	if sha == "" {
		// Clean tree — but Status said dirty? Race or stale
		// state; nothing to stash, no rescue ref needed.
		return "", nil
	}
	ref := "refs/seek/discarded/" + time.Now().UTC().Format("20060102-150405")
	if _, refErr, rerr := m.runGit(ctx, m.root, "update-ref", ref, sha); rerr != nil {
		return "", fmt.Errorf("update-ref %s: %v: %s", ref, rerr, strings.TrimSpace(refErr))
	}
	return ref, nil
}

// removeWorktree calls `git worktree remove --force` then deletes
// the seek-owned ref. --force is used because the worktree might
// still contain build artefacts the user hasn't tracked; for
// seek-owned worktrees we always want to nuke. The user manually
// keeps things by passing if_dirty=keep BEFORE we reach this
// point.
func (m *Manager) removeWorktree(ctx context.Context, wt Worktree) error {
	_, rmErr, err := m.runGit(ctx, m.root, "worktree", "remove", "--force", wt.Path)
	if err != nil {
		return fmt.Errorf("worktree: git worktree remove: %v: %s", err, strings.TrimSpace(rmErr))
	}
	if wt.ID != "" {
		ref := "refs/seek/worktrees/" + wt.ID
		// Best-effort: log + continue. Leftover ref doesn't break
		// anything; git gc eventually reaps it.
		_, _, _ = m.runGit(ctx, m.root, "update-ref", "-d", ref)
	}
	return nil
}

// unregister removes the worktree from the active map. Safe to
// call with an empty id (no-op).
func (m *Manager) unregister(id string) {
	if id == "" {
		return
	}
	m.mu.Lock()
	delete(m.active, id)
	m.mu.Unlock()
}

// List returns a snapshot of currently-active worktrees. Order is insertion
// order is NOT guaranteed — callers that care sort by Path / ID themselves.
//
// "Active" means "created by THIS seek process and not yet cleaned up".
func (m *Manager) List() []Worktree {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Worktree, 0, len(m.active))
	for _, w := range m.active {
		out = append(out, w)
	}
	return out
}

// ListFromDisk enumerates every seek-managed worktree currently registered
// with git, regardless of which seek process created it.
//
// Returns an empty slice (not nil) on no matches, so callers can `for range`
// without a nil check.
func (m *Manager) ListFromDisk(ctx context.Context) ([]Worktree, error) {
	if m == nil {
		return nil, errors.New("worktree: nil Manager")
	}
	out, errOut, err := m.runGit(ctx, m.root, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, fmt.Errorf("worktree: git worktree list: %v: %s", err, strings.TrimSpace(errOut))
	}
	seekRoot := filepath.Join(m.homeProjectDir, "worktrees") + string(filepath.Separator)
	var found []Worktree
	// Porcelain format: blocks separated by blank lines; each
	// block has "worktree <path>" / "HEAD <sha>" / "branch <ref>"
	// (or "detached") lines.
	var cur Worktree
	flush := func() {
		if cur.Path == "" {
			return
		}
		if after, ok := strings.CutPrefix(cur.Path, seekRoot); ok {
			rel := after
			cur.ID = strings.SplitN(rel, string(filepath.Separator), 2)[0]
			found = append(found, cur)
		}
		cur = Worktree{}
	}
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(line, "worktree "):
			// Git for Windows porcelain may emit forward slashes while
			// seekRoot uses filepath.Separator — normalize before prefix
			// match so /worktrees panel isn't empty on Windows.
			p := strings.TrimPrefix(line, "worktree ")
			cur.Path = filepath.Clean(strings.ReplaceAll(p, "/", string(filepath.Separator)))
		case strings.HasPrefix(line, "HEAD "):
			cur.Base = strings.TrimPrefix(line, "HEAD ")
		case strings.HasPrefix(line, "branch "):
			// "branch refs/heads/<name>" → strip the refs/heads/
			// prefix so output matches what Create returned.
			b := strings.TrimPrefix(line, "branch ")
			cur.Branch = strings.TrimPrefix(b, "refs/heads/")
		}
	}
	flush() // last block (porcelain may or may not end with blank line)
	if found == nil {
		return []Worktree{}, nil
	}
	return found, nil
}

// MapToProject rewrites an absolute path under a registered worktree to the
// project-root-equivalent path.
//
// Returns the input unchanged when path doesn't fall under any active
// worktree. Lookup is by path-prefix match — if you have two nested worktrees
// (shouldn't happen, but defensive) the longest prefix wins.
func (m *Manager) MapToProject(path string) string {
	if m == nil || path == "" {
		return path
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var bestPrefix string
	for _, w := range m.active {
		if isPrefix(path, w.Path) && len(w.Path) > len(bestPrefix) {
			bestPrefix = w.Path
		}
	}
	if bestPrefix == "" {
		return path
	}
	rel, err := filepath.Rel(bestPrefix, path)
	if err != nil {
		return path
	}
	return filepath.Join(m.root, rel)
}

// isPrefix reports whether path falls under root (including the
// case path == root). Filesystem-aware via filepath.Clean so
// trailing slashes / "." segments don't trip up the comparison.
func isPrefix(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel))
}

// InRepo reports whether the project root sits inside a git working tree and
// git itself runs.
func (m *Manager) InRepo(ctx context.Context) bool {
	if m == nil {
		return false
	}
	out, _, err := m.runGit(ctx, m.root, "rev-parse", "--is-inside-work-tree")
	return err == nil && strings.TrimSpace(out) == "true"
}

// PruneDiscarded removes refs/seek/discarded/<ts> refs older than olderThan.
func (m *Manager) PruneDiscarded(ctx context.Context, olderThan time.Duration) (int, error) {
	if m == nil {
		return 0, errors.New("worktree: nil Manager")
	}
	// The timestamp is parsed from the ref NAME (UTC YYYYMMDD-HHMMSS):
	// update-ref records no usable time.
	out, errOut, err := m.runGit(ctx, m.root, "for-each-ref", "--format=%(refname)", "refs/seek/discarded/")
	if err != nil {
		return 0, fmt.Errorf("worktree: for-each-ref discarded: %v: %s", err, strings.TrimSpace(errOut))
	}
	cutoff := time.Now().UTC().Add(-olderThan)
	pruned := 0
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		ts, ok := parseDiscardedRefTS(line)
		if !ok {
			// Unknown shape — skip rather than nuke something we
			// don't understand.
			continue
		}
		if ts.After(cutoff) {
			continue
		}
		if _, refErr, err := m.runGit(ctx, m.root, "update-ref", "-d", line); err != nil {
			// Best-effort: skip the one that failed, log via
			// stderr-bound caller, continue.
			_ = refErr
			continue
		}
		pruned++
	}
	return pruned, nil
}

// Returns ok=false for any ref that doesn't match the expected shape
// (defensive: future schema changes or manual ref pollution shouldn't crash
// GC).
func parseDiscardedRefTS(ref string) (time.Time, bool) {
	const prefix = "refs/seek/discarded/"
	if !strings.HasPrefix(ref, prefix) {
		return time.Time{}, false
	}
	suffix := strings.TrimPrefix(ref, prefix)
	ts, err := time.Parse("20060102-150405", suffix)
	if err != nil {
		return time.Time{}, false
	}
	return ts.UTC(), true
}

const DefaultOrphanAge = 7 * 24 * time.Hour

// PruneOrphans enumerates refs/seek/worktrees/ (seek's own registry — the ID
// embeds the creation timestamp) and collects entries that pass ALL guards:
//
//  1. Age: ref older than olderThan (timestamp parsed from the
//     ref name, mirroring parseDiscardedRefTS; malformed names
//     are skipped, never guessed at).
//  2. Not active: the ID is absent from this Manager's active
//     map. Cross-process liveness is NOT checked — a worktree
//     owned by a parallel seek process is protected by age alone
//     (the 7d default dwarfs any sane session).
//  3. No unmerged commits: `git merge-base --is-ancestor <ref>
//     HEAD` must succeed — every commit the orphan's branch made
//     is already reachable from the current checkout, so deleting
//     the ref/branch loses nothing (the 2026-11-14 six were all
//     in main's ancestry). A non-ancestor ref is skipped+logged
//     for manual review; when HEAD isn't main this guard fails
//     safe (skips).
//  4. Clean directory: `git worktree remove` WITHOUT --force —
//     git itself refuses dirty/locked trees, which is exactly the
//     conservative answer for unattended GC. A removal failure
//     with the directory still on disk skips the whole entry; a
//     failure with the directory already gone (stale metadata,
//     e.g. after manual cleanup) proceeds to the ref deletion.
func (m *Manager) PruneOrphans(ctx context.Context, olderThan time.Duration, logf func(format string, args ...any)) (int, error) {
	if m == nil {
		return 0, errors.New("worktree: nil Manager")
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	out, errOut, err := m.runGit(ctx, m.root, "for-each-ref", "--format=%(refname)", "refs/seek/worktrees/")
	if err != nil {
		return 0, fmt.Errorf("worktree: for-each-ref worktrees: %v: %s", err, strings.TrimSpace(errOut))
	}
	cutoff := time.Now().UTC().Add(-olderThan)
	pruned := 0
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		id, ts, ok := parseWorktreeRefID(line)
		if !ok {
			logf("worktree gc: skip %s: unparseable ID (not seek's shape)", line)
			continue
		}
		if ts.After(cutoff) {
			continue // young — not this pass's business, no log spam
		}
		if m.isActive(id) {
			continue // this process owns it; age is a false positive
		}
		// Guard: only collect refs whose commits are all reachable
		// from HEAD. Exit 1 (not an ancestor) and real git errors
		// both land in err — treat both as "can't prove safe".
		if _, _, aerr := m.runGit(ctx, m.root, "merge-base", "--is-ancestor", line, "HEAD"); aerr != nil {
			logf("worktree gc: skip %s: unmerged commits (not an ancestor of HEAD) — manual review", line)
			continue
		}
		// Directory first: plain remove lets git refuse dirty or
		// locked trees. Only --force-free removal proceeds.
		path := filepath.Join(m.homeProjectDir, "worktrees", id)
		if _, _, rerr := m.runGit(ctx, m.root, "worktree", "remove", path); rerr != nil {
			if _, serr := os.Stat(path); serr == nil {
				logf("worktree gc: skip %s: worktree remove refused (dirty or locked?) — manual review", line)
				continue
			}
			// Directory already gone — stale metadata only; fall
			// through to branch + ref deletion.
		}
		branch := "seek/wt/" + id
		if sha, _, verr := m.runGit(ctx, m.root, "rev-parse", "--verify", "-q", "refs/heads/"+branch); verr == nil && strings.TrimSpace(sha) != "" {
			if _, derrOut, derr := m.runGit(ctx, m.root, "branch", "-D", branch); derr != nil {
				logf("worktree gc: branch -D %s failed: %s", branch, strings.TrimSpace(derrOut))
			}
		}
		if _, refErr, uerr := m.runGit(ctx, m.root, "update-ref", "-d", line); uerr != nil {
			logf("worktree gc: delete %s failed: %s", line, strings.TrimSpace(refErr))
			continue
		}
		pruned++
	}
	return pruned, nil
}

// ID shape is newID's: YYYYMMDD-HHMMSS-<6 hex>; ok=false for anything else
// (custom or polluted refs are never aged by guesswork).
func parseWorktreeRefID(ref string) (id string, ts time.Time, ok bool) {
	const prefix = "refs/seek/worktrees/"
	if !strings.HasPrefix(ref, prefix) {
		return "", time.Time{}, false
	}
	id = strings.TrimPrefix(ref, prefix)
	parts := strings.SplitN(id, "-", 3)
	if len(parts) != 3 || parts[2] == "" {
		return "", time.Time{}, false
	}
	t, err := time.Parse("20060102-150405", parts[0]+"-"+parts[1])
	if err != nil {
		return "", time.Time{}, false
	}
	return id, t.UTC(), true
}

// isActive reports whether id is registered in this Manager's
// active map (created by this seek process and not yet cleaned
// up). Lock-scoped read; empty id never matches.
func (m *Manager) isActive(id string) bool {
	if id == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.active[id]
	return ok
}
