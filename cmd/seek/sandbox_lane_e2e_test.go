package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/sandbox"
)

// runSandboxLaneChild runs one print-mode turn whose fake backend asks the
// model for exactly one bash command, with cmd.Dir = proj (so the jail's
// writable root and `../` both have the meaning the card assumes).
func runSandboxLaneChild(t *testing.T, backendURL, root, proj string) (stdout, stderr string, code int) {
	t.Helper()
	bin := buildSeekBin(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin,
		"-p", "run the probe",
		"--yolo",
		"--provider", "compatible",
		"--base-url", backendURL+"/v1/chat/completions",
		"--provider-name", "E2E",
		"--model", "e2e-model",
		"--no-cron-tick",
		"--no-project-md",
		"--no-save",
	)
	cmd.Dir = proj
	// A curated env, not os.Environ(): an ambient credential or SEEK_* knob
	// in the developer's shell must not shape what this child does.
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + root,
		"SEEK_HOME=" + root,
		"OPENAI_API_KEY=e2e-key",
		"SEEK_NO_WEBFETCH=1",
		"SEEK_NO_WEBSEARCH=1",
		"SEEK_AUTO_DISTILL=0",
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	code = 0
	var exitErr *exec.ExitError
	if err != nil {
		var ok bool
		if exitErr, ok = err.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else {
			t.Fatalf("run seek: %v\nstderr:\n%s", err, errBuf.String())
		}
	}
	return outBuf.String(), errBuf.String(), code
}

// The fixture lives under the real $HOME: the jail always allows the system
// temp dir, so under TMPDIR `../` would prove nothing.
func sandboxLaneFixture(t *testing.T, configBody string) (root, proj string) {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}
	root, err = os.MkdirTemp(home, ".seek-sbe2e-")
	if err != nil {
		t.Skipf("cannot create fixture root under home: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	proj = filepath.Join(root, "proj")
	if err := os.Mkdir(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config.json"), []byte(configBody), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, proj
}

// Sandbox ON: the yolo lane's write outside the project root is kernel-
// denied, while the write inside it lands. This is the behaviour the config
// flip promises — no probe of the resolver can show it reaches the tool.
func TestSandboxLaneE2E_EnabledConfinesYoloBash(t *testing.T) {
	if !sandbox.Available() {
		t.Skip("OS sandbox unavailable on this host")
	}
	root, proj := sandboxLaneFixture(t, `{"sandbox": {"enabled": true}}`)

	// Inside: succeeds.
	b := newOneShotBashBackend(t, "echo ok > ./in.txt")
	stdout, stderr, code := runSandboxLaneChild(t, b.srv.URL, root, proj)
	if code != 0 {
		t.Fatalf("inside-write run exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(proj, "in.txt")); err != nil {
		t.Fatalf("`echo ok > ./in.txt` must succeed inside the jail: %v\nstderr:\n%s", err, stderr)
	}

	// Outside: denied, and the file must not appear.
	b2 := newOneShotBashBackend(t, "touch ../outside.txt")
	stdout, stderr, code = runSandboxLaneChild(t, b2.srv.URL, root, proj)
	if code != 0 {
		t.Fatalf("outside-touch run exit = %d, want 0 (a jail denial is a tool result, not a crash)\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(root, "outside.txt")); err == nil {
		t.Fatalf("`touch ../outside.txt` must be denied with sandbox.enabled — the file exists\nstderr:\n%s", stderr)
	}
}

// Sandbox OFF (no section at all — the shipped posture of every existing
// config): the SAME two commands both succeed, i.e. this card changed nothing
// for users who never opted in.
func TestSandboxLaneE2E_DisabledLeavesYoloBashOpen(t *testing.T) {
	root, proj := sandboxLaneFixture(t, `{}`)

	b := newOneShotBashBackend(t, "touch ../outside.txt")
	stdout, stderr, code := runSandboxLaneChild(t, b.srv.URL, root, proj)
	if code != 0 {
		t.Fatalf("outside-touch run exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(root, "outside.txt")); err != nil {
		t.Fatalf("without the sandbox section `touch ../outside.txt` must succeed: %v\nstderr:\n%s", err, stderr)
	}

	b2 := newOneShotBashBackend(t, "echo ok > ./in.txt")
	stdout, stderr, code = runSandboxLaneChild(t, b2.srv.URL, root, proj)
	if code != 0 {
		t.Fatalf("inside-write run exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(proj, "in.txt")); err != nil {
		t.Fatalf("`echo ok > ./in.txt` must succeed: %v\nstderr:\n%s", err, stderr)
	}
}

func TestSandboxLaneE2E_FailIfUnavailable(t *testing.T) {
	if sandbox.Available() {
		t.Skip("this host HAS a sandbox backend; the failIfUnavailable arm is proven in TestResolveSandboxGate_FailIfUnavailable")
	}
	root, proj := sandboxLaneFixture(t, `{"sandbox": {"enabled": true}}`)
	b := newOneShotBashBackend(t, "echo hi")
	stdout, stderr, code := runSandboxLaneChild(t, b.srv.URL, root, proj)
	if code == 0 {
		t.Fatalf("sandbox.enabled without a backend must fail startup\nstdout:\n%s", stdout)
	}
	if !strings.Contains(stderr, "sandbox.enabled") {
		t.Fatalf("refusal must name the switch:\n%s", stderr)
	}
	if n := b.n; n != 0 {
		t.Fatalf("backend saw %d requests — the refusal must land before any provider call", n)
	}
}
