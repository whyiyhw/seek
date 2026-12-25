package main

// home_env_test.go — the home-honesty guard for e2e child processes
// (card c_vbjp3z).
//
// The Windows nightly failed TestProjectMDE2E_HomeFileNeverReachesThePrompt
// on main a9e57ff2: the test built a fake home, pointed HOME/SEEK_HOME at
// it, and asserted a home-level AGENTS.md stays out of the prompt. On
// Windows that file DID reach the prompt — internal/projectmd resolves the
// home with os.UserHomeDir(), which reads %USERPROFILE% and ignores %HOME%
// entirely, so the walk compared itself against the runner's REAL home and
// never saw the fixture as a boundary.
//
// The invariant pinned here: when a child is told "this is your home",
// EVERY variable that can answer "where is home" must carry that value —
// including ones this host's os.UserHomeDir happens not to read. Setting
// only HOME is a silent no-op on Windows, and setting only USERPROFILE is
// one on POSIX; the builder must set both, so the rule holds wherever CI
// happens to run.
//
// That is also why the assertion is NOT gated on runtime.GOOS: a
// Windows-only branch can only fail on the runner, and the failure then
// costs a night to find. Asserting on the env SLICE keeps this honest on
// any host.

import (
	"runtime"
	"strings"
	"testing"
)

// envValue returns the value a child would see for key: the LAST
// occurrence wins, exactly as exec.Cmd treats a duplicated key.
func envValue(env []string, key string) (string, bool) {
	val, found := "", false
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			val, found = v, true
		}
	}
	return val, found
}

// TestEnvValueLaterWins documents the helper's own contract: exec.Cmd lets a
// later duplicate override an earlier one, which is exactly how the fix works
// (ambient env first, fixture pairs appended after). Without this, "the
// override is in the slice" could be true while the child still saw the
// ambient value.
func TestEnvValueLaterWins(t *testing.T) {
	env := []string{"K=ambient", "K=fixture"}
	if got, _ := envValue(env, "K"); got != "fixture" {
		t.Errorf("envValue = %q, want the last occurrence (fixture): a duplicated key is last-wins for exec.Cmd", got)
	}
}

// TestFreshHomeEnv_HomeIsCoherent: freshHomeEnv's promise is "this child
// starts at a brand-new home". Any variable that can answer "where is home"
// and still points at the developer's machine makes that promise false.
func TestFreshHomeEnv_HomeIsCoherent(t *testing.T) {
	const home = "/tmp/fixture-home" // a literal: platform-agnostic spelling
	env := freshHomeEnv(home)

	// HOME is what os.UserHomeDir reads on POSIX; SEEK_HOME is seek's own
	// override. USERPROFILE is what os.UserHomeDir reads on Windows — set it
	// unconditionally so the rule is testable on any host (see the file
	// comment). A future platform with a third spelling belongs in this list.
	for _, key := range []string{"SEEK_HOME", "HOME", "USERPROFILE"} {
		got, ok := envValue(env, key)
		if !ok {
			t.Errorf("%s is absent from a child told home=%q — on a platform whose os.UserHomeDir reads %s, that child lands in the real home", key, home, key)
			continue
		}
		if got != home {
			t.Errorf("%s = %q, want %q — a child cannot be told \"this is home\" while %s says otherwise", key, got, home, key)
		}
	}
}

// TestProjectMDE2EEnv_HomeIsCoherent is the same guard for the helper the
// nightly went through. It reads the env the helper BUILDS rather than
// spawning the binary, so it asserts the Windows rule from any host.
func TestProjectMDE2EEnv_HomeIsCoherent(t *testing.T) {
	const home = "/tmp/fixture-home"
	env := projectMDE2EEnv(home)

	for _, key := range []string{"SEEK_HOME", "HOME", "USERPROFILE"} {
		got, ok := envValue(env, key)
		if !ok {
			t.Errorf("%s absent from the child env — run 51686240035 failed on exactly this: HOME alone does not name a home on Windows", key)
			continue
		}
		if got != home {
			t.Errorf("%s = %q, want %q — the child would resolve its home to the developer's machine, not the fixture", key, got, home)
		}
	}
	if runtime.GOOS == "windows" {
		// On Windows the binary's projectmd walk depends on USERPROFILE and
		// nothing else; make the platform's stake explicit in the failure
		// text rather than only in a comment.
		if got, _ := envValue(env, "USERPROFILE"); got != home {
			t.Fatalf("on Windows this env would put the child in %q instead of the fixture", got)
		}
	}
}
