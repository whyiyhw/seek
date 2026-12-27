package agenttypes

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// fsSnapshot walks root and records every regular file's path, size,
// and mtime. Directories are recorded by their mere existence in the
// walked paths.
func fsSnapshot(t *testing.T, root string) map[string][2]int64 {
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

func TestLoad_ReadOnly_NeverWrites(t *testing.T) {
	project := t.TempDir()
	user := t.TempDir()
	projAgents := filepath.Join(project, ".seek", "agents")
	write(t, filepath.Join(projAgents, "verifier.md"), verifierMD)
	write(t, filepath.Join(projAgents, "broken.md"),
		"---\nname: broken\ntools: [read, agent]\ndescription: bad\n---\nBody.")
	write(t, filepath.Join(user, "librarian.md"),
		"---\nname: librarian\ndescription: finds docs\n---\nIndex things.")

	before := map[string]map[string][2]int64{
		"project": fsSnapshot(t, project),
		"user":    fsSnapshot(t, user),
	}

	set, stats, err := Load(LoadOptions{ProjectDir: project, UserAgentsDir: user})
	if err != nil {
		t.Fatal(err)
	}
	// 2 custom (verifier, librarian) + 3 builtins; broken.md is the
	// one parse error and must not register.
	if set.Len() != 5 {
		t.Errorf("set.Len() = %d, want 5", set.Len())
	}
	if len(stats.Errors) != 1 {
		t.Errorf("stats.Errors = %v, want exactly the broken.md parse error", stats.Errors)
	}

	for name, root := range map[string]string{"project": project, "user": user} {
		if after := fsSnapshot(t, root); !reflect.DeepEqual(before[name], after) {
			t.Errorf("%s tree mutated by Load:\nbefore=%v\nafter=%v", name, before[name], after)
		}
	}
}

func TestLoad_ReadOnly_DoesNotCreateMissingDirs(t *testing.T) {
	project := t.TempDir()
	user := filepath.Join(t.TempDir(), "absent-agents")
	missingProjAgents := filepath.Join(project, ".seek", "agents")

	if _, _, err := Load(LoadOptions{ProjectDir: project, UserAgentsDir: user}); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{user, missingProjAgents} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%s exists after Load (err=%v) — the loader must not create directories", dir, err)
		}
	}
}

func TestLoad_ReadOnly_MtimesUnchanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "verifier.md")
	write(t, path, verifierMD)
	stamp := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(LoadOptions{ProjectDir: t.TempDir(), UserAgentsDir: dir}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(stamp) {
		t.Errorf("mtime moved: %v → %v — Load must not write", stamp, info.ModTime())
	}
}
