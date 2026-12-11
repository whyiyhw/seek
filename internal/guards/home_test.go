package guards

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestGuardHomeIsolation_RealTree is the gate itself: no test may reach a
// home-rooted internal/paths helper without pinning SEEK_HOME, because
// that is precisely how the "writes into the real ~/.seek" pitfall
// travels (docs/pitfalls/testing/a-test-that-builds-a-project-asset-store-
// writes-into-the-real-seek-home-unless-seek-home-is-set.md).
func TestGuardHomeIsolation_RealTree(t *testing.T) {
	root := repoRoot(t)
	mod, err := ModulePath(root)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := HomeIsolationCheck(root, mod)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Violations) != 0 {
		t.Errorf("tests reaching home-rooted paths helpers must pin SEEK_HOME (t.Setenv(\"SEEK_HOME\", t.TempDir())):\n  %s",
			strings.Join(rep.Violations, "\n  "))
	}

	// Guard-of-the-guard: a clean result must not be a vacuous one. If the
	// walk or import resolution breaks (module path drift, a renamed
	// helper), every test silently stops matching and this guard reports
	// green while checking nothing — the failure mode the ledger already
	// recorded for CI ("a self-skipping test suite makes a missing secret
	// look like a pass").
	if rep.Reaching < 10 {
		t.Errorf("only %d test functions reach a home-rooted helper — the guard's matcher looks broken (expect dozens across the repo)", rep.Reaching)
	}
	if rep.Isolated < 10 {
		t.Errorf("only %d of those recognised SEEK_HOME isolation — the guard's matcher looks broken (expect the same order of magnitude)", rep.Isolated)
	}
	if rep.Isolated > rep.Reaching {
		t.Errorf("isolated=%d exceeds reaching=%d — impossible, the matcher is double counting", rep.Isolated, rep.Reaching)
	}
}

// homeFixture is a minimal module whose internal/paths package looks like
// the real one (Home() reads SEEK_HOME, then falls back to the user home)
// plus a battery of test shapes: isolated, bare, dot-imported, and one
// that hides the leak behind a helper — the exact shape the pitfall
// records ("the panic/leak surfaces from a helper, not the test").
func homeFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"go.mod": "module fixture.example/home\n\ngo 1.21\n",
		"internal/paths/paths.go": `package paths

import "os"

const envHome = "SEEK_HOME"

func Home() (string, error) { return os.Getenv(envHome), nil }

func Sessions() (string, error) { return Home() }

func ProjectAssets(abs string) (string, error) { return Home() }
`,
		// bare: reaches Home() with no SEEK_HOME anywhere on the path.
		"pkg/bare/bare_test.go": `package bare

import (
	"testing"

	"fixture.example/home/internal/paths"
)

func TestBare(t *testing.T) {
	if _, err := paths.Home(); err != nil {
		t.Fatal(err)
	}
}
`,
		// helper-hidden: the test body is clean; the leak sits two frames
		// down in a shared fixture, which is how it shipped before.
		"pkg/helper/helper_test.go": `package helper

import (
	"testing"

	"fixture.example/home/internal/paths"
)

func TestViaHelper(t *testing.T) {
	fixture(t)
}

func fixture(t *testing.T) {
	if _, err := paths.ProjectAssets("/abs/project"); err != nil {
		t.Fatal(err)
	}
}
`,
		// dot-import: bare identifiers resolve to the helpers.
		"pkg/dotimport/dot_test.go": `package dotimport

import (
	"testing"

	. "fixture.example/home/internal/paths"
)

func TestDotImport(t *testing.T) {
	if _, err := Sessions(); err != nil {
		t.Fatal(err)
	}
}
`,
		// aliased import must be followed too.
		"pkg/aliased/aliased_test.go": `package aliased

import (
	"testing"

	p "fixture.example/home/internal/paths"
)

func TestAliased(t *testing.T) {
	if _, err := p.Home(); err != nil {
		t.Fatal(err)
	}
}
`,
		// clean: pins SEEK_HOME in the test itself.
		"pkg/clean/clean_test.go": `package clean

import (
	"testing"

	"fixture.example/home/internal/paths"
)

func TestClean(t *testing.T) {
	t.Setenv("SEEK_HOME", t.TempDir())
	if _, err := paths.Home(); err != nil {
		t.Fatal(err)
	}
}
`,
		// clean-helper: the pin sits in the shared fixture — the pattern
		// this repo already uses (withSeekHome / newTestWeb).
		"pkg/cleanhelper/cleanhelper_test.go": `package cleanhelper

import (
	"testing"

	"fixture.example/home/internal/paths"
)

func TestCleanHelper(t *testing.T) {
	pinned(t)
	if _, err := paths.ProjectAssets("/abs/project"); err != nil {
		t.Fatal(err)
	}
}

func pinned(t *testing.T) {
	t.Setenv("SEEK_HOME", t.TempDir())
}
`,
		// clean via the unexported constant (paths.envHome), which is how
		// the real package's own tests spell it.
		"internal/paths/paths_test.go": `package paths

import (
	"os"
	"testing"
)

func withEnv(t *testing.T, value string) {
	prev, had := os.LookupEnv(envHome)
	_ = os.Setenv(envHome, value)
	t.Cleanup(func() {
		if had {
			_ = os.Setenv(envHome, prev)
		} else {
			_ = os.Unsetenv(envHome)
		}
	})
}

func TestDefaultNoOverride(t *testing.T) {
	withEnv(t, "")
	if _, err := Home(); err != nil {
		t.Fatal(err)
	}
}
`,
		// a production-only dir must not be walked at all.
		"docs/notes/notes_test.go": `package notes

import "testing"

func TestDocs(t *testing.T) {}
`,
	})
	return root
}

// TestGuardHomeIsolation_FlagsLeaks is the negative half: every leaking
// shape above must be reported, by name, with its package path.
func TestGuardHomeIsolation_FlagsLeaks(t *testing.T) {
	root := homeFixture(t)
	rep, err := HomeIsolationCheck(root, "fixture.example/home")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Violations) != 4 {
		t.Fatalf("got %d violations, want 4 (bare / helper-hidden / dot-import / aliased):\n  %s", len(rep.Violations), strings.Join(rep.Violations, "\n  "))
	}
	wants := []string{"TestBare", "TestViaHelper", "TestDotImport", "TestAliased"}
	for _, want := range wants {
		found := false
		for _, v := range rep.Violations {
			if strings.Contains(v, want) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("leak %s not reported:\n  %s", want, strings.Join(rep.Violations, "\n  "))
		}
	}
	for _, v := range rep.Violations {
		if !strings.Contains(v, "SEEK_HOME") {
			t.Errorf("violation %q does not name the fix (SEEK_HOME)", v)
		}
	}
}

// TestGuardHomeIsolation_AcceptsIsolatedShapes is the positive half:
// a test that pins SEEK_HOME itself, one whose shared fixture does, and
// one that pins via the unexported envHome identifier must all pass —
// false positives here would push authors to add t.Setenv to tests that
// already have isolation, or to stop using fixtures.
func TestGuardHomeIsolation_AcceptsIsolatedShapes(t *testing.T) {
	root := homeFixture(t)
	rep, err := HomeIsolationCheck(root, "fixture.example/home")
	if err != nil {
		t.Fatal(err)
	}
	for _, ok := range []string{"TestClean", "TestCleanHelper", "TestDefaultNoOverride"} {
		for _, v := range rep.Violations {
			if strings.Contains(v, ok) {
				t.Errorf("isolated test %s falsely flagged: %s", ok, v)
			}
		}
	}
}

// TestGuardHomeIsolation_FollowsAliasesAndDotImports asserts the import
// resolution half explicitly (a name-grep would miss p.paths.Home and
// would have nothing to say about the dot-import'd Sessions).
func TestGuardHomeIsolation_FollowsAliasesAndDotImports(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"go.mod": "module fixture.example/alias\n\ngo 1.21\n",
		"internal/paths/paths.go": `package paths

import "os"

func Home() (string, error) { return os.Getenv("SEEK_HOME"), nil }
`,
		"pkg/a/a_test.go": `package a

import (
	"testing"

	dotted "fixture.example/alias/internal/paths"
)

func TestDotted(t *testing.T) { _, _ = dotted.Home() }
`,
	})
	rep, err := HomeIsolationCheck(root, "fixture.example/alias")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Violations) != 1 || !strings.Contains(rep.Violations[0], "TestDotted") {
		t.Fatalf("aliased import not followed: %v", rep.Violations)
	}
}

// TestGuardHomeIsolation_BareNameWithoutImportIsNotAReach guards the
// opposite error: a test file that does NOT import internal/paths but calls
// some same-named local function (Home, Sessions, …) must not be counted as
// a home reach. Without this, a package with an unrelated `Home()` helper
// would demand a spurious SEEK_HOME pin.
func TestGuardHomeIsolation_BareNameWithoutImportIsNotAReach(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"go.mod": "module fixture.example/unrelated\n\ngo 1.21\n",
		"internal/paths/paths.go": `package paths

import "os"

func Home() (string, error) { return os.Getenv("SEEK_HOME"), nil }
`,
		"pkg/unrelated/unrelated_test.go": `package unrelated

import "testing"

func Home() string { return "not the paths helper" }

func TestUnrelated(t *testing.T) {
	if Home() == "" {
		t.Fatal("empty")
	}
}
`,
	})
	rep, err := HomeIsolationCheck(root, "fixture.example/unrelated")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Violations) != 0 {
		t.Fatalf("bare same-name call without the import was treated as a home reach: %v", rep.Violations)
	}
}

// TestGuardHomeIsolation_InternalPathsExempt pins the deliberate carve-out:
// internal/paths DEFINES Home(), so its own tests must be able to call it
// without an override (the default-resolution test).
func TestGuardHomeIsolation_InternalPathsExempt(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"go.mod": "module fixture.example/exempt\n\ngo 1.21\n",
		"internal/paths/paths.go": `package paths

import "os"

func Home() (string, error) { return os.Getenv("SEEK_HOME"), nil }
`,
		"internal/paths/paths_test.go": `package paths

import "testing"

func TestHome(t *testing.T) {
	if _, err := Home(); err != nil {
		t.Fatal(err)
	}
}
`,
	})
	rep, err := HomeIsolationCheck(root, "fixture.example/exempt")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Violations) != 0 {
		t.Fatalf("internal/paths must be exempt, got: %v", rep.Violations)
	}
}

// TestGuardHomeIsolation_SkipsNonModuleTrees guards the walk scope: docs /
// eval / scripts / testdata trees hold fixture code, not this module's
// tests. Walking them would flag fixtures nobody can fix.
func TestGuardHomeIsolation_SkipsNonModuleTrees(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"go.mod": "module fixture.example/scope\n\ngo 1.21\n",
		"internal/paths/paths.go": `package paths

import "os"

func Home() (string, error) { return os.Getenv("SEEK_HOME"), nil }
`,
		"testdata/fixture/fixture_test.go": `package fixture

import (
	"testing"

	"fixture.example/scope/internal/paths"
)

func TestFixtureTree(t *testing.T) { _, _ = paths.Home() }
`,
	})
	rep, err := HomeIsolationCheck(root, "fixture.example/scope")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Violations) != 0 {
		t.Fatalf("testdata walked: %v", rep.Violations)
	}
}

// TestGuardModulePath_LoudOnGarbage: the module line is the anchor for
// every import comparison; a missing/blank one must error rather than
// silently match nothing.
func TestGuardModulePath_LoudOnGarbage(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{"go.mod": "go 1.21\n"})
	if _, err := ModulePath(root); err == nil {
		t.Fatal("ModulePath accepted a go.mod with no module directive")
	}
	if _, err := ModulePath(filepath.Join(root, "absent")); err == nil {
		t.Fatal("ModulePath ignored a missing go.mod")
	}
}
