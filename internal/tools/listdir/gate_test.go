package listdir

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/permission"
)

// newTool returns a list_dir that gates nothing and resolves relative paths
// from the process cwd: the fixture for tests about listing, not access.
func newTool(t *testing.T) Tool {
	t.Helper()
	wd, err := os.Getwd()
	must(t, err)
	return New(newPolicy(t, wd, permission.PrefYolo))
}

func newPolicy(t *testing.T, cwd string, pref permission.Preference) *permission.Policy {
	t.Helper()
	p, err := permission.New(cwd, pref)
	must(t, err)
	return p
}

func list(t *testing.T, p *permission.Policy, a Args) (string, error) {
	t.Helper()
	b, _ := json.Marshal(a)
	return New(p).Execute(context.Background(), b)
}

// gateTree returns base/proj (the project) next to base/other/secret.txt.
func gateTree(t *testing.T) (proj, other string) {
	t.Helper()
	base := t.TempDir()
	proj, other = filepath.Join(base, "proj"), filepath.Join(base, "other")
	must(t, os.MkdirAll(filepath.Join(proj, "sub"), 0o755))
	must(t, os.MkdirAll(other, 0o755))
	mustWrite(t, filepath.Join(proj, "sub", "in.txt"), "x")
	mustWrite(t, filepath.Join(other, "secret.txt"), "x")
	return proj, other
}

func TestGate_OutsideIsDenied(t *testing.T) {
	proj, other := gateTree(t)
	deny := newPolicy(t, proj, permission.PrefDeny)
	plan := newPolicy(t, proj, permission.PrefYolo) // read-only even under yolo
	plan.SetWorkflow(permission.WorkflowPlanAnalyze)
	paths := []string{other, "../other", "sub/../../other", filepath.Join(other, "does-not-exist"), ".."}
	if err := os.Symlink(other, filepath.Join(proj, "linkdir")); err == nil {
		paths = append(paths, "linkdir")
	}
	for name, p := range map[string]*permission.Policy{"deny": deny, "plan": plan, "nil": nil} {
		for _, path := range paths {
			if out, err := list(t, p, Args{Path: path}); !errors.Is(err, permission.ErrDenied) {
				t.Errorf("%s %q: out = %q, err = %v, want ErrDenied", name, path, out, err)
			}
		}
	}
}

func TestGate_AsksOnceForOutside(t *testing.T) {
	proj, other := gateTree(t)
	for _, answer := range []bool{true, false} {
		p := newPolicy(t, proj, permission.PrefAsk)
		var asked []permission.Action
		p.SetAskFn(func(a permission.Action) bool {
			asked = append(asked, a)
			return answer
		})
		out, err := list(t, p, Args{Path: "../other", Depth: 3})
		if len(asked) != 1 || asked[0].Kind != permission.KindRead || asked[0].Path != other {
			t.Fatalf("asked %+v, want one read of %q", asked, other)
		}
		if answer && (err != nil || !strings.Contains(out, "secret.txt")) {
			t.Errorf("approved: out = %q, err = %v", out, err)
		}
		if !answer && !errors.Is(err, permission.ErrDenied) {
			t.Errorf("declined: out = %q, err = %v", out, err)
		}
	}
}

// A link out of the project is listed as an entry, never entered.
func TestGate_SymlinkOutIsNotEntered(t *testing.T) {
	proj, other := gateTree(t)
	if err := os.Symlink(other, filepath.Join(proj, "linkdir")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	out, err := list(t, newPolicy(t, proj, permission.PrefDeny), Args{Path: ".", Depth: 3})
	if err != nil || !strings.Contains(out, "linkdir") || strings.Contains(out, "secret.txt") {
		t.Errorf("out = %q, err = %v", out, err)
	}
}

// Relative paths belong to the POLICY's directory (a sub-agent's worktree),
// not the process's; the header keeps the caller's spelling.
func TestGate_RelativePathsFollowThePolicy(t *testing.T) {
	proj, other := gateTree(t)
	t.Chdir(other)
	p := newPolicy(t, proj, permission.PrefDeny)
	for path, header := range map[string]string{".": ". (", "./sub": "sub ("} {
		out, err := list(t, p, Args{Path: path, Depth: 2})
		if err != nil || !strings.HasPrefix(out, header) || !strings.Contains(out, "in.txt") {
			t.Errorf("%q: out = %q, err = %v", path, out, err)
		}
	}
}
