package grep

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

// newTool returns a grep that gates nothing and resolves relative paths
// from the process cwd: the fixture for tests about searching, not access.
func newTool(t *testing.T) Tool {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return New(newPolicy(t, wd, permission.PrefYolo))
}

func newPolicy(t *testing.T, cwd string, pref permission.Preference) *permission.Policy {
	t.Helper()
	p, err := permission.New(cwd, pref)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func search(t *testing.T, p *permission.Policy, a Args) (string, error) {
	t.Helper()
	b, _ := json.Marshal(a)
	return New(p).Execute(context.Background(), b)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

// gateTree returns base/proj (the project) next to base/other/secret.txt.
func gateTree(t *testing.T) (proj, other string) {
	t.Helper()
	base := t.TempDir()
	proj, other = filepath.Join(base, "proj"), filepath.Join(base, "other")
	writeFile(t, filepath.Join(proj, "in.txt"), "needle inside\n")
	writeFile(t, filepath.Join(proj, "sub", "deep.txt"), "needle deep\n")
	writeFile(t, filepath.Join(other, "secret.txt"), "needle SECRET\n")
	writeFile(t, filepath.Join(other, "more.txt"), "needle SECRET\n")
	return proj, other
}

// Every spelling of "outside" is refused where nobody can be asked, and
// the refusal is the same whether or not the target exists.
func TestGate_OutsideIsDenied(t *testing.T) {
	proj, other := gateTree(t)
	p := newPolicy(t, proj, permission.PrefDeny)
	for _, path := range []string{
		other,
		filepath.Join(other, "secret.txt"),
		filepath.Join(other, "does-not-exist"),
		filepath.Join(other, "*.txt"),
		filepath.Join(other, "**", "*.txt"),
		filepath.Join(other, "**"),
		"../other",
		"../other/secret.txt",
		"../*/secret.txt",
		"../**/*.txt",
		"sub/../../other/*.txt",
		"*/../../other/secret.txt",
	} {
		for name, a := range map[string]Args{
			"matches":    {Pattern: "needle", Path: path},
			"count_only": {Pattern: "needle", Path: path, CountOnly: true},
			"files_only": {Pattern: "needle", Path: path, FilesOnly: true},
		} {
			out, err := search(t, p, a)
			if !errors.Is(err, permission.ErrDenied) {
				t.Errorf("%s %q: err = %v (out %q), want ErrDenied", name, path, err, out)
			}
		}
	}
}

// Some patterns get past the check on their base and are filtered instead.
// What they answer must not depend on what exists outside, or a caller
// could spell out a directory listing one guess at a time.
func TestGate_FilteredPatternsRevealNothing(t *testing.T) {
	proj, other := gateTree(t)
	symlink(t, other, filepath.Join(proj, "linkdir"))
	p := newPolicy(t, proj, permission.PrefDeny)
	for _, prefix := range []string{"sub/**/../../../other/", "link*/", "[l]inkdir/"} {
		var outs []string
		for _, name := range []string{"secret.txt", "s*.txt", "does-not-exist", "z*"} {
			out, err := search(t, p, Args{Pattern: "needle", Path: prefix + name})
			if err != nil || strings.Contains(out, "SECRET") {
				t.Fatalf("%s: out = %q, err = %v", prefix+name, out, err)
			}
			outs = append(outs, strings.ReplaceAll(out, name, "X"))
		}
		for _, out := range outs[1:] {
			if out != outs[0] {
				t.Errorf("%s: answers differ by existence:\n%q\n%q", prefix, outs[0], out)
			}
		}
	}
}

// Plan mode is read-only and project-only even under yolo.
func TestGate_PlanAnalyzeDeniesOutsideUnderYolo(t *testing.T) {
	proj, other := gateTree(t)
	p := newPolicy(t, proj, permission.PrefYolo)
	p.SetWorkflow(permission.WorkflowPlanAnalyze)
	if _, err := search(t, p, Args{Pattern: "needle", Path: other}); !errors.Is(err, permission.ErrDenied) {
		t.Errorf("err = %v, want ErrDenied", err)
	}
	if out, err := search(t, p, Args{Pattern: "needle", Path: "."}); err != nil || !strings.Contains(out, "in.txt") {
		t.Errorf("the project itself must stay searchable in plan mode: %q, %v", out, err)
	}
}

// However many files a search covers, the user is asked once, about the
// directory it starts from.
func TestGate_AsksOncePerSearch(t *testing.T) {
	proj, other := gateTree(t)
	for path, wantAsk := range map[string]string{
		other:                              other,
		filepath.Join(other, "*.txt"):      other,
		filepath.Join("..", "other", "**"): other,
	} {
		for _, answer := range []bool{true, false} {
			p := newPolicy(t, proj, permission.PrefAsk)
			var asked []permission.Action
			p.SetAskFn(func(a permission.Action) bool {
				asked = append(asked, a)
				return answer
			})
			out, err := search(t, p, Args{Pattern: "needle", Path: path})
			if len(asked) != 1 || asked[0].Kind != permission.KindRead || asked[0].Path != wantAsk {
				t.Fatalf("%q: asked %+v, want one read of %q", path, asked, wantAsk)
			}
			if answer && (err != nil || strings.Count(out, "SECRET") != 2) {
				t.Errorf("%q approved: out = %q, err = %v", path, out, err)
			}
			if !answer && !errors.Is(err, permission.ErrDenied) {
				t.Errorf("%q declined: out = %q, err = %v", path, out, err)
			}
		}
	}
}

// A search inside the project neither asks nor changes its output.
func TestGate_InsideNeverAsks(t *testing.T) {
	proj, _ := gateTree(t)
	p := newPolicy(t, proj, permission.PrefAsk)
	p.SetAskFn(func(a permission.Action) bool {
		t.Errorf("asked about %+v for a search inside the project", a)
		return false
	})
	for _, path := range []string{".", proj, "sub", "in.txt", "*.txt", "**/*.txt", "sub/../in.txt"} {
		out, err := search(t, p, Args{Pattern: "needle", Path: path})
		if err != nil || !strings.Contains(out, "needle ") || strings.Contains(out, "not searched") {
			t.Errorf("%q: out = %q, err = %v", path, out, err)
		}
	}
}

// A symlink inside the project must not carry a search out of it, whichever
// expansion finds it — and must not raise a prompt per link either.
func TestGate_SymlinkOutIsSkippedNotRead(t *testing.T) {
	proj, other := gateTree(t)
	symlink(t, filepath.Join(other, "secret.txt"), filepath.Join(proj, "link.txt"))
	symlink(t, other, filepath.Join(proj, "linkdir"))
	symlink(t, filepath.Join(proj, "in.txt"), filepath.Join(proj, "inner.txt"))

	ask := newPolicy(t, proj, permission.PrefAsk)
	ask.SetAskFn(func(a permission.Action) bool {
		t.Errorf("prompted for a symlink met during a search: %+v", a)
		return true
	})
	for name, p := range map[string]*permission.Policy{
		"deny": newPolicy(t, proj, permission.PrefDeny),
		"ask":  ask,
	} {
		for _, path := range []string{".", "*.txt", "**/*.txt", "link*/*.txt"} {
			for _, a := range []Args{
				{Pattern: "needle", Path: path},
				{Pattern: "needle", Path: path, CountOnly: true},
				{Pattern: "needle", Path: path, FilesOnly: true},
			} {
				out, err := search(t, p, a)
				if err != nil {
					t.Fatalf("%s %q: %v", name, path, err)
				}
				if strings.Contains(out, "SECRET") || strings.Contains(out, "secret.txt") || strings.Contains(out, "link.txt") {
					t.Errorf("%s %q followed a symlink out: %q", name, path, out)
				}
				if !strings.Contains(out, "not searched") {
					t.Errorf("%s %q must say it left something out: %q", name, path, out)
				}
				if path != "link*/*.txt" && !strings.Contains(out, "inner.txt") {
					t.Errorf("%s %q must still follow links that stay inside: %q", name, path, out)
				}
			}
		}
	}

	// Named directly, the link is what the call is about: gate, not filter.
	for _, path := range []string{"link.txt", "linkdir", "linkdir/secret.txt", "linkdir/*.txt"} {
		if _, err := search(t, newPolicy(t, proj, permission.PrefDeny), Args{Pattern: "needle", Path: path}); !errors.Is(err, permission.ErrDenied) {
			t.Errorf("%q: err = %v, want ErrDenied", path, err)
		}
	}
	// Yolo follows them, as it always has.
	out, err := search(t, newPolicy(t, proj, permission.PrefYolo), Args{Pattern: "needle", Path: "*.txt"})
	if err != nil || !strings.Contains(out, "SECRET") || strings.Contains(out, "not searched") {
		t.Errorf("yolo: out = %q, err = %v", out, err)
	}
}

// The notice is part of the output, so it fits inside the output cap. The
// cut lands on a line boundary, whose slack can hide an overshoot, hence
// the range of line lengths.
func TestGate_NoticeFitsTheOutputCap(t *testing.T) {
	proj, other := gateTree(t)
	symlink(t, other, filepath.Join(proj, "linkdir"))
	p := newPolicy(t, proj, permission.PrefDeny)
	for width := 100; width < 200; width++ {
		writeFile(t, filepath.Join(proj, "long.txt"), strings.Repeat("needle "+strings.Repeat("x", width)+"\n", 200))
		out, err := search(t, p, Args{Pattern: "needle", Path: ".", MaxMatches: 200})
		if err != nil || !strings.Contains(out, "truncated") || !strings.Contains(out, "not searched") {
			t.Fatalf("width %d: want a truncated result that still carries the notice, got %d bytes, err = %v", width, len(out), err)
		}
		if len(out) > maxOutputBytes {
			t.Fatalf("width %d: output is %d bytes, cap is %d", width, len(out), maxOutputBytes)
		}
	}
}

// "Always allow read" is one answer for every tool that reads.
func TestGate_SessionGrantCoversGrep(t *testing.T) {
	proj, other := gateTree(t)
	symlink(t, filepath.Join(other, "secret.txt"), filepath.Join(proj, "link.txt"))
	p := newPolicy(t, proj, permission.PrefAsk)
	p.SetAlwaysAllow(permission.KindRead)
	for _, path := range []string{other, "."} {
		out, err := search(t, p, Args{Pattern: "SECRET", Path: path})
		if err != nil || !strings.Contains(out, "SECRET\n") {
			t.Errorf("%q: out = %q, err = %v", path, out, err)
		}
	}
}

// Relative paths belong to the POLICY's directory (a sub-agent's worktree),
// not the process's, and are printed back the way they were asked for.
func TestGate_RelativePathsFollowThePolicy(t *testing.T) {
	proj, other := gateTree(t)
	t.Chdir(other)
	p := newPolicy(t, proj, permission.PrefDeny)
	for path, want := range map[string]string{
		".":          "\nin.txt\n",
		"./sub":      "\n" + filepath.Join("sub", "deep.txt") + "\n",
		"*/deep.txt": "\n" + filepath.Join("sub", "deep.txt") + "\n",
		"**/*.txt":   "\n" + filepath.Join("sub", "deep.txt") + "\n",
	} {
		out, err := search(t, p, Args{Pattern: "needle", Path: path})
		if err != nil || !strings.Contains(out, want) || strings.Contains(out, "SECRET") {
			t.Errorf("%q: out = %q, err = %v, want %q", path, out, err, want)
		}
	}
}

// Anchoring puts the project's own path in front of the pattern, so
// neither glob characters in it nor its being a symlink may matter.
func TestGate_AwkwardProjectPaths(t *testing.T) {
	base := t.TempDir()
	brackets := filepath.Join(base, "[app] v1")
	writeFile(t, filepath.Join(brackets, "sub", "[id]", "page.txt"), "needle\n")
	projects := []string{brackets}
	if link := filepath.Join(base, "link"); os.Symlink(brackets, link) == nil {
		projects = append(projects, link)
	}
	for _, proj := range projects {
		p := newPolicy(t, proj, permission.PrefDeny)
		for _, path := range []string{".", "**/*.txt", "sub/*/page.txt", "sub/[id]/page.txt", "sub/[id]", "sub/[id]/**"} {
			out, err := search(t, p, Args{Pattern: "needle", Path: path})
			if err != nil || !strings.Contains(out, "page.txt") {
				t.Errorf("project %q, path %q: out = %q, err = %v", proj, path, out, err)
			}
		}
	}
}

func TestGate_NilPolicyDenies(t *testing.T) {
	if _, err := search(t, nil, Args{Pattern: "x", Path: "."}); !errors.Is(err, permission.ErrDenied) {
		t.Errorf("err = %v, want ErrDenied", err)
	}
}
