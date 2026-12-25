package main

// project-md scope, end to end: what the agent actually receives when
// AGENTS.md files sit in several places around the working directory.
// The unit tests in internal/projectmd pin the discovery rule; these
// prove the wiring (main.go) honours it — including the startup line
// that tells a user their ~/AGENTS.md is out of scope, and the fact
// that no home-level file ever reaches the system prompt.
//
// These cases are also the subject of scripts/projectmd-scope-mutation-test.sh:
// that script rebuilds the PRE-FIX loader and wiring and asserts the two
// boundary cases go red while the RepoRootFileWins control stays green, so
// "this test would have caught the regression" is checked mechanically
// instead of once by hand. Change a test name or a fixture here and that
// script's expected-fail list must change with it.

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// projectMDE2EEnv is the child environment for these cases: the fixture home
// in every variable that can name a home, plus the credentials/unattended
// switches they need. Split out from runSeekFromHome so home_env_test.go can
// assert the Windows rule (USERPROFILE, not HOME, is what os.UserHomeDir reads)
// without spawning a binary — the nightly run 51686240035 failed exactly there
// on Windows (card c_vbjp3z).
func projectMDE2EEnv(home string) []string {
	return append(os.Environ(),
		"SEEK_HOME="+home,
		"HOME="+home,
		// os.UserHomeDir reads %USERPROFILE% on Windows and ignores HOME, so
		// HOME alone left the child resolving its home to the runner's real
		// machine home — the projectmd walk then never recognised the fixture
		// as a boundary and a home-level AGENTS.md reached the prompt.
		"USERPROFILE="+home,
		"OPENAI_API_KEY=e2e-key",
		"OPENCODE_API_KEY=",
		"SEEK_NO_WEBFETCH=1",
		"SEEK_NO_WEBSEARCH=1",
		"SEEK_AUTO_DISTILL=0",
		"SEEK_AUTO_DREAM=0",
	)
}

// runSeekFromHome runs seek with HOME (and SEEK_HOME) pointed at home
// while the working directory is cwd — the one arrangement
// runSeekPlain cannot express (it pins HOME == workDir).
func runSeekFromHome(t *testing.T, backendURL, home, cwd string) (stdout, stderr string, exitCode int) {
	t.Helper()
	bin := buildSeekBin(t)
	cmd := exec.Command(bin,
		"-p", "hi",
		"--provider", "compatible",
		"--base-url", backendURL+"/v1/chat/completions",
		"--provider-name", "E2E",
		"--model", "e2e-model",
		"--no-save",
		"--no-cron-tick",
	)
	cmd.Dir = cwd
	cmd.Env = projectMDE2EEnv(home)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run seek: %v\nstderr:\n%s", err, errBuf.String())
	}
	return outBuf.String(), errBuf.String(), code
}

func TestProjectMDE2E_RepoRootFileWins(t *testing.T) {
	// cwd is a subdirectory of a working tree; the prompt must carry the
	// repo root's file, exactly as the documented "start at the root or
	// in a subdir, same result" promise says.
	home := t.TempDir()
	repo := filepath.Join(home, "code", "app")
	sub := filepath.Join(repo, "src", "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte("# repo rules\n\n- run the tests\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	b := newE2EBackend(t)
	_, stderr, code := runSeekFromHome(t, b.srv.URL, home, sub)
	if code != 0 {
		t.Fatalf("exit = %d\nstderr:\n%s", code, stderr)
	}
	sp := systemPrompt(t, b.firstBody(t))
	if !strings.Contains(sp, "# Project instructions") || !strings.Contains(sp, "run the tests") {
		t.Errorf("repo root's AGENTS.md missing from the prompt:\n%s", tail(sp, 400))
	}
	if !strings.Contains(sp, filepath.Join(repo, "AGENTS.md")) {
		t.Errorf("prompt does not label the repo root path:\n%s", tail(sp, 400))
	}
}

func TestProjectMDE2E_HomeFileNeverReachesThePrompt(t *testing.T) {
	// ~/AGENTS.md with cwd one level below it: out of scope, announced,
	// and absent from the prompt. This is the case that used to inject a
	// machine-wide instruction file with nobody noticing.
	home := t.TempDir()
	work := filepath.Join(home, "notes")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	homeMD := filepath.Join(home, "AGENTS.md")
	if err := os.WriteFile(homeMD, []byte("# HOME-ONLY-MARKER\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	b := newE2EBackend(t)
	_, stderr, code := runSeekFromHome(t, b.srv.URL, home, work)
	if code != 0 {
		t.Fatalf("exit = %d\nstderr:\n%s", code, stderr)
	}
	sp := systemPrompt(t, b.firstBody(t))
	if strings.Contains(sp, "HOME-ONLY-MARKER") || strings.Contains(sp, "# Project instructions") {
		t.Errorf("home-level AGENTS.md leaked into the prompt:\n%s", tail(sp, 400))
	}
	if !strings.Contains(stderr, "project-md: ignoring") || !strings.Contains(stderr, homeMD) {
		t.Errorf("startup did not report the refused file; stderr:\n%s", stderr)
	}
	if !strings.Contains(stderr, "soul.md") {
		t.Errorf("refusal does not point at soul.md; stderr:\n%s", stderr)
	}
}

func TestProjectMDE2E_SiblingRepoFileStaysOut(t *testing.T) {
	// ~/code/AGENTS.md belongs to whatever lives in ~/code. A repo
	// beside it must not inherit those rules.
	home := t.TempDir()
	code := filepath.Join(home, "code")
	repo := filepath.Join(code, "app")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(code, "AGENTS.md"), []byte("# SIBLING-MARKER\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	b := newE2EBackend(t)
	_, stderr, code0 := runSeekFromHome(t, b.srv.URL, home, repo)
	if code0 != 0 {
		t.Fatalf("exit = %d\nstderr:\n%s", code0, stderr)
	}
	sp := systemPrompt(t, b.firstBody(t))
	if strings.Contains(sp, "SIBLING-MARKER") || strings.Contains(sp, "# Project instructions") {
		t.Errorf("a parent directory's AGENTS.md crossed the repo root:\n%s", tail(sp, 400))
	}
}

// tail returns the last n bytes of s, for readable failure output.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}
