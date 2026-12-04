package guards

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// repoRoot resolves the module root from this test file's location
// (internal/guards/guards_test.go → ../..).
func repoRoot(t *testing.T) string {
	t.Helper()
	_, here, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(here), "..", ".."))
}

// kernelEdgesPinned is the allowlist of accepted kernel -> non-kernel
// edges. Every entry here is a KNOWN inversion, not an endorsement:
//
//   - pkg/agent -> internal/hooks: the hooks registry is a first-class
//     public seam of the agent (Config.Hooks); inverting it would push
//     the whole hook lifecycle into a callback soup. Admission rule
//     (scripts/kernel-packages.txt header) accepts it as "the one
//     genuine direction inversion left".
//   - pkg/deepseek -> pkg/retry: pkg/deepseek is the first-class client
//     and pkg/retry is a stdlib-only generic helper; the edge predates
//     the kernel set.
//   - internal/modelcap -> internal/opencodeauth: credential presence
//     for the OpenCode lane; modelcap's menu must not offer a lane it
//     cannot authenticate.
//
// The pin cuts both ways: a NEW edge fails (that is the gate), and an
// entry here that no longer exists also fails — otherwise the list
// silently rots into a rubber stamp.
var kernelEdgesPinned = []string{
	"internal/modelcap -> internal/opencodeauth",
	"pkg/agent -> internal/hooks",
	"pkg/deepseek -> pkg/retry",
}

// TestGuardKernelEdges_RealTree checks the actual repository against the
// allowlist. This is the mechanical form of the kernel admission rule
// that scripts/kernel-deps.sh can only report: that script is advisory
// (exit code stays 0 by design), so before this test an accidental new
// direction edge landed green.
func TestGuardKernelEdges_RealTree(t *testing.T) {
	root := repoRoot(t)
	mod, err := ModulePath(root)
	if err != nil {
		t.Fatal(err)
	}
	kernels, err := ReadKernelPackages(filepath.Join(root, "scripts", "kernel-packages.txt"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := KernelEdges(root, mod, kernels, []string{"darwin", "linux", "windows"})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, e := range got {
		seen[e] = true
	}
	allowed := map[string]bool{}
	for _, e := range kernelEdgesPinned {
		allowed[e] = true
		if !seen[e] {
			t.Errorf("pinned kernel edge %q no longer exists — delete it from kernelEdgesPinned (a stale allowlist hides the next real edge)", e)
		}
	}
	for _, e := range got {
		if !allowed[e] {
			t.Errorf("NEW kernel -> non-kernel edge %q — invert it (narrow interface in the kernel) or, if the target is genuinely kernel, admit it in scripts/kernel-packages.txt and pin it here with a reason", e)
		}
	}
}

// TestGuardKernelEdges_FixtureCatchesViolation / _CleanFixture are the
// positive+negative pair: the guard must report a manufactured edge and
// stay silent on a well-formed module.
func TestGuardKernelEdges_FixtureCatchesViolation(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"go.mod":                      "module fixture.example/kdep\n\ngo 1.21\n",
		"scripts/kernel-packages.txt": "# comment\nkernel\n",
		"kernel/k.go":                 "package kernel\n\nimport _ \"fixture.example/kdep/outside\"\n",
		"outside/o.go":                "package outside\n\nvar X = 1\n",
	})
	kernels, err := ReadKernelPackages(filepath.Join(root, "scripts", "kernel-packages.txt"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := KernelEdges(root, "fixture.example/kdep", kernels, []string{"linux"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "kernel -> outside" {
		t.Fatalf("KernelEdges = %v, want exactly [kernel -> outside]", got)
	}
}

func TestGuardKernelEdges_CleanFixture(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"go.mod":                      "module fixture.example/clean\n\ngo 1.21\n",
		"scripts/kernel-packages.txt": "kernel\noutside\n",
		"kernel/k.go":                 "package kernel\n\nimport _ \"fixture.example/clean/outside\"\n",
		"outside/o.go":                "package outside\n\nvar X = 1\n",
	})
	kernels, err := ReadKernelPackages(filepath.Join(root, "scripts", "kernel-packages.txt"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := KernelEdges(root, "fixture.example/clean", kernels, []string{"linux"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("KernelEdges = %v, want none (both endpoints are kernel)", got)
	}
}

// TestGuardKernelEdges_BuildTaggedFileIsPerGOOS pins the reason this
// guard walks gooses instead of shelling out to `go list`: an edge that
// exists only in a windows-tagged file is invisible to kernel-deps.sh on
// a Linux host, and exactly that shape is how a reverse dependency would
// sneak in.
func TestGuardKernelEdges_BuildTaggedFileIsPerGOOS(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"go.mod":                      "module fixture.example/tagged\n\ngo 1.21\n",
		"scripts/kernel-packages.txt": "kernel\n",
		"kernel/k.go":                 "package kernel\n",
		"kernel/k_windows.go":         "//go:build windows\n\npackage kernel\n\nimport _ \"fixture.example/tagged/outside\"\n",
		"outside/o.go":                "package outside\n",
	})
	kernels, err := ReadKernelPackages(filepath.Join(root, "scripts", "kernel-packages.txt"))
	if err != nil {
		t.Fatal(err)
	}
	linuxOnly, err := KernelEdges(root, "fixture.example/tagged", kernels, []string{"linux"})
	if err != nil {
		t.Fatal(err)
	}
	if len(linuxOnly) != 0 {
		t.Fatalf("linux-only scan = %v, want none (file is windows-tagged)", linuxOnly)
	}
	multiOS, err := KernelEdges(root, "fixture.example/tagged", kernels, []string{"linux", "windows"})
	if err != nil {
		t.Fatal(err)
	}
	if len(multiOS) != 1 || multiOS[0] != "kernel -> outside" {
		t.Fatalf("multi-GOOS scan = %v, want [kernel -> outside]", multiOS)
	}
}

// TestGuardKernelEdges_MissingKernelPackageIsLoud: a renamed/deleted
// kernel package must error, not silently scan nothing.
func TestGuardKernelEdges_MissingKernelPackageIsLoud(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"go.mod":                      "module fixture.example/gone\n\ngo 1.21\n",
		"scripts/kernel-packages.txt": "kernel\nvanished\n",
		"kernel/k.go":                 "package kernel\n",
	})
	kernels, err := ReadKernelPackages(filepath.Join(root, "scripts", "kernel-packages.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := KernelEdges(root, "fixture.example/gone", kernels, []string{"linux"}); err == nil {
		t.Fatal("KernelEdges accepted a kernel list naming a package that does not exist")
	}
}

// TestGuardKernelEdges_EmptyKernelListIsLoud: an emptied list (all lines
// commented out) must be an error — a guard that checks nothing must not
// look clean.
func TestGuardKernelEdges_EmptyKernelListIsLoud(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kernel-packages.txt")
	if err := os.WriteFile(path, []byte("# only comments\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadKernelPackages(path); err == nil {
		t.Fatal("ReadKernelPackages accepted an empty kernel list")
	}
}

// writeFixture materialises a minimal module tree from path→content
// (paths are slash-separated and relative to root).
func writeFixture(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
