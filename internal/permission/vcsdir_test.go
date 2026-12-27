package permission

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// git and hg run programs named in their config and hooks, and the git tool and
// `go list`, which call them, are not gated. So writing there without asking
// would be bash without asking.
func TestVCSDirWritesAreGated(t *testing.T) {
	cwd := t.TempDir()
	// .bare and linked are git directories under another name: a whole one, and
	// the per-worktree kind that borrows its objects.
	for _, d := range []string{".git/hooks", "sub/.git", "src", "hgstore", ".github", ".bare/objects", ".bare/HEAD", "linked/HEAD", "linked/commondir", "Head", "sub/.hg"} {
		if err := os.MkdirAll(filepath.Join(cwd, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gated := []string{".git/config", ".git/hooks/pre-commit", "sub/.git/config", "src/../.git/config", "new/.git", ".GIT/config", "new/.git./config", "new/.Git/config", "new/.HG/hgrc",
		".git::$INDEX_ALLOCATION/config", ".bare/config", ".bare/hooks/pre-commit", "linked/config.worktree",
		".hg/hgrc", "sub/.hg/hgrc", "sub/.HG/hgrc"}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(cwd, ".git"), filepath.Join(cwd, "alias")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(cwd, "hgstore"), filepath.Join(cwd, ".hg")); err != nil {
			t.Fatal(err)
		}
		gated = append(gated, "alias/config", "hgstore/hgrc")
	}
	open := []string{"src/main.go", ".gitignore", ".gitattributes", ".github/workflows/ci.yml", "x.git/config", "git/config", ".hgignore", ".hgsub", "x.hg/hgrc", "Head/index.tsx"}

	for _, kind := range []Kind{KindWrite, KindEdit} {
		check := func(pref Preference, rel string) (asked bool, err error) {
			p, nerr := New(cwd, pref)
			if nerr != nil {
				t.Fatal(nerr)
			}
			p.SetAskFn(func(Action) bool { asked = true; return false })
			return asked, p.Check(Action{Kind: kind, Path: filepath.Join(cwd, rel)})
		}
		for _, rel := range gated {
			if _, err := check(PrefDeny, rel); !errors.Is(err, ErrDenied) || !strings.Contains(err.Error(), "git or Mercurial directory") {
				t.Errorf("deny: %s %s: err = %v, want a denial naming the directory", kind, rel, err)
			}
			if _, err := check(PrefAsk, rel); !errors.Is(err, ErrDenied) || !strings.Contains(err.Error(), "user declined") {
				t.Errorf("ask: %s %s: err = %v, want the user to be asked", kind, rel, err)
			}
			if _, err := check(PrefYolo, rel); err != nil {
				t.Errorf("yolo: %s %s: err = %v, want nil", kind, rel, err)
			}
		}
		for _, rel := range open {
			if _, err := check(PrefDeny, rel); err != nil {
				t.Errorf("%s %s: err = %v, want nil", kind, rel, err)
			}
		}
	}

	p, err := New(cwd, PrefDeny)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Check(Action{Kind: KindRead, Path: filepath.Join(cwd, ".git/config")}); err != nil {
		t.Errorf("reading .git/config: err = %v, want nil", err)
	}
}

func TestVCSDirWritesAreGated_InsideBareRepo(t *testing.T) {
	cwd := t.TempDir()
	for _, d := range []string{"HEAD", "objects"} {
		if err := os.Mkdir(filepath.Join(cwd, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p, err := New(cwd, PrefDeny)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Check(Action{Kind: KindWrite, Path: filepath.Join(cwd, "config")}); !errors.Is(err, ErrDenied) {
		t.Errorf("err = %v, want a denial", err)
	}
}
