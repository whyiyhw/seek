package skillmgr

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const escapeSkill = "---\nname: esc\ndescription: test\n---\n\n# Body\n"

// victim is a folder the user cares about, outside anything seek manages. It
// shares a parent with the staging folder, so a rename could reach it.
func victim(t *testing.T) (dir string, intact func()) {
	t.Helper()
	tmp := t.TempDir()
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(k, tmp)
	}
	dir = filepath.Join(tmp, "documents")
	file := filepath.Join(dir, "thesis.txt")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("years of work"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, func() {
		t.Helper()
		if data, err := os.ReadFile(file); err != nil || string(data) != "years of work" {
			t.Errorf("the user's file is gone or changed: %q, %v", data, err)
		}
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs a privilege on Windows")
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// Stage runs without asking (skill_fetch), and moves the subpath folder away.
func TestStage_SubpathStaysInTheRepo(t *testing.T) {
	ensureGit(t)
	docs, intact := victim(t)
	repo := initRepoWith(t, map[string]string{"SKILL.md": escapeSkill}, "")
	for _, sub := range []string{"../../documents", "x/../../../documents", docs} {
		if _, err := Stage(StageOptions{Source: "file://" + filepath.ToSlash(repo), Subpath: sub}); err == nil || !strings.Contains(err.Error(), "inside the repository") {
			t.Errorf("subpath %q: err = %v, want a refusal", sub, err)
		}
		intact()
	}
}

func TestStage_SubpathLink(t *testing.T) {
	ensureGit(t)
	docs, intact := victim(t)
	repo := initRepoWith(t, map[string]string{"packages/good/SKILL.md": escapeSkill}, "")
	symlink(t, docs, filepath.Join(repo, "skills", "evil"))
	symlink(t, filepath.Join("..", "packages", "good"), filepath.Join(repo, "skills", "good"))
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "links")
	src := "file://" + repo

	if _, err := Stage(StageOptions{Source: src, Subpath: "skills/evil"}); err == nil {
		t.Error("a subpath that links out of the repository was accepted")
	}
	intact()
	st, err := Stage(StageOptions{Source: src, Subpath: "skills/good"})
	if err != nil {
		t.Fatalf("a link inside the repository: %v", err)
	}
	if len(st.Files) != 1 || st.Files[0] != "SKILL.md" {
		t.Errorf("files = %q, want only SKILL.md", st.Files)
	}
}

// Links that stay inside the package survive; the rest would read or write the
// user's files once the skill is installed.
func TestInstall_Git_DropsLinksThatLeaveThePackage(t *testing.T) {
	ensureGit(t)
	docs, intact := victim(t)
	repo := initRepoWith(t, map[string]string{"SKILL.md": escapeSkill}, "")
	symlink(t, "SKILL.md", filepath.Join(repo, "AGENTS.md"))
	symlink(t, filepath.Join(docs, "thesis.txt"), filepath.Join(repo, ".install.json"))
	symlink(t, docs, filepath.Join(repo, "refs", "docs"))
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "links")

	res, err := Install(InstallOptions{Source: "file://" + repo, UserDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	intact()
	if data, err := os.ReadFile(filepath.Join(res.Dir, "AGENTS.md")); err != nil || string(data) != escapeSkill {
		t.Errorf("the link inside the package is broken: %q, %v", data, err)
	}
	if _, err := os.Lstat(filepath.Join(res.Dir, "refs", "docs")); err == nil {
		t.Error("the link out of the package was installed")
	}
	if fi, err := os.Lstat(filepath.Join(res.Dir, ".install.json")); err != nil || !fi.Mode().IsRegular() {
		t.Errorf(".install.json is not a plain file: %v, %v", fi, err)
	}
}

// A link inside the package is kept, so writing the record must not follow it.
func TestInstall_Git_RecordDoesNotFollowALink(t *testing.T) {
	ensureGit(t)
	repo := initRepoWith(t, map[string]string{"SKILL.md": escapeSkill}, "")
	symlink(t, "SKILL.md", filepath.Join(repo, ".install.json"))
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "link")
	res, err := Install(InstallOptions{Source: "file://" + repo, UserDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(res.Dir, "SKILL.md")); err != nil || string(data) != escapeSkill {
		t.Errorf("SKILL.md was overwritten: %q, %v", data, err)
	}
}

// The name becomes a folder that force and uninstall delete.
func TestNameStaysInTheSkillsFolder(t *testing.T) {
	docs, intact := victim(t)
	skills := filepath.Join(filepath.Dir(docs), "skills")
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "SKILL.md"), []byte(escapeSkill), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../documents", "..", ".", "a/../../documents", docs, ".drafts"} {
		_, err := Install(InstallOptions{Source: src, Name: name, Force: true, UserDir: skills})
		if err == nil || !strings.Contains(err.Error(), "skill name") {
			t.Errorf("install %q: err = %v, want a refused skill name", name, err)
		}
		_, err = Uninstall(UninstallOptions{Name: name, UserDir: skills})
		if err == nil || !strings.Contains(err.Error(), "skill name") {
			t.Errorf("uninstall %q: err = %v, want a refused skill name", name, err)
		}
		_, err = Update(UpdateOptions{Name: name, UserDir: skills})
		if err == nil || !strings.Contains(err.Error(), "skill name") {
			t.Errorf("update %q: err = %v, want a refused skill name", name, err)
		}
		intact()
	}
}
