package worktreecli

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestRun_NoArgsPrintsHelp(t *testing.T) {
	var out bytes.Buffer
	if err := Run(nil, &out, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	for _, frag := range []string{"seek worktree", "list", "gc", "--older-than"} {
		if !strings.Contains(out.String(), frag) {
			t.Errorf("help missing %q in:\n%s", frag, out.String())
		}
	}
}

func TestRun_UnknownVerb(t *testing.T) {
	err := Run([]string{"bogus"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil {
		t.Fatal("expected error for unknown verb")
	}
	if !strings.Contains(err.Error(), "bogus") {
		t.Errorf("error should name the bad verb: %v", err)
	}
	if !strings.Contains(err.Error(), "help") {
		t.Errorf("error should point at help: %v", err)
	}
}

func TestRun_HelpAliases(t *testing.T) {
	for _, arg := range []string{"help", "--help", "-h"} {
		var out bytes.Buffer
		if err := Run([]string{arg}, &out, &bytes.Buffer{}); err != nil {
			t.Errorf("Run(%q) returned error: %v", arg, err)
		}
		if !strings.Contains(out.String(), "seek worktree") {
			t.Errorf("Run(%q) help output empty:\n%s", arg, out.String())
		}
	}
}

// TestGC_BadDurationArg: --older-than expects a Go time.Duration
// literal; garbage should fail at parse, not exec something
// unsafe with a zero duration.
func TestGC_BadDurationArg(t *testing.T) {
	var stderr bytes.Buffer
	err := Run([]string{"gc", "--older-than", "forever"}, &bytes.Buffer{}, &stderr)
	if err == nil {
		t.Fatal("expected error for bad duration")
	}
}

// Uses the real git binary: a fake runner would be testing the fake.
func TestList_NonGitDirAnswersNone(t *testing.T) {
	t.Setenv("SEEK_HOME", t.TempDir())
	dir := t.TempDir()

	gwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(gwd) }()

	var out, errBuf bytes.Buffer
	if err := Run([]string{"list"}, &out, &errBuf); err != nil {
		t.Fatalf("worktree list in a non-git dir returned an error: %v\nstderr:\n%s", err, errBuf.String())
	}
	if !strings.Contains(out.String(), "no seek-managed worktrees") {
		t.Errorf("expected a 'none' answer, got:\n%s", out.String())
	}
	if strings.Contains(errBuf.String(), "not a git repository") {
		t.Errorf("git's error leaked to stderr:\n%s", errBuf.String())
	}
}
