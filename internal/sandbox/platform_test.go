package sandbox

import (
	"runtime"
	"testing"
)

// TestPlatformCoverage states, on EVERY platform, what this build can and
// cannot confine — and skips LOUDLY where it can't (card c_5hdekz acceptance
// ②: "Windows 明确 skip 且日志说明").
//
// Why a cross-platform file instead of a `//go:build windows` one: the two
// real confinement tests live behind `//go:build darwin || linux` tags, so on
// Windows they do not merely skip, they do not exist — a reader of `go test
// ./...` output sees nothing at all about the sandbox and cannot tell
// "unsupported here" from "untested everywhere". This test has no build tag,
// so the exclusion is visible in the run itself, with the reason attached.
//
// It makes no claim that a backend IS present: on Linux the probe depends on
// the kernel (and on whether the container's seccomp policy lets
// landlock_create_ruleset through), so an unavailable backend is reported, not
// failed. What it DOES pin is that a supported platform is not accidentally
// wired shut — the shape a "silently unsupported" regression would take.
func TestPlatformCoverage(t *testing.T) {
	switch runtime.GOOS {
	case "darwin":
		if !Available() {
			t.Fatalf("darwin: /usr/bin/sandbox-exec is missing — seatbelt confinement is unavailable on this host")
		}
		t.Log("darwin: seatbelt (sandbox-exec) available; confinement is exercised by sandbox_darwin_test.go and internal/tools/bash/sandbox_test.go")
	case "linux":
		if !Available() {
			t.Skipf("linux: Landlock unavailable — the trampoline fails closed, so the confinement tests skip too (needs kernel >= 5.13 with Landlock enabled and a seccomp policy that allows landlock_create_ruleset)")
		}
		t.Log("linux: Landlock available; confinement is exercised through the re-exec trampoline (sandbox_linux_test.go, internal/tools/bash/sandbox_test.go)")
	default:
		// Windows, *BSD, anything else: no kernel primitive seek can use.
		// Skip with the reason spelled out rather than silently not running.
		t.Skipf("%s: no OS sandbox backend (Windows has no seatbelt/Landlock equivalent, *BSD none either) — sandbox.Available() is false, `sandbox.enabled` therefore fails startup (failIfUnavailable), and autopilot subagents fall back to worktree logical isolation. Confinement behaviour is UNVERIFIED on this platform by design", runtime.GOOS)
	}
}

// TestUnsupportedPlatformArgvIsIdentity pins the other half of "no backend":
// Argv must hand back the command unchanged, never fabricate a wrapper that
// silently does nothing (which a caller would reasonably read as "confined").
func TestUnsupportedPlatformArgvIsIdentity(t *testing.T) {
	if Available() {
		t.Skip("host has a backend; identity-argv is the unsupported-platform contract")
	}
	name, args := Argv(Options{WritableDirs: []string{t.TempDir()}}, "echo", "hi")
	if name != "echo" || len(args) != 1 || args[0] != "hi" {
		t.Fatalf("Argv on a backend-less host must not alter the command: %q %v", name, args)
	}
}
