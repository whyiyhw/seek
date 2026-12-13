package worktree

import (
	"context"
	"errors"
	"os/exec"
	"testing"
)

// InRepo gates startup GC: only a clean "true" from git counts.
func TestInRepo_FakeRunner(t *testing.T) {
	cases := []struct {
		name string
		out  string
		err  error
		want bool
	}{
		{"inside work tree", "true\n", nil, true},
		{"not a repository", "", errors.New("exit status 128"), false},
		{"git missing from PATH", "", exec.ErrNotFound, false},
		{"bare repo / .git dir", "false\n", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fg := (&fakeGit{}).push(c.out, "", c.err)
			mgr := newTestManager(t, fg)
			if got := mgr.InRepo(context.Background()); got != c.want {
				t.Errorf("InRepo = %v, want %v", got, c.want)
			}
			if args := fg.argsAt(t, 0); len(args) != 2 || args[0] != "rev-parse" || args[1] != "--is-inside-work-tree" {
				t.Errorf("probe args = %v", args)
			}
		})
	}
	var nilMgr *Manager
	if nilMgr.InRepo(context.Background()) {
		t.Error("nil Manager must report false")
	}
}

// The real binary, both shapes: a plain temp dir is not a repo, a
// freshly initialised one is.
func TestInRepo_RealGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	withTestHome(t)
	plain := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", plain)
	m, err := NewManager(plain)
	if err != nil {
		t.Fatal(err)
	}
	if m.InRepo(context.Background()) {
		t.Errorf("%s reported as a git work tree", plain)
	}

	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	m, err = NewManager(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !m.InRepo(context.Background()) {
		t.Errorf("%s (git init) not reported as a git work tree", repo)
	}
}
