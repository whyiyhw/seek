//go:build darwin || linux

package bash

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/sandbox"
)

// A bash tool with WithSandbox must confine writes to the allowed dirs —
// a write outside is kernel-denied (the write that powers autopilot's
// "can't escape the repo" guarantee). Real seatbelt on macOS, real
// Landlock via the trampoline (main_test.go's TestMain) on Linux.
func TestBash_WithSandbox_ConfinesWrites(t *testing.T) {
	if !sandbox.Available() {
		t.Skip("OS sandbox unavailable on this host")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}
	root, err := os.MkdirTemp(home, ".seek-bashsb-") // outside system temp
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	allowed := filepath.Join(root, "allowed")
	denied := filepath.Join(root, "denied")
	if err := os.Mkdir(allowed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(denied, 0o755); err != nil {
		t.Fatal(err)
	}

	p, _ := permission.New(t.TempDir(), permission.PrefYolo)
	tool := New(p).WithSandbox(sandbox.Options{WritableDirs: []string{allowed}})

	// Write inside the allowed dir succeeds.
	out, err := run(t, tool, Args{Command: "echo ok > " + filepath.Join(allowed, "f")})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "exit=0") {
		t.Fatalf("allowed write should succeed: %s", out)
	}
	if _, err := os.Stat(filepath.Join(allowed, "f")); err != nil {
		t.Fatalf("allowed file not created: %v", err)
	}

	// The universal sinks stay writable — git opens /dev/null O_RDWR and
	// exited 128 under Landlock before the device rule.
	devnull, _ := run(t, tool, Args{Command: "echo x > /dev/null && exec 3<>/dev/null && echo sink-ok"})
	if !strings.Contains(devnull, "exit=0") || !strings.Contains(devnull, "sink-ok") {
		t.Fatalf("/dev/null must stay writable inside the sandbox: %s", devnull)
	}

	// Write outside is denied by the sandbox (non-zero exit, no file).
	out2, _ := run(t, tool, Args{Command: "echo no > " + filepath.Join(denied, "f")})
	if strings.Contains(out2, "exit=0") {
		t.Fatalf("write outside writable dirs should be denied: %s", out2)
	}
	if _, err := os.Stat(filepath.Join(denied, "f")); err == nil {
		t.Fatal("denied file must not exist (sandbox should block the write)")
	}
}

func TestBash_NoSandbox_Unchanged(t *testing.T) {
	// Without WithSandbox, behavior is the plain shell (regression guard).
	out, err := run(t, yolo(t), Args{Command: "echo plain"})
	if err != nil || !strings.Contains(out, "plain") {
		t.Fatalf("no-sandbox bash must be unchanged: %q err=%v", out, err)
	}
}

// TestBash_YoloSandboxGate_ConfinesYoloLane is card c_5hdekz's acceptance
// (①): with `sandbox.enabled`, a YOLO-lane bash cannot write outside its
// project root, while writes inside it still work — and flipping the
// preference out of yolo (what `sandbox.enabled` off means for this lane)
// lets the SAME command through, so the switch is provably consulted rather
// than a hardcoded boundary moved somewhere else.
//
// Real kernel enforcement, both platforms: seatbelt on macOS, Landlock via
// the re-exec trampoline on Linux (main_test.go's TestMain is the host hook).
// The forbidden path is anchored under $HOME (not the system temp dir, which
// both backends always allow) so the "denied" attempt is genuinely outside.
func TestBash_YoloSandboxGate_ConfinesYoloLane(t *testing.T) {
	if !sandbox.Available() {
		t.Skip("OS sandbox unavailable on this host")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}
	root, err := os.MkdirTemp(home, ".seek-yolosb-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })

	// proj = the project root the policy is anchored to; outside.txt sits
	// one level ABOVE it, exactly the `touch ../outside.txt` the card names.
	proj := filepath.Join(root, "proj")
	if err := os.Mkdir(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside.txt")
	inside := filepath.Join(proj, "in.txt")

	p, err := permission.New(proj, permission.PrefYolo)
	if err != nil {
		t.Fatal(err)
	}
	tool := New(p).WithSandboxGate(YoloSandboxGate(p))

	// Yolo + sandbox on: write INSIDE the project succeeds. (The assertions
	// below key off `(exit=N` and the filesystem, never off a string the
	// command itself printed — the result header echoes the command text, so
	// a sentinel word would match the echo and prove nothing.)
	out, err := run(t, tool, Args{Command: "echo ok > ./in.txt"})
	if err != nil {
		t.Fatalf("inside write must not error: %v", err)
	}
	if !strings.Contains(out, "exit=0") {
		t.Fatalf("write inside the project root must succeed under the jail:\n%s", out)
	}
	if _, err := os.Stat(inside); err != nil {
		t.Fatalf("in.txt not created inside the project root: %v", err)
	}

	// Yolo + sandbox on: write OUTSIDE the project is kernel-denied.
	if out, err := run(t, tool, Args{Command: "touch ../outside.txt"}); err != nil {
		t.Fatalf("outside touch must not error at the tool layer (a jail denial is a result, not an error): %v", err)
	} else if strings.Contains(out, "exit=0") {
		t.Fatalf("`touch ../outside.txt` must be DENIED by the yolo-lane jail:\n%s", out)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatal("outside.txt must not exist — the jail let the write through")
	}

	// Sandbox off (`"sandbox": {"enabled": false}`, or no section at all):
	// cmd/seek wires no gate, so the SAME tool shape runs unconfined and the
	// same command lands. This is the second half of the card's acceptance —
	// "关掉后两者都成功". (The LIVE-preference half of the gate, /yolo typed
	// mid-session, is pinned separately in sandboxgate_test.go.)
	ungated := New(p)
	if out, err := run(t, ungated, Args{Command: "touch ../outside.txt"}); err != nil {
		t.Fatalf("ungated touch errored: %v", err)
	} else if !strings.Contains(out, "exit=0") {
		t.Fatalf("with the gate off, `touch ../outside.txt` must succeed:\n%s", out)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("outside.txt not created after the jail was lifted: %v", err)
	}
	// ...and the inside write still works, i.e. nothing else changed shape.
	if out, err := run(t, ungated, Args{Command: "echo ok2 > ./in.txt"}); err != nil || !strings.Contains(out, "exit=0") {
		t.Fatalf("ungated inside write broke: %q err=%v", out, err)
	}
}

// TestBash_SandboxDenial_IsAttributed closes the loop that the unit
// tests in sandboxhint_test.go cannot: it drives a REAL seatbelt denial
// and asserts the resulting output carries the attribution hint.
//
// The signatures in denialSignatures() are a claim about what the kernel
// and shell actually print. Only a real denial can validate that claim —
// if macOS ever changes the errno text, this test fails and the hint
// stops silently working instead of silently lying.
func TestBash_SandboxDenial_IsAttributed(t *testing.T) {
	if !sandbox.Available() {
		t.Skip("OS sandbox unavailable on this host")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}
	root, err := os.MkdirTemp(home, ".seek-bashsb-hint-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	allowed := filepath.Join(root, "allowed")
	denied := filepath.Join(root, "denied")
	if err := os.Mkdir(allowed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(denied, 0o755); err != nil {
		t.Fatal(err)
	}

	p, _ := permission.New(t.TempDir(), permission.PrefYolo)
	tool := New(p).WithSandbox(sandbox.Options{WritableDirs: []string{allowed}})

	out, _ := run(t, tool, Args{Command: "echo no > " + filepath.Join(denied, "f")})
	if !strings.Contains(out, "[sandbox:") {
		t.Fatalf("a real seatbelt denial produced no attribution hint — the errno signature no longer matches "+
			"what the shell prints. Raw output:\n%s", out)
	}
	if !strings.Contains(out, allowed) {
		t.Errorf("hint does not name the writable directory:\n%s", out)
	}

	// And the converse: an ordinary failure inside the sandbox must NOT
	// be attributed to it.
	out2, _ := run(t, tool, Args{Command: "exit 3"})
	if strings.Contains(out2, "[sandbox:") {
		t.Errorf("an ordinary non-zero exit was blamed on the sandbox:\n%s", out2)
	}
}
