// Git-backed checkpoint layer. The jsonl line schema is a contract: add new
// fields at the end, never reorder.

package checkpoint

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/whyiyhw/seek/internal/atomicfile"
	"github.com/whyiyhw/seek/internal/childenv"
	"github.com/whyiyhw/seek/internal/permission"
)

// gitRunner lets tests substitute a fake git.
type gitRunner func(ctx context.Context, cwd string, args ...string) (stdout, stderr string, err error)

func runGitReal(ctx context.Context, cwd string, args ...string) (string, string, error) {
	cmd := childenv.Git(ctx, cwd, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// GitCheckpoint is one line of checkpoints.jsonl and the JSON of `seek
// checkpoint list --json`. Wire format: add fields at the end with omitempty.
type GitCheckpoint struct {
	Turn       int       `json:"turn"`
	TS         time.Time `json:"ts"`
	Ref        string    `json:"ref"`
	Commit     string    `json:"commit"`
	HeadBefore string    `json:"head_before"`
	Branch     string    `json:"branch"`
	Label      string    `json:"label"`
	SessionID  string    `json:"session_id,omitempty"`
}

// MaybeCreateGit is called by permission.Check and writes at most one
// checkpoint per turn. Errors are only logged: returning one would reach the
// model as a permission denial.
func (m *Manager) MaybeCreateGit(ctx context.Context, action permission.Action) {
	if m == nil || m.sessionID == "" || m.projectAbs == "" {
		return
	}
	if !isDestructive(action) {
		return
	}

	m.mu.Lock()
	if !m.turnArmed {
		m.mu.Unlock()
		return
	}
	// Checked under the same lock so concurrent destructive actions produce
	// only one checkpoint.
	if !m.gitChecked {
		m.gitAvailable = m.detectGitLocked(ctx)
		m.gitChecked = true
	}
	if !m.gitAvailable {
		if !m.gitHintLogged {
			m.gitHintLogged = true
			m.mu.Unlock()
			m.sinkPlain.Warn("git checkpoint disabled (not a git repo or git binary unavailable); file checkpoint still active")
			return
		}
		m.mu.Unlock()
		return
	}
	turn := m.turnIdx + 1
	m.turnArmed = false
	m.turnIdx = turn
	m.mu.Unlock()

	label := labelForAction(action)
	if err := m.writeGitCheckpoint(ctx, turn, label); err != nil {
		// Roll back turn bump so retrying next turn doesn't skip a
		// number; restore the armed flag so a subsequent destructive
		// action in the SAME turn gets another shot. Best-effort.
		m.mu.Lock()
		m.turnIdx--
		m.turnArmed = true
		m.mu.Unlock()
		m.sinkPlain.Warn(fmt.Sprintf("checkpoint git: %v", err))
		return
	}
	m.emit(CheckpointEvent{Kind: "git", Turn: turn, Label: label})
}

// detectGitLocked reports whether cwd is in a git work tree; any error
// disables git checkpoints.
func (m *Manager) detectGitLocked(ctx context.Context) bool {
	run := m.runGit
	if run == nil {
		run = runGitReal
	}
	stdout, _, err := run(ctx, m.cwd, "rev-parse", "--is-inside-work-tree")
	if err != nil {
		return false
	}
	return strings.TrimSpace(stdout) == "true"
}

// writeGitCheckpoint creates the stash commit, writes the ref, and
// appends one line to checkpoints.jsonl.
func (m *Manager) writeGitCheckpoint(ctx context.Context, turn int, label string) error {
	run := m.runGit
	if run == nil {
		run = runGitReal
	}

	headBefore, _, herr := run(ctx, m.cwd, "rev-parse", "HEAD")
	if herr != nil {
		headBefore = ""
	}
	headBefore = strings.TrimSpace(headBefore)

	branchOut, _, berr := run(ctx, m.cwd, "symbolic-ref", "--quiet", "--short", "HEAD")
	branch := ""
	if berr == nil {
		branch = strings.TrimSpace(branchOut)
	}

	// `stash create` leaves the stash list untouched. No --include-untracked,
	// deliberately: it respects .gitignore and can take 10+ seconds and fail
	// silently on large repos.
	stashOut, stashErr, err := run(ctx, m.cwd, "stash", "create", fmt.Sprintf("seek checkpoint turn %d: %s", turn, label))
	if err != nil {
		return fmt.Errorf("git stash create: %w: %s", err, strings.TrimSpace(stashErr))
	}
	sha := strings.TrimSpace(stashOut)
	if sha == "" {
		// Clean working tree → `stash create` prints nothing and
		// exits 0. There's nothing to snapshot; skip silently.
		return nil
	}

	ref := fmt.Sprintf("refs/seek/checkpoints/%s/%d", m.sessionID, turn)
	if _, errOut, err := run(ctx, m.cwd, "update-ref", ref, sha); err != nil {
		return fmt.Errorf("git update-ref %s: %w: %s", ref, err, strings.TrimSpace(errOut))
	}

	entry := GitCheckpoint{
		Turn:       turn,
		TS:         time.Now().UTC(),
		Ref:        ref,
		Commit:     sha,
		HeadBefore: headBefore,
		Branch:     branch,
		Label:      label,
		SessionID:  m.sessionID,
	}
	if err := m.appendGitIndex(entry); err != nil {
		return fmt.Errorf("append index: %w", err)
	}
	return nil
}

// appendGitIndex appends one JSON line to checkpoints.jsonl, never a partial
// one.
func (m *Manager) appendGitIndex(entry GitCheckpoint) error {
	path, err := m.gitIndexPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if _, err := f.Write(b); err != nil {
		return err
	}
	return nil
}

// ListGitCheckpoints returns entries in turn order; a missing file is empty
// and malformed lines are skipped with a warning.
func (m *Manager) ListGitCheckpoints() ([]GitCheckpoint, error) {
	if m == nil {
		return nil, nil
	}
	path, err := m.gitIndexPath()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	dec := json.NewDecoder(f)
	var out []GitCheckpoint
	for {
		var entry GitCheckpoint
		if err := dec.Decode(&entry); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			m.sinkPlain.Warn(fmt.Sprintf("checkpoint index: skip malformed line: %v", err))
			continue
		}
		out = append(out, entry)
	}
	return out, nil
}

// RestoreOptions modulates RestoreGit behaviour.
type RestoreOptions struct {
	// Turn selects which checkpoint to restore. Zero means "the
	// latest" (the highest-numbered turn in the index).
	Turn int
	// DryRun lists the files that would be touched without
	// modifying the working tree.
	DryRun bool
	// Force skips the "working tree dirty" guard. Without it, a
	// modified-since-last-checkpoint working tree blocks restore.
	Force bool
}

// RestoreResult is returned by RestoreGit. AffectedFiles is the list
// of files the restore would (or did) change.
type RestoreResult struct {
	Checkpoint    GitCheckpoint
	AffectedFiles []string
	DryRun        bool
}

// RestoreGit resets the working tree and index to a checkpoint without moving
// HEAD; a dirty tree needs --force.
func (m *Manager) RestoreGit(ctx context.Context, opts RestoreOptions) (RestoreResult, error) {
	if m == nil {
		return RestoreResult{}, fmt.Errorf("checkpoint: manager nil")
	}
	list, err := m.ListGitCheckpoints()
	if err != nil {
		return RestoreResult{}, err
	}
	if len(list) == 0 {
		return RestoreResult{}, fmt.Errorf("no git checkpoints for this session")
	}
	turn := opts.Turn
	if turn == 0 {
		turn = list[len(list)-1].Turn
	}
	var target *GitCheckpoint
	for i := range list {
		if list[i].Turn == turn {
			target = &list[i]
			break
		}
	}
	if target == nil {
		return RestoreResult{}, fmt.Errorf("git checkpoint turn %d not found", turn)
	}

	run := m.runGit
	if run == nil {
		run = runGitReal
	}

	// Affected file list: what changes between the working tree
	// HEAD (effectively the current state) and the snapshot commit.
	affected := diffFiles(ctx, run, m.cwd, target.Commit)

	if !opts.Force {
		dirtyOut, _, _ := run(ctx, m.cwd, "status", "--porcelain")
		if strings.TrimSpace(dirtyOut) != "" {
			return RestoreResult{}, fmt.Errorf("working tree has unsaved changes — re-run with --force to overwrite\n%s",
				strings.TrimRight(dirtyOut, "\n"))
		}
	}

	if opts.DryRun {
		return RestoreResult{Checkpoint: *target, AffectedFiles: affected, DryRun: true}, nil
	}

	// read-tree --reset -u <commit> rewrites the working tree +
	// index to match the snapshot. HEAD is untouched. This is the
	// "soft restore" PRD §3.1 describes.
	if _, errOut, err := run(ctx, m.cwd, "read-tree", "--reset", "-u", target.Commit); err != nil {
		return RestoreResult{}, fmt.Errorf("git read-tree: %w: %s", err, strings.TrimSpace(errOut))
	}
	return RestoreResult{Checkpoint: *target, AffectedFiles: affected, DryRun: false}, nil
}

// diffFiles returns the (best-effort) set of files that differ
// between HEAD and the target commit. Used to render "what would
// change" in --dry-run output. Failure → nil; restore still works.
func diffFiles(ctx context.Context, run gitRunner, cwd, commit string) []string {
	out, _, err := run(ctx, cwd, "diff", "--name-only", commit)
	if err != nil {
		return nil
	}
	var files []string
	for ln := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		ln = strings.TrimSpace(ln)
		if ln != "" {
			files = append(files, ln)
		}
	}
	return files
}

// PruneGit deletes checkpoint refs older than before; a zero time deletes
// nothing.
func (m *Manager) PruneGit(ctx context.Context, before time.Time) (int, error) {
	if m == nil || before.IsZero() {
		return 0, nil
	}
	list, err := m.ListGitCheckpoints()
	if err != nil {
		return 0, err
	}
	run := m.runGit
	if run == nil {
		run = runGitReal
	}

	var kept []GitCheckpoint
	deleted := 0
	for _, e := range list {
		if e.TS.Before(before) {
			if _, errOut, err := run(ctx, m.cwd, "update-ref", "-d", e.Ref); err != nil {
				m.sinkPlain.Warn(fmt.Sprintf("checkpoint prune: %s: %v: %s", e.Ref, err, strings.TrimSpace(errOut)))
				kept = append(kept, e)
				continue
			}
			deleted++
			continue
		}
		kept = append(kept, e)
	}
	if deleted == 0 {
		return 0, nil
	}
	if err := m.rewriteGitIndex(kept); err != nil {
		return deleted, err
	}
	return deleted, nil
}

func (m *Manager) rewriteGitIndex(entries []GitCheckpoint) error {
	path, err := m.gitIndexPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return atomicfile.WriteFunc(path, 0o600, func(w io.Writer) error {
		enc := json.NewEncoder(w)
		for _, e := range entries {
			if err := enc.Encode(e); err != nil {
				return err
			}
		}
		return nil
	})
}

// isDestructive reports whether the action is one that should
// trigger a git checkpoint. Read / git / read-only bash are
// out of scope; write / edit / mutating bash are in.
func isDestructive(a permission.Action) bool {
	switch a.Kind {
	case permission.KindWrite, permission.KindEdit:
		return true
	case permission.KindBash:
		return !a.ReadOnly
	}
	return false
}

// labelForAction produces the human-readable label stored on the
// checkpoint. ≤ 60 chars per PRD §3.1; used in UI only.
func labelForAction(a permission.Action) string {
	switch a.Kind {
	case permission.KindWrite:
		return shortLabel("write: " + a.Path)
	case permission.KindEdit:
		return shortLabel("edit: " + a.Path)
	case permission.KindBash:
		return shortLabel("bash: " + a.Command)
	}
	return string(a.Kind)
}

func shortLabel(s string) string {
	const max = 60
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max-1] + "…"
}
