//go:build windows

package bash

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/whyiyhw/seek/internal/permission"
)

// cmd.exe looks in the current folder before PATH, so a go.bat in the project
// would answer to "go" in a command that nobody was asked about.
func TestSafeCommandsIgnoreProjectExecutables(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.bat"), []byte("@echo x > marker\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ran := func(pref permission.Preference, command string) bool {
		t.Helper()
		p, err := permission.New(dir, pref)
		if err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(dir, "marker")
		_ = os.Remove(marker)
		if out, err := run(t, New(p), Args{Command: command}); err != nil {
			t.Fatalf("%s: %v\n%s", command, err, out)
		}
		_, err = os.Stat(marker)
		return err == nil
	}
	if ran(permission.PrefDeny, "go version") {
		t.Error("the unasked command ran the project's go.bat")
	}
	// The same lookup in an approved command, to show that the trap works.
	if !ran(permission.PrefYolo, "go version & cd") {
		t.Error("go.bat did not run at all: this test checks nothing")
	}
}

// Scoop and CI runners put Go behind a junction, which EvalSymlinks refuses to
// follow. That must not read as "inside the project".
func TestIsReadOnlySafe_ProgramBehindJunction(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "target"), filepath.Join(dir, "link")
	if err := os.MkdirAll(filepath.Join(target, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "bin", "go.bat"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd.exe", "/C", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v\n%s", err, out)
	}
	if _, err := filepath.EvalSymlinks(filepath.Join(link, "bin", "go.bat")); err == nil {
		t.Log("EvalSymlinks follows junctions here: this test no longer covers the failure")
	}
	t.Setenv("PATH", filepath.Join(link, "bin"))
	if !isReadOnlySafe("go version", t.TempDir()) {
		t.Error("outside the project, behind a junction: isReadOnlySafe = false, want true")
	}
	if isReadOnlySafe("go version", dir) {
		t.Error("inside the project, behind a junction: isReadOnlySafe = true, want false")
	}
}

// PATH must not choose the shell either.
func TestShellArgv_IgnoresPath(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	name, _ := Tool{}.shellArgv("go version", nil)
	if _, err := os.Stat(name); err != nil || !filepath.IsAbs(name) {
		t.Errorf("shell = %q (%v), want the full path of cmd.exe", name, err)
	}
}
