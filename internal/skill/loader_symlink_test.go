package skill

// loader_symlink_test.go — symlinked skill slots (card c_conoes).
//
// `ln -s <real-dir> ~/.seek/skills/<name>` is how one copy is shared
// across ~/.claude, ~/.agents and ~/.seek. DirEntry.IsDir() reports the
// LINK's own mode (never a directory), so before the fix such a link fell
// through to the ".md"-suffix branch, failed it, and disappeared with no
// warning — the skill existed on disk and nowhere else. The three cases
// below are the three outcomes a user can hit: a linked PACKAGE, a linked
// single file, and a dangling link (a real mistake, which earns a warning
// instead of another silence).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// symlinkOrSkip creates a symlink, skipping the test on platforms where
// that needs elevation (Windows without developer mode). CI runs three
// OSes; a skip here is honest — the behaviour is exercised on POSIX.
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable on this platform: %v", err)
	}
}

// TestLoad_SymlinkedPackageDir: a skill directory reached through a
// symlink loads exactly like the real directory (package type, SKILL.md
// as source, body intact).
func TestLoad_SymlinkedPackageDir(t *testing.T) {
	proj := t.TempDir()
	userSkills := t.TempDir()

	real := filepath.Join(t.TempDir(), "the-real-skill")
	writePackageSkill(t, filepath.Dir(real), filepath.Base(real), "SKILL.md", "linked pkg", "# Body\nstep 1", nil)

	link := filepath.Join(proj, ".seek", "skills", "linked-pkg")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, real, link)

	set, stats, err := Load(LoadOptions{ProjectDir: proj, UserSkillsDir: userSkills})
	if err != nil {
		t.Fatal(err)
	}
	got := set.Get("the-real-skill")
	if got == nil {
		t.Fatalf("symlinked package not loaded; have %v (errors: %v)", listNames(set), stats.Errors)
	}
	if got.Type != TypePackage {
		t.Errorf("Type = %v, want TypePackage (a linked package is still a package)", got.Type)
	}
	if !strings.HasPrefix(got.Body, "# Body") {
		t.Errorf("body not read through the link: %q", got.Body)
	}
}

// TestLoad_SymlinkedSingleFile: a symlinked *.md entry keeps working —
// the regression guard for the branch the fix must not disturb.
func TestLoad_SymlinkedSingleFile(t *testing.T) {
	proj := t.TempDir()
	userSkills := t.TempDir()

	realFile := filepath.Join(t.TempDir(), "real.md")
	writeSkill(t, realFile, "linked-single", "linked single file", "body")

	link := filepath.Join(proj, ".seek", "skills", "linked.md")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, realFile, link)

	set, _, err := Load(LoadOptions{ProjectDir: proj, UserSkillsDir: userSkills})
	if err != nil {
		t.Fatal(err)
	}
	got := set.Get("linked-single")
	if got == nil {
		t.Fatalf("symlinked single file not loaded; have %v", listNames(set))
	}
	if got.Type != TypeSingleFile {
		t.Errorf("Type = %v, want TypeSingleFile", got.Type)
	}
}

// TestLoad_DanglingSymlinkWarns: a broken link must say so. Silence was
// the actual defect — the user concluded the loader had ignored their
// skill, with nothing anywhere to look at.
func TestLoad_DanglingSymlinkWarns(t *testing.T) {
	proj := t.TempDir()
	userSkills := t.TempDir()

	link := filepath.Join(proj, ".seek", "skills", "gone")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, filepath.Join(t.TempDir(), "does-not-exist"), link)

	set, stats, err := Load(LoadOptions{ProjectDir: proj, UserSkillsDir: userSkills})
	if err != nil {
		t.Fatal(err)
	}
	if set.Get("gone") != nil {
		t.Fatal("a dangling link must not load as a skill")
	}
	found := false
	for _, e := range stats.Errors {
		if strings.Contains(e.Error(), "dangling symlink") && strings.Contains(e.Error(), "gone") {
			found = true
		}
	}
	if !found {
		t.Fatalf("dangling symlink produced no warning; errors: %v", stats.Errors)
	}
}
