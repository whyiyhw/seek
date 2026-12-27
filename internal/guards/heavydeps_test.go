package guards

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// heavyDeps must never be linked into ./cmd/seek: each costs megabytes. Use
// internal/glamour, not upstream glamour, which would bring them back.
var heavyDeps = []string{
	"text/template",
	"html/template",
	"github.com/alecthomas/chroma/v2",
	"github.com/microcosm-cc/bluemonday",
	"charm.land/glamour/v2",
}

func TestGuardNoHeavyDeps_RealTree(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not on PATH")
	}
	root := repoRoot(t)
	for _, target := range []string{"linux/amd64", "darwin/arm64", "windows/amd64"} {
		goos, goarch, _ := strings.Cut(target, "/")
		cmd := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}|{{join .Imports \" \"}}", "./cmd/seek")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: go list: %v", target, err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			pkg, imports, _ := strings.Cut(line, "|")
			if isHeavy(pkg) {
				continue // report the edge that brought it in, not its insides
			}
			for _, imp := range strings.Fields(imports) {
				if isHeavy(imp) {
					t.Errorf("%s: %s imports %s — banned from the seek binary (megabytes of size, see heavyDeps)", target, pkg, imp)
				}
			}
		}
	}
}

func isHeavy(pkg string) bool {
	for _, bad := range heavyDeps {
		if pkg == bad || strings.HasPrefix(pkg, bad+"/") {
			return true
		}
	}
	return false
}
