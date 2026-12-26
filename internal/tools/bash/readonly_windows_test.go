//go:build windows

package bash

import (
	"os"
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
