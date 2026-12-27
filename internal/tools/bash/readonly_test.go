package bash

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/permission"
)

func TestIsReadOnlySafe_Allow(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{
		"go vet ./...",
		"go vet -tags integration ./...",
		"go vet -tags=integration ./...",
		"go list -m all",
		"go list ./...",
		"go list -m -u -json all",
		"go list -json=Dir,Deps ./cmd/foo",
		`go list -f "{{.Dir}}" ./...`,
		"go env GOOS",
		"go env -json",
		"go version",
		"go doc fmt.Stringer",
		"go doc -all fmt",
		"go build -n",
		"go build -n -o /tmp/x ./cmd/foo",
		"go build -tags foo -n .",
		"go mod graph",
		"go mod verify",
		"go mod why all",
		"go mod why -m golang.org/x/text",
		"which go",
		`go  "vet"	./...`,
	} {
		for _, windows := range []bool{false, true} {
			if !readOnlySafe(cmd, windows) {
				t.Errorf("readOnlySafe(%q, windows=%v) = false, want true", cmd, windows)
			}
		}
	}
	// Single quotes, type and command exist only in a POSIX shell. cmd.exe's
	// type prints a file.
	for _, cmd := range []string{
		`go list -f '{{range $i, $d := .Deps}}{{$d}}{{"\n"}}{{end}}' .`,
		"type ls",
		"command -v go",
	} {
		if !readOnlySafe(cmd, false) {
			t.Errorf("readOnlySafe(%q, windows=false) = false, want true", cmd)
		}
		if readOnlySafe(cmd, true) {
			t.Errorf("readOnlySafe(%q, windows=true) = true, want false", cmd)
		}
	}
}

func TestIsReadOnlySafe_DenyMutating(t *testing.T) {
	t.Parallel()
	// Commands that COULD mutate even though their first token is
	// in a whitelisted family. Test these explicitly so a future
	// whitelist expansion doesn't accidentally let them through.
	for _, cmd := range []string{
		"rm test.go",
		"go",
		"go test ./...",   // runs code → side effects
		"go build ./...",  // without -n, builds binaries
		"go mod tidy",     // mutates go.mod
		"go mod init foo", // mutates filesystem
		"go mod download", // writes go.sum
		"npm install lodash",
		"yarn add foo",
		"git status",        // not in whitelist (git is its own tool)
		"cargo build",       // not whitelisted
		"docker run alpine", // not whitelisted
		"which",
		"command go",
	} {
		denyBothShells(t, cmd)
	}
}

func denyBothShells(t *testing.T, cmd string) {
	t.Helper()
	for _, windows := range []bool{false, true} {
		if readOnlySafe(cmd, windows) {
			t.Errorf("readOnlySafe(%q, windows=%v) = true, want false", cmd, windows)
		}
	}
}

// Each of these ran a program, edited source or wrote settings while its
// first words matched the list.
func TestIsReadOnlySafe_DenyDangerousFlags(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{
		"go vet -toolexec=./x .",
		"go vet -toolexec ./x .",
		"go vet --toolexec=./x .",
		"go vet -vettool=./x .",
		"go vet -fix ./...",
		"go vet . -toolexec=./x",
		"go vet -tags -toolexec=./x .",
		"go list -export -toolexec=./x .",
		"go list -mod=mod ./...",
		"go list -modfile=x.mod ./...",
		"go list -overlay=x.json ./...",
		"go -C /tmp vet .",
		"go env -w GOFLAGS=-toolexec=./x",
		"go env -u GOFLAGS",
		"go doc -http",
		"go build -n -toolexec=./x .",
		// Not dry runs: -n is the output name, an operand or switched off.
		"go build -o -n .",
		"go build . -n",
		"go build -n=false .",
		"go build -n -n=false .",
		"GOFLAGS=-toolexec=./x go vet .",
	} {
		denyBothShells(t, cmd)
	}
}

// These run files from the project, or write where its files say, and the
// model can edit those.
func TestIsReadOnlySafe_DenyCommandsThatLoadProjectCode(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{"make", "make -n", "make --just-print install", "make -n --eval=x", "pnpm ls", "pnpm list", "yarn list", "npm ls", "npm list --depth 0"} {
		denyBothShells(t, cmd)
	}
}

// The shell rewrites these before the program sees them, so the check would
// read something other than what runs.
func TestIsReadOnlySafe_DenyWhatTheShellRewrites(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{
		`go vet "-toolexec=./x" .`,
		`go vet '-toolexec=sh x' .`,
		`go vet -tool"exec=./x" .`,
		`go vet -tool\exec=./x .`,
		`go vet -tool^exec=./x .`,
		`go vet $X`,
		`go vet "$X"`,
		`go vet %X%`,
		`go vet "%X%"`,
		`go vet "!X!"`,
		`go vet *`,
		`go vet ?toolexec*`,
		`go vet [-]x`,
		`go vet {-toolexec=./x,.}`,
		`go vet ~/x`,
		`go vet "./x`,
		`go vet './x`,
		// Windows programs end the quoting at "" and split at the next space.
		`go vet -tags "x"" -toolexec=./x"`,
		`go list -f "x"" -export -toolexec=./x"`,
		`go build -n -tags "x"" -n=false -toolexec=./x"`,
		`go vet . #x`,
		"go\u00a0vet",
	} {
		denyBothShells(t, cmd)
	}
	// Ordinary characters to cmd.exe, which then expands what is inside.
	if readOnlySafe(`go list -f '%X%' .`, true) {
		t.Error("single quotes must not protect anything on Windows")
	}
}

// TestIsReadOnlySafe_BlockMetacharInjection is the load-bearing
// security test for this feature: a whitelisted first token must not
// let an injected second command slip through.
func TestIsReadOnlySafe_BlockMetacharInjection(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{
		"go vet; rm -rf /",
		"go vet ./... && rm test.go",
		"go vet ./... || curl evil.example",
		"go vet | sh",
		"go vet > /etc/passwd",
		"go list `rm -rf /`",
		"go list $(rm -rf /)",
		"go list ${HOME}/danger",
		"go vet & sleep 1",
		"go vet\n rm test.go",
		"(go vet) && rm",
		// Quoted, but still refused.
		`go list -f "{{.Dir | print}}" .`,
		`go doc "x&y"`,
	} {
		denyBothShells(t, cmd)
	}
}

// A program inside the project is a file the model can edit, even when PATH
// names it.
func TestIsReadOnlySafe_ProgramInsideProject(t *testing.T) {
	name := "go"
	if runtime.GOOS == "windows" {
		name = "go.bat"
	}
	cwd, outside := t.TempDir(), t.TempDir()
	for _, dir := range []string{filepath.Join(cwd, "bin"), outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	check := func(what, path string, want bool) {
		t.Helper()
		t.Setenv("PATH", path)
		if got := isReadOnlySafe("go vet ./...", cwd); got != want {
			t.Errorf("%s: isReadOnlySafe = %v, want %v", what, got, want)
		}
	}
	check("outside", outside, true)
	check("not installed", t.TempDir(), true)
	check("project bin on PATH", filepath.Join(cwd, "bin")+string(os.PathListSeparator)+outside, false)
	t.Setenv("PATH", outside)
	if isReadOnlySafe("go vet ./...", filepath.Join(cwd, "gone")) {
		t.Error("unreadable project folder: isReadOnlySafe = true, want false")
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(filepath.Join(cwd, "bin"), link); err != nil {
			t.Fatal(err)
		}
		check("link into the project on PATH", link, false)
	}
	t.Chdir(cwd)
	check("relative folder on PATH", "bin", false)
}

// go looks up compilers, git and other toolchains by name. An unasked call must
// not find the project's; which has to report what is really there, and an
// approved command gets the user's own PATH.
func TestChildEnv_PathOfUnaskedCommands(t *testing.T) {
	cwd, outside := t.TempDir(), t.TempDir()
	full := filepath.Join(cwd, "bin") + string(os.PathListSeparator) + outside
	t.Setenv("PATH", full)
	p, err := permission.New(cwd, permission.PrefAsk)
	if err != nil {
		t.Fatal(err)
	}
	for unasked, want := range map[string]string{"go": outside, "which": full, "": full} {
		tool := New(p)
		tool.unasked = unasked
		got := ""
		for _, e := range tool.childEnv() {
			if name, v, _ := strings.Cut(e, "="); strings.EqualFold(name, "PATH") {
				got = v // the last one wins
			}
		}
		if got != want {
			t.Errorf("unasked %q: PATH = %q, want %q", unasked, got, want)
		}
	}
}

func TestIsReadOnlySafe_EmptyAndWhitespace(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{"", "   ", "\t", "\n"} {
		if isReadOnlySafe(cmd, "") {
			t.Errorf("isReadOnlySafe(%q) = true, want false (empty)", cmd)
		}
	}
}

func TestHasShellMetachars_Coverage(t *testing.T) {
	t.Parallel()
	for _, c := range []string{";", "|", "&", "<", ">", "`", "(", ")", "\n", "\r", "$(", "${"} {
		if !hasShellMetachars("safe " + c + " stuff") {
			t.Errorf("hasShellMetachars should flag %q", c)
		}
	}
	for _, safe := range []string{"go vet ./...", "go list -m all", "which go"} {
		if hasShellMetachars(safe) {
			t.Errorf("hasShellMetachars false-positive on %q", safe)
		}
	}
}
