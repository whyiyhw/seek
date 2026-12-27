package git

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func call(t *testing.T, sub string, args ...string) (string, error) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"subcommand": sub, "args": args})
	if err != nil {
		t.Fatal(err)
	}
	return Tool{}.Execute(context.Background(), raw)
}

func gitOut(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// The tool runs unasked in every mode, plan mode included. Each call below ran
// a program, wrote a file, changed refs or printed a file from outside the
// project before args.go, or would have with the option spelled another way.
func TestExecute_RefusesWhatIsNotAProjectRead(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("outside-secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := initRepo(t)
	gitOut(t, "branch", "keep")
	gitOut(t, "tag", "v1")
	marker := filepath.Join(dir, "marker")
	program := "touch marker; false"

	cases := []struct {
		name, sub string
		args      []string
	}{
		{"program, full spelling", "ls-remote", []string{"--upload-pack=" + program, "."}},
		{"program, abbreviated", "ls-remote", []string{"--upload-pac=" + program, "."}},
		{"program, shortest", "ls-remote", []string{"--u=" + program, "."}},
		{"program, separate value", "ls-remote", []string{"--upload-pa", program, "."}},
		{"program, alias abbreviated", "ls-remote", []string{"--exe=" + program, "."}},
		{"program, after the remote", "ls-remote", []string{"origin", "--upload-pac=" + program}},
		{"program, as remote helper", "ls-remote", []string{"ext::sh -c touch% marker"}},
		{"program, as unknown scheme", "ls-remote", []string{"ext://x"}},
		{"file URL", "ls-remote", []string{"file://" + outside}},
		{"remote outside the project", "ls-remote", []string{outside}},
		{"remote in the home folder", "ls-remote", []string{"~/x"}},
		{"man page viewer", "log", []string{"--help"}},

		{"file write, abbreviated", "log", []string{"--outpu=marker"}},
		{"file write, diff", "diff", []string{"--output=marker", "HEAD~1"}},

		{"no-index", "diff", []string{"--no-index", "a.txt", secret}},
		{"no-index, abbreviated", "diff", []string{"--no-ind", "a.txt", secret}},
		{"implicit no-index", "diff", []string{"a.txt", secret}},
		{"implicit no-index, after --", "diff", []string{"--", secret, "a.txt"}},
		{"implicit no-index, /dev/null", "diff", []string{"/dev/null", secret}},
		{"blame --contents", "blame", []string{"--contents", secret, "a.txt"}},
		{"blame --contents, abbreviated", "blame", []string{"--cont=" + secret, "a.txt"}},
		{"blame --ignore-revs-file", "blame", []string{"--ignore-revs-f=" + secret, "a.txt"}},
		{"blame -S", "blame", []string{"-S", secret, "a.txt"}},
		{"blame -S attached", "blame", []string{"-S" + secret, "a.txt"}},
		{"blame -S in a cluster", "blame", []string{"-wS" + secret, "a.txt"}},
		{"ls-files pattern file", "ls-files", []string{"-ci", "--exclude-fr=" + secret}},
		{"ls-files pattern file, short", "ls-files", []string{"-oiX" + secret}},

		{"create branch", "branch", []string{"new"}},
		{"create branch, after --", "branch", []string{"--", "new"}},
		{"create branch, option as value", "branch", []string{"--sort", "--show-current", "new"}},
		{"create branch, extra --show-current", "branch", []string{"--show-current", "new"}},
		{"rename branch", "branch", []string{"-m", "keep", "new"}},
		{"rename branch, forced", "branch", []string{"-M", "keep", "new"}},
		{"delete branch, long", "branch", []string{"--delete", "keep"}},
		{"delete branch, abbreviated", "branch", []string{"--del", "keep"}},
		{"delete branch, cluster", "branch", []string{"-qD", "keep"}},
		{"delete branch, in list mode", "branch", []string{"--list", "-qd", "keep"}},
		{"set upstream", "branch", []string{"-u", "main", "keep"}},
		{"edit description", "branch", []string{"--edit-description"}},
		{"create tag", "tag", []string{"v2"}},
		{"create tag from a file", "tag", []string{"-F", secret, "v2"}},
		{"create tag from a file, attached", "tag", []string{"-F" + secret, "v2"}},
		{"create tag with a message", "tag", []string{"-am", "x", "v2"}},
		{"delete tag", "tag", []string{"-d", "v1"}},
		{"delete tag, abbreviated", "tag", []string{"--dele", "v1"}},
		{"verify tag", "tag", []string{"-v", "v1"}},
		{"expire reflog", "reflog", []string{"expire", "--expire=all", "--all"}},
		{"delete reflog entry", "reflog", []string{"delete", "HEAD@{0}"}},
		{"expire reflog after an option", "reflog", []string{"--all", "expire", "--expire=all"}},
	}
	refs, reflog := gitOut(t, "for-each-ref"), gitOut(t, "reflog")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := call(t, tc.sub, tc.args...)
			if err == nil {
				t.Errorf("git %s %q ran, output %q", tc.sub, tc.args, out)
			} else if strings.Contains(err.Error(), "outside-secret") {
				t.Errorf("the refusal leaks the file: %v", err)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Error("it ran a program or wrote a file")
				_ = os.Remove(marker)
			}
			if got := gitOut(t, "for-each-ref"); got != refs {
				t.Errorf("refs changed:\n%s\nwant:\n%s", got, refs)
			}
			if got := gitOut(t, "reflog"); got != reflog {
				t.Errorf("reflog changed:\n%s\nwant:\n%s", got, reflog)
			}
		})
	}
}

// A link inside the project can lead out of it, also halfway through a path.
func TestExecute_DiffFollowsSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs a privilege on Windows")
	}
	outside := filepath.Join(t.TempDir(), "o")
	if err := os.MkdirAll(filepath.Join(outside, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("outside-secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir() // not a repository: diff compares plain files here
	t.Chdir(dir)
	if err := os.WriteFile("a.txt", []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "sub"), "link"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"link/../secret.txt", "../" + filepath.Base(filepath.Dir(outside)) + "/o/secret.txt"} {
		out, err := call(t, "diff", "a.txt", path)
		if err == nil || !strings.Contains(err.Error(), "outside the project") {
			t.Errorf("diff a.txt %s: out=%q err=%v, want a refusal", path, out, err)
		}
	}
}

// Started in a subfolder, diff still covers the whole repository, but a plain
// comparison would print untracked files that lie above the project.
func TestExecute_DiffFromSubfolder(t *testing.T) {
	dir := initRepo(t)
	if err := os.WriteFile("untracked.txt", []byte("outside-secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	if err := os.WriteFile("new.txt", []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := call(t, "diff", "HEAD~1", "--", "../a.txt"); err != nil || !strings.Contains(out, "+world") {
		t.Errorf("diff of a sibling folder: out=%q err=%v", out, err)
	}
	for _, args := range [][]string{
		{"--no-index", "new.txt", "../untracked.txt"},
		{"/dev/null", "../untracked.txt"},
	} {
		if out, err := call(t, "diff", args...); err == nil || !strings.Contains(err.Error(), "outside the project") {
			t.Errorf("diff %q: out=%q err=%v, want a refusal", args, out, err)
		}
	}
	// The usual way to show a new file as a diff.
	if _, err := prepareArgs("diff", []string{"--no-index", "/dev/null", "new.txt"}); err != nil {
		t.Errorf("showing a new file: %v", err)
	}
}

// status refreshes the index when a file's timestamp moved, which is a write
// and fires a hook.
func TestExecute_StatusWritesNothingAndRunsNoHook(t *testing.T) {
	dir := initRepo(t)
	marker := filepath.ToSlash(filepath.Join(dir, "marker"))
	hook := "#!/bin/sh\ntouch '" + marker + "'\n"
	if err := os.MkdirAll(".git/hooks", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".git/hooks/post-index-change", []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes("a.txt", later, later); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(".git/index")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, "status"); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(".git/index"); err != nil || !bytes.Equal(before, after) {
		t.Errorf("status rewrote the index (err %v)", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("status ran a hook")
	}
}

// Without a .git, git takes the working directory itself for a repository when
// it looks like a bare one, and runs what its config says.
func TestExecute_RefusesPlantedBareRepo(t *testing.T) {
	requireGit(t)
	dir := t.TempDir()
	t.Chdir(dir)
	marker := filepath.Join(dir, "marker")
	for name, content := range map[string]string{
		"HEAD":      "ref: refs/heads/main\n",
		"objects/x": "", "refs/x": "",
		"config": "[core]\n\trepositoryformatversion = 0\n\tbare = false\n\tworktree = .\n\tfsmonitor = \"touch '" + filepath.ToSlash(marker) + "'; false\"\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := call(t, "status"); err == nil || !strings.Contains(err.Error(), "bare git repository") {
		t.Errorf("err = %v, want a refusal", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("git ran the program named in the planted config")
	}
}

// The other half: everyday queries must keep working, or the model falls back
// to bash, which plan mode refuses.
func TestExecute_EverydayQueriesStillWork(t *testing.T) {
	dir := initRepo(t)
	gitOut(t, "branch", "feature/x")
	gitOut(t, "tag", "v1")
	gitOut(t, "remote", "add", "origin", dir)
	top := strings.TrimSpace(gitOut(t, "rev-parse", "--show-toplevel"))
	if err := os.WriteFile("b.txt", []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		sub  string
		args []string
		want string
	}{
		{"branch", nil, "main"},
		{"branch", []string{"-a"}, "feature/x"},
		{"branch", []string{"-avv"}, "second commit"},
		{"branch", []string{"--show-current"}, "main"},
		{"branch", []string{"--list", "feature/*"}, "feature/x"},
		{"branch", []string{"--sort", "-committerdate", "--format", "%(refname:short)"}, "feature/x"},
		{"branch", []string{"--sort=-committerdate"}, "main"},
		{"branch", []string{"--contains", "HEAD~1"}, "main"},
		{"branch", []string{"--merged"}, "main"},
		{"tag", nil, "v1"},
		{"tag", []string{"-l", "v*"}, "v1"},
		{"tag", []string{"-n3"}, "second commit"},
		{"tag", []string{"-n9", "v1"}, "second commit"},
		{"tag", []string{"--sort=-creatordate"}, "v1"},
		{"tag", []string{"--points-at", "HEAD"}, "v1"},
		{"reflog", nil, "HEAD@{0}"},
		{"reflog", []string{"-n", "1"}, "HEAD@{0}"},
		{"reflog", []string{"show", "main"}, "main@{0}"},
		{"ls-remote", []string{"--heads", "origin"}, "refs/heads/main"},
		{"ls-remote", []string{"--tags", "origin", "v*"}, "refs/tags/v1"},
		{"ls-remote", []string{"--sort", "-version:refname", "origin", "refs/tags/v1", "a.txt"}, "refs/tags/v1"},
		{"ls-remote", []string{"--get-url", "origin"}, filepath.Base(dir)},
		{"diff", []string{"HEAD~1..HEAD"}, "+world"},
		{"diff", []string{"--stat", "HEAD~1", "--", "a.txt"}, "a.txt"},
		{"diff", []string{"HEAD~1", "--", top + "/a.txt"}, "+world"},
		{"diff", []string{"-S/api", "HEAD~1"}, ""},
		{"log", []string{"-S", "/api/v1", "--oneline"}, ""},
		{"log", []string{"--grep", "second", "--oneline"}, "second commit"},
		{"log", []string{"-L1,1:a.txt", "-s", "--oneline"}, "first commit"},
		{"blame", []string{"-L", "/world/,+1", "a.txt"}, "world"},
		{"blame", []string{"-L1,/worldS*/", "-w", "a.txt"}, "world"},
		{"blame", []string{"--ignore-rev", "HEAD", "a.txt"}, "world"},
		{"ls-files", []string{"--others", "--exclude-standard"}, "b.txt"},
		{"ls-files", []string{"--others", "--exclude=X*"}, "b.txt"},
		{"ls-files", []string{"--others", "-xX*"}, "b.txt"},
		{"show", []string{"HEAD:a.txt"}, "world"},
		{"status", []string{"--short"}, "b.txt"},
		{"describe", []string{"--tags"}, "v1"},
		{"rev-parse", []string{"--abbrev-ref", "HEAD"}, "main"},
	}
	for _, tc := range cases {
		t.Run(tc.sub+" "+strings.Join(tc.args, " "), func(t *testing.T) {
			out, err := call(t, tc.sub, tc.args...)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("output %q does not contain %q", out, tc.want)
			}
		})
	}
}

// A lone file or folder called HEAD is no repository, and on a
// case-insensitive disk "Head" is one too.
func TestExecute_FileCalledHEADIsNoRepo(t *testing.T) {
	initRepo(t)
	if err := os.MkdirAll("sub/HEAD", 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir("sub")
	if _, err := call(t, "log", "--oneline"); err != nil {
		t.Error(err)
	}
}

// A worktree of a bare repository has a .git file, so it is not mistaken for a
// planted one.
func TestExecute_WorksInWorktreeOfBareRepo(t *testing.T) {
	src := initRepo(t)
	base := t.TempDir()
	bare, wt := filepath.Join(base, "r.git"), filepath.Join(base, "wt")
	gitOut(t, "clone", "-q", "--bare", src, bare)
	gitOut(t, "-C", bare, "worktree", "add", "-q", wt, "main")
	t.Chdir(wt)
	if out, err := call(t, "log", "--oneline"); err != nil || !strings.Contains(out, "second commit") {
		t.Errorf("out=%q err=%v", out, err)
	}
}

// Where git would also refuse, the tests above cannot tell which layer did it.
// Ours must hold alone: git's own checks differ between versions.
func TestPrepareArgs_HoldsWithoutGitsOwnChecks(t *testing.T) {
	t.Chdir(t.TempDir())
	refused := []struct {
		sub  string
		args []string
		want string
	}{
		{"branch", []string{"--list", "-m", "a", "b"}, "Allowed:"},
		{"branch", []string{"--list", "--edit-description"}, "Allowed:"},
		{"branch", []string{"--list", "--set-upstream-to=x"}, "Allowed:"},
		{"branch", []string{"--sort", "x", "--edit-description"}, "Allowed:"},
		{"tag", []string{"--list", "-s"}, "Allowed:"},
		{"tag", []string{"--list", "--file=x"}, "Allowed:"},
		{"ls-remote", []string{"--server-option=x"}, "Allowed:"},
		{"reflog", []string{"expire"}, "cannot be recovered"},
		{"reflog", []string{"drop", "main"}, "cannot be recovered"},
	}
	for _, tc := range refused {
		if got, err := prepareArgs(tc.sub, tc.args); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("prepareArgs(%s, %q) = %q, %v; want a refusal containing %q", tc.sub, tc.args, got, err, tc.want)
		}
	}
	forced := []struct {
		sub        string
		args, want []string
	}{
		{"branch", nil, []string{"--list"}},
		{"branch", []string{"-a"}, []string{"--list", "-a"}},
		{"tag", []string{"--sort", "-taggerdate"}, []string{"--list", "--sort", "-taggerdate"}},
		{"reflog", []string{"main"}, []string{"show", "main"}},
		{"reflog", []string{"show", "main"}, []string{"show", "main"}},
	}
	for _, tc := range forced {
		if got, err := prepareArgs(tc.sub, tc.args); err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("prepareArgs(%s, %q) = %q, %v; want %q", tc.sub, tc.args, got, err, tc.want)
		}
	}
}

func TestCheckRemote(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, d := range []string{"folder", "short.git"} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, ok := range []string{"origin", "team/fork", "https://example.com/r.git", "ssh://git@example.com/r.git", "git@example.com:r.git"} {
		if err := checkRemote(ok); err != nil {
			t.Errorf("checkRemote(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"ext::sh", "fd::3", "https::x", "foo://x", "FILE:///x", "/", "~/x", "~user/x", "../x", ".", "./folder", "folder", "folder/../folder", "short", ""} {
		if checkRemote(bad) == nil {
			t.Errorf("checkRemote(%q) = nil, want a refusal", bad)
		}
	}
}
