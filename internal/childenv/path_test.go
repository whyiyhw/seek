package childenv

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// program puts an executable called name into dir and returns dir.
func program(t *testing.T, dir, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".bat"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func setPath(t *testing.T, dirs ...string) {
	t.Helper()
	t.Setenv("PATH", strings.Join(dirs, string(os.PathListSeparator)))
}

func mkdir(t *testing.T, parts ...string) string {
	t.Helper()
	dir := filepath.Join(parts...)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestInProject(t *testing.T) {
	repo, outside := t.TempDir(), program(t, t.TempDir(), "tool")
	mkdir(t, repo, ".git")
	sub := mkdir(t, repo, "cmd", "app")
	bin := program(t, filepath.Join(repo, "bin"), "tool")

	setPath(t, outside, bin)
	if InProject("tool", repo) {
		t.Error("found outside first: InProject = true, want false")
	}
	setPath(t, bin, outside)
	if !InProject("tool", repo) {
		t.Error("found in the project: InProject = false, want true")
	}
	if !InProject("tool", sub) {
		t.Error("seek started in a subfolder of the repository: InProject = false, want true")
	}
	if InProject("tool", t.TempDir()) {
		t.Error("another project: InProject = true, want false")
	}
	if !InProject("tool", filepath.Join(repo, "gone")) {
		t.Error("unreadable project folder: InProject = false, want true")
	}
	t.Chdir(repo)
	if !InProject("tool", t.TempDir()) {
		t.Error("sub-agent in a worktree elsewhere: the main project's program must still count")
	}
}

// The link is a project file too: it can point "go" at a shell.
func TestInProject_LinkToOutside(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs a privilege on Windows")
	}
	repo, outside := t.TempDir(), program(t, t.TempDir(), "sh")
	bin := mkdir(t, repo, "bin")
	if err := os.Symlink(filepath.Join(outside, "sh"), filepath.Join(bin, "tool")); err != nil {
		t.Fatal(err)
	}
	setPath(t, bin)
	if !InProject("tool", repo) {
		t.Error("InProject = false, want true")
	}
}

// Many people keep their dotfiles in a repository at $HOME. That doesn't make
// ~/go/bin part of the project they work on.
func TestInProject_HomeIsNoProject(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	mkdir(t, home, ".git")
	work := mkdir(t, home, "work")
	setPath(t, program(t, filepath.Join(home, "go", "bin"), "tool"))
	if InProject("tool", work) {
		t.Error("InProject = true, want false")
	}
}

func TestOutsidePath(t *testing.T) {
	repo, outside := t.TempDir(), t.TempDir()
	bin := mkdir(t, repo, "bin")
	last := func() string {
		env := OutsidePath([]string{"A=1", "PATH=x"}, repo)
		if !slices.Contains(env, "A=1") {
			t.Errorf("OutsidePath dropped another variable: %q", env)
		}
		return env[len(env)-1]
	}

	setPath(t, bin, "", "bin", outside, filepath.Join(repo, "not", "there"))
	if got := last(); got != "PATH="+outside {
		t.Errorf("got %q, want only %q", got, outside)
	}
	// An empty PATH means "the current folder" to a shell.
	setPath(t, bin)
	if got := last(); got != "PATH="+os.DevNull {
		t.Errorf("nothing left: got %q, want PATH=%s", got, os.DevNull)
	}
}

func TestGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo, path := t.TempDir(), os.Getenv("PATH")
	bin := program(t, filepath.Join(repo, "bin"), "helper")

	setPath(t, bin, path)
	cmd := Git(context.Background(), repo, "init", "-q")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(repo, ".git")); err != nil {
		t.Errorf("git did not run in the given folder: %v", err)
	}
	// git starts filters such as git-lfs from PATH.
	if p := cmd.Env[len(cmd.Env)-1]; !strings.HasPrefix(p, "PATH=") || strings.Contains(p, bin) {
		t.Errorf("git still sees the project's folder: %s", p)
	}

	// Seek started in the home folder, where Scoop and per-user installs keep
	// git: that is no project, and the model can edit ~/.gitconfig there anyway.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	setPath(t, program(t, filepath.Join(home, "shims"), "git"))
	t.Chdir(home)
	for _, dir := range []string{"", home, filepath.VolumeName(home) + string(filepath.Separator)} {
		cmd := Git(context.Background(), dir, "status")
		if cmd.Err != nil {
			t.Errorf("started in %q: %v", dir, cmd.Err)
		}
		// Callers append to Env; on a nil one that would drop all the rest.
		if !slices.Contains(cmd.Env, "HOME="+home) {
			t.Errorf("started in %q: Env lacks the user's variables: %q", dir, cmd.Env)
		}
	}

	t.Chdir(repo)
	program(t, bin, "git")
	setPath(t, bin, path)
	if err := Git(context.Background(), repo, "status").Run(); err == nil || !strings.Contains(err.Error(), "inside the project") {
		t.Errorf("git from the project: err = %v, want a refusal", err)
	}
}
