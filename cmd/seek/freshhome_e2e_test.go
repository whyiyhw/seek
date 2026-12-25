package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// freshhome_e2e_test.go — "开箱即用" as a machine-checked invariant.
//
// A fresh install is a brand-new ~/.seek (or none at all), pointed at a
// directory that has never stored memory. That is the state every
// `go install` / download-tarball user starts in, and nothing in the
// repo asserted it: eval/cases has no fresh-install case and
// internal/guards has no zero-config guard, so the only thing exercising
// it was a human typing commands (2026-12: `seek memory list` in a new
// directory was a nil-pointer SIGSEGV — see docs/pitfalls).
//
// The bar is the one SQLite sets for itself: an empty database is a
// normal state, not a crash. Two assertions, both against the REAL
// binary (a unit test on memorycli would not have caught the wiring):
//
//	① every read-only verb exits 0 with a human sentence, on an empty
//	   HOME and in a directory with no project memory;
//	② a headless launch with no credential fails with a message that
//	   names something the user can actually RUN — the first-run wizard
//	   never fires off a TUI launch, so "run seek once to use the setup
//	   wizard" pointed scripts at a prompt that could not appear.
//
// Hermetic: SEEK_HOME and HOME are both t.TempDir(), and the ambient
// provider keys are cleared so the host's own credentials can't make a
// lane silently available.

// freshHomeEnv is the child environment for a first-run simulation:
// every provider env var blanked, both home roots inside a temp dir,
// ambient/unattended lanes switched off.
func freshHomeEnv(home string) []string {
	env := []string{
		"SEEK_HOME=" + home,
		"HOME=" + home,
		"PATH=" + os.Getenv("PATH"),
		// Blank every credential so a developer's shell cannot supply the
		// lane this test is asserting is missing.
		"DEEPSEEK_API_KEY=",
		"ANTHROPIC_API_KEY=",
		"OPENAI_API_KEY=",
		"GEMINI_API_KEY=",
		"GLM_API_KEY=",
		"OPENCODE_API_KEY=",
		"OPENDESIGN_API_KEY=",
		"SEEK_EVAL_API_KEY=",
		// Unattended lanes off: no cron tick, no webfetch/search, no
		// distill/dream side work, no upgrade check.
		"SEEK_NO_WEBFETCH=1",
		"SEEK_NO_WEBSEARCH=1",
		"SEEK_AUTO_DISTILL=0",
		"SEEK_AUTO_DREAM=0",
		"SEEK_NO_UPGRADE_CHECK=1",
		// os.UserHomeDir reads %USERPROFILE% on Windows and ignores HOME.
		// Set on EVERY platform: harmless on POSIX (which reads $HOME), and
		// it lets home_env_test.go pin the invariant on any host instead of
		// only on the runner that happens to be Windows (card c_vbjp3z).
		// Passing the host's USERPROFILE through instead — the pre-fix shape
		// — silently put a "fresh home" child in the developer's real home.
		"USERPROFILE=" + home,
	}
	if runtime.GOOS == "windows" {
		// cmd.exe cannot start without SystemRoot/SystemDrive in a
		// scrubbed environment.
		for _, k := range []string{"SystemRoot", "SystemDrive", "TEMP", "TMP", "ComSpec"} {
			if v := os.Getenv(k); v != "" {
				env = append(env, k+"="+v)
			}
		}
		// USERPROFILE is already the fixture home above (set on every
		// platform), so the cmd.exe essentials are all that is left to pass
		// through.
	}
	return env
}

// runFresh invokes the real binary with a fresh-HOME environment and the
// given args, from workDir (itself a temp dir with no project memory).
func runFresh(t *testing.T, workDir string, args ...string) (stdout, stderr string, exitCode int) {
	t.Helper()
	bin := buildSeekBin(t)
	home := t.TempDir()
	cmd := exec.Command(bin, args...)
	cmd.Dir = workDir
	cmd.Env = freshHomeEnv(home)
	var out, errBuf strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("run %v: %v", args, err)
		}
	}
	if strings.Contains(errBuf.String(), "panic:") || strings.Contains(out.String(), "panic:") {
		t.Errorf("seek %s panicked on a fresh install:\nstdout:\n%s\nstderr:\n%s",
			strings.Join(args, " "), out.String(), errBuf.String())
	}
	return out.String(), errBuf.String(), code
}

// TestFreshHome_ReadOnlyVerbs asserts ①: every read-only verb answers
// with a sentence instead of crashing.
func TestFreshHome_ReadOnlyVerbs(t *testing.T) {
	if runtime.GOOS == "windows" {
		// The binary is built for the host; Windows CI already exercises
		// the same code paths through the other cmd/seek e2e tests, and a
		// scrubbed cmd.exe environment is its own source of flakiness.
		t.Skip("fresh-HOME env scrubbing is POSIX-shaped")
	}
	// Cases that must never panic; each carries the phrase that proves
	// the verb reached its "nothing here yet" branch rather than merely
	// exiting early on a parse error.
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"memory", "list"}, "no memory entries"},
		{[]string{"memory", "list", "--all"}, "no memory entries"},
		{[]string{"memory", "list", "--archived"}, "no archived entries"},
		{[]string{"memory", "search", "anything"}, "no entries matching"},
		{[]string{"memory", "show", "anything"}, "not found"},
		{[]string{"memory", "archive", "anything"}, "not found"},
		{[]string{"-list"}, "no saved sessions"},
		{[]string{"skill", "list"}, ""},
		{[]string{"agents", "list"}, ""},
		{[]string{"keys", "list"}, ""},
		{[]string{"hooks", "list"}, ""},
		{[]string{"cron", "list"}, ""},
		{[]string{"worktree", "list"}, ""},
		{[]string{"auth"}, "Authentication status"},
	}
	workDir := t.TempDir()
	for _, c := range cases {
		stdout, stderr, code := runFresh(t, workDir, c.args...)
		if code != 0 {
			t.Errorf("seek %s on a fresh install: exit %d (want 0)\nstdout:\n%s\nstderr:\n%s",
				strings.Join(c.args, " "), code, stdout, stderr)
		}
		if c.want != "" && !strings.Contains(stdout+stderr, c.want) {
			t.Errorf("seek %s: output lacks %q\nstdout:\n%s\nstderr:\n%s",
				strings.Join(c.args, " "), c.want, stdout, stderr)
		}
		if strings.Contains(stderr, "nil pointer") || strings.Contains(stderr, "SIGSEGV") {
			t.Errorf("seek %s: nil dereference\nstderr:\n%s", strings.Join(c.args, " "), stderr)
		}
	}
}

// TestFreshHome_ReadVerbsWriteNothing asserts the other half of
// "read-only": a fresh ~/.seek must not gain a project directory (or a
// .seek/project-id pointer) just because someone listed memory.
func TestFreshHome_ReadVerbsWriteNothing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fresh-HOME env scrubbing is POSIX-shaped")
	}
	workDir := t.TempDir()
	for _, args := range [][]string{
		{"memory", "list"},
		{"memory", "search", "x"},
		{"memory", "show", "x"},
	} {
		if _, stderr, code := runFresh(t, workDir, args...); code != 0 {
			t.Fatalf("seek %s: exit %d\n%s", strings.Join(args, " "), code, stderr)
		}
	}
	if _, err := os.Stat(filepath.Join(workDir, ".seek", "project-id")); err == nil {
		t.Error("a read-only memory verb wrote .seek/project-id into the working directory")
	}
}

// TestFreshHome_NoKeyErrorIsActionable asserts ②: the missing-credential
// error must name a command that works on every launch shape. The wizard
// is TUI-only and requires no key for ANY lane, so it is not an answer a
// headless launch can act on.
func TestFreshHome_NoKeyErrorIsActionable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fresh-HOME env scrubbing is POSIX-shaped")
	}
	workDir := t.TempDir()
	stdout, stderr, code := runFresh(t, workDir, "-p", "hi")
	if code == 0 {
		t.Fatalf("a headless launch with no credential succeeded\nstdout:\n%s", stdout)
	}
	msg := stderr + stdout
	if !strings.Contains(msg, "no DeepSeek API key") {
		t.Fatalf("missing-credential error lost its wire-format prefix:\n%s", msg)
	}
	// Actionable = one of the two routes a script can actually take.
	if !strings.Contains(msg, "DEEPSEEK_API_KEY") && !strings.Contains(msg, "seek auth") {
		t.Errorf("missing-credential error names no actionable route (env var or `seek auth`):\n%s", msg)
	}
	if strings.Contains(msg, "setup wizard") {
		t.Errorf("missing-credential error points at the first-run wizard, which never fires off a TUI launch:\n%s", msg)
	}
}
