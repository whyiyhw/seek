package autopilot

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/whyiyhw/seek/internal/childenv"
	"github.com/whyiyhw/seek/internal/pricing"
	"github.com/whyiyhw/seek/internal/subagent"
	"github.com/whyiyhw/seek/internal/verifier"
	"github.com/whyiyhw/seek/internal/worktree"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// The worktree is kept: its local commit is the deliverable. The subagent's
// bash is guarded against remote mutations in cmd/seek, so an unattended run
// cannot push.
type managerFleet struct {
	mgr   *subagent.Manager
	wtMgr *worktree.Manager
	typ   subagent.Type
	model string
	// ver nil means no verification.
	ver *verifier.Verifier
}

// A nil wtMgr (non-git project) makes every task fail rather than run
// un-isolated.
func NewFleet(mgr *subagent.Manager, wtMgr *worktree.Manager, model string, ver *verifier.Verifier) Fleet {
	return &managerFleet{mgr: mgr, wtMgr: wtMgr, typ: subagent.TypeGeneralPurpose, model: model, ver: ver}
}

func (f *managerFleet) Run(ctx context.Context, t Task) Outcome {
	if f.mgr == nil {
		return Outcome{Task: t, Status: "failed", Summary: "autopilot: subagent manager unavailable"}
	}
	if f.wtMgr == nil {
		return Outcome{Task: t, Status: "failed", Summary: "autopilot requires a git working tree (run from inside a git repo)"}
	}
	wt, err := f.wtMgr.Create(ctx, "", "")
	if err != nil {
		return Outcome{Task: t, Status: "failed", Summary: "worktree create: " + err.Error()}
	}
	// Main-tree baseline for the scope check, to catch subagents that edited
	// outside their worktree.
	baseline := verifier.MainTreeSnapshot(ctx, f.wtMgr.Root())
	res := f.mgr.Spawn(ctx, subagent.SpawnArgs{
		Description:  t.Title,
		Prompt:       t.Prompt,
		Type:         f.typ,
		WorktreePath: wt.Path,
	})
	status := "failed"
	if res.Status == subagent.StatusCompleted {
		status = "done"
	}
	out := Outcome{Task: t, Status: status, Summary: res.Summary, Worktree: wt.Path}
	// Evidence fields (v8 柱 R R1): the token burn and its price come
	// straight off the Spawn Result — Manager zeroes Tokens on every
	// failure path, so a failed task honestly reports 0/0.
	out.Tokens = res.Tokens.Prompt + res.Tokens.Completion
	out.CostUSD = tokenCost(f.model, res.Tokens)
	// Commit successful work locally so there is a reviewable commit; a failed
	// task's edits stay uncommitted for inspection.
	if status == "done" {
		out.Commit = commitWorktree(ctx, wt.Path, t.Title)
		out.Files, out.Insertions, out.Deletions = commitDiffstat(ctx, wt.Path, out.Commit)
		// Verification is observational: a fail verdict does not change
		// Status.
		if f.ver != nil {
			out.Verdict = f.ver.Verify(ctx, verifier.Request{
				TaskTitle:     t.Title,
				Assertions:    t.DoneWhen,
				WorkDir:       wt.Path,
				Commit:        out.Commit,
				TestCmds:      detectTestCmds(wt.Path),
				ScopeRoot:     f.wtMgr.Root(),
				ScopeBaseline: baseline,
			})
		}
	}
	return out
}

// The verifier runs the repo's own test suite, never one the worker suggested.
func detectTestCmds(dir string) []string {
	if dir == "" {
		return nil
	}
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
		return []string{"go test ./..."}
	}
	return nil
}

func tokenCost(model string, t subagent.Tokens) float64 {
	if model == "" {
		return 0
	}
	// DeepSeek's prompt_tokens is hit + miss; clamp so the miss bucket is
	// never negative.
	miss := t.Prompt - t.CacheHit
	if miss < 0 {
		miss = 0
	}
	return pricing.Cost(model, pricing.CurrentTier(time.Now()), deepseek.Usage{
		PromptCacheHitTokens:  t.CacheHit,
		PromptCacheMissTokens: miss,
		CompletionTokens:      t.Completion,
	})
}

// commitDiffstat returns the file/insertion/deletion footprint of one
// local commit, read inside the worktree. Zero values when there is no
// commit or git errored — same best-effort posture as commitWorktree.
func commitDiffstat(ctx context.Context, dir, sha string) (files, insertions, deletions int) {
	if dir == "" || sha == "" {
		return 0, 0, 0
	}
	out, err := git(ctx, dir, "show", "--numstat", "--format=", sha)
	if err != nil {
		return 0, 0, 0
	}
	return parseNumstat(out)
}

// parseNumstat tallies `git show --numstat` output. Each line is
// "<ins>\t<del>\t<path>"; binary files render as "-\t-\t<path>" (a touched
// file, no line deltas) and renames as "<ins>\t<del>\t<old => new>" (one file,
// one line, counted once — verified against git 2.x output).
func parseNumstat(out string) (files, insertions, deletions int) {
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 3 {
			continue
		}
		files++
		insertions += numOrZero(parts[0])
		deletions += numOrZero(parts[1])
	}
	return files, insertions, deletions
}

// numOrZero parses a numstat count column; "-" (binary) and anything
// non-numeric count as 0.
func numOrZero(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// commitWorktree commits everything in dir and returns the short SHA, or "" if
// there was nothing to commit or git failed.
func commitWorktree(ctx context.Context, dir, msg string) string {
	if dir == "" {
		return ""
	}
	if _, err := git(ctx, dir, "add", "-A"); err != nil {
		return ""
	}
	// `diff --cached --quiet` exits 0 when nothing is staged → nothing to
	// commit; exit 1 means there are staged changes worth a commit.
	if _, err := git(ctx, dir, "diff", "--cached", "--quiet"); err == nil {
		return ""
	}
	if msg == "" {
		msg = "autopilot: task changes"
	}
	if _, err := git(ctx, dir, "commit", "-q", "-m", "autopilot: "+msg); err != nil {
		return ""
	}
	sha, err := git(ctx, dir, "rev-parse", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(sha)
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := childenv.Git(ctx, dir, args...)
	b, err := cmd.CombinedOutput()
	return string(b), err
}
