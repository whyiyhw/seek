package skill

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// readonly_test.go pins the skill loader's red line at the package
// boundary (mirror of internal/agenttypes/readonly_test.go): Load only
// reads. Anything that writes under ~/.seek/skills/ belongs to
// internal/skillmgr / internal/skillstats, and the AST guard in
// internal/guards (UserTreeWrites) enforces that statically.

func snapshotTree(t *testing.T, root string) map[string][2]int64 {
	t.Helper()
	snap := map[string][2]int64{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			snap[rel+"/"] = [2]int64{}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		snap[rel] = [2]int64{info.Size(), info.ModTime().UnixNano()}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

// TestLoad_ReadOnly_NeverWrites: with well-populated project + user
// directories (including a malformed file so the error path runs too),
// Load must leave every file byte-identical and every mtime untouched.
func TestLoad_ReadOnly_NeverWrites(t *testing.T) {
	project := t.TempDir()
	user := t.TempDir()
	writeSkill(t, filepath.Join(project, ".seek", "skills", "proj.md"), "proj", "project skill", "body")
	writeSkill(t, filepath.Join(user, "user.md"), "user", "user skill", "body")
	if err := os.WriteFile(filepath.Join(user, "broken.md"), []byte("no frontmatter at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A stale mtime on the user file: a read must not touch it.
	stamp := time.Now().Add(-time.Hour).Round(time.Second)
	if err := os.Chtimes(filepath.Join(user, "user.md"), stamp, stamp); err != nil {
		t.Fatal(err)
	}

	before := map[string]map[string][2]int64{
		"project": snapshotTree(t, project),
		"user":    snapshotTree(t, user),
	}
	if _, _, err := Load(LoadOptions{ProjectDir: project, UserSkillsDir: user}); err != nil {
		t.Fatal(err)
	}
	for name, root := range map[string]string{"project": project, "user": user} {
		if after := snapshotTree(t, root); !reflect.DeepEqual(before[name], after) {
			t.Errorf("%s tree mutated by Load:\nbefore=%v\nafter=%v", name, before[name], after)
		}
	}
}

// TestLoad_ReadOnly_DoesNotCreateMissingDirs: a missing user skills dir
// is the common case; Load must not materialise it on the way through.
func TestLoad_ReadOnly_DoesNotCreateMissingDirs(t *testing.T) {
	project := t.TempDir()
	user := filepath.Join(t.TempDir(), "absent-skills")
	if _, _, err := Load(LoadOptions{ProjectDir: project, UserSkillsDir: user}); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{user, filepath.Join(project, ".seek", "skills")} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%s exists after Load (err=%v) — the loader must not create directories", dir, err)
		}
	}
}
