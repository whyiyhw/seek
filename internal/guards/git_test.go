package guards

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var execGit = regexp.MustCompile(`exec\.Command(Context)?\([^\n]*"git"`)

// Every git that seek starts goes through childenv.Git. A plain exec.Command
// takes the first git on PATH, and PATH can hold a folder of the project
// (docs/pitfalls/subprocess/a-project-folder-on-path-runs-its-programs-unasked.md).
func TestGuardGitGoesThroughChildenv(t *testing.T) {
	root := repoRoot(t)
	through := 0
	for _, dir := range []string{"cmd", "internal", "pkg"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			through += strings.Count(string(src), "childenv.Git(")
			rel, _ := filepath.Rel(root, path)
			if hit := execGit.Find(src); hit != nil && filepath.ToSlash(rel) != "internal/childenv/path.go" {
				t.Errorf("%s: %s…: use childenv.Git", rel, hit)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if through < 10 || !execGit.MatchString(`cmd := exec.CommandContext(ctx, "git", args...)`) {
		t.Errorf("found %d calls of childenv.Git: this guard no longer looks at the right code", through)
	}
}
