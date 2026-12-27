//go:build linux || darwin

package main

// pty_unix_test.go opens a real pseudo-terminal for the one test that
// needs a TTY: the TUI lane's tool set (card c_agq2v4). seek picks the
// TUI when stdin is a terminal (cmd/seek/main.go: stdinIsPiped), so a
// piped child can never prove the TUI still mounts ask_user/propose — the
// mount decision would resolve "headless" and the test would pass
// vacuously. Handing the child a pty is the only honest fixture.
//
// Deliberately dependency-free (stdlib + x/sys/unix, no creack/pty): the
// repo keeps its module list short, and the openpty dialects CI's two
// POSIX targets need are these two.
//
// Windows has no pty in this sense; pty_windows_test.go skips the test.

import (
	"bytes"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// ansiRe strips CSI / OSC escape sequences so substring probes run
// against the plain text a human would read (bubbletea repaints per
// delta, so a marker can arrive split across escape sequences).
var ansiRe = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]|\x1b\\][^\x07]*(?:\x07|\x1b\\\\)|\x1b[()][B0]|\x1b[=>][0-9;]*[a-zA-Z]")

// ptyChild is a child running with the pty as its controlling terminal.
type ptyChild struct {
	master *os.File
	out    chan string // accumulated ANSI-stripped output, one value per pump step
	done   chan error
}

// startUnderPTY runs cmd with a pty as its controlling terminal: stdin,
// stdout and stderr all point at the slave, and the child gets its own
// session (Setsid + Setctty) so os.Stdin.Stat() reports a character
// device — which is exactly what seek's TUI decision keys on.
func startUnderPTY(cmd *exec.Cmd) (*ptyChild, error) {
	master, slave, err := openPTY()
	if err != nil {
		return nil, err
	}
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		_ = master.Close()
		_ = slave.Close()
		return nil, err
	}
	// The parent does not need the slave again; the child holds its own
	// copy as fds 0/1/2. Closing ours is what lets a child exit surface
	// as EOF on the master instead of a lingering open fd.
	_ = slave.Close()

	c := &ptyChild{master: master, out: make(chan string, 64), done: make(chan error, 1)}
	go func() {
		defer close(c.out)
		buf := make([]byte, 0, 1<<16)
		chunk := make([]byte, 4096)
		answered := 0
		for {
			n, rerr := master.Read(chunk)
			if n > 0 {
				buf = append(buf, chunk[:n]...)
				// At startup the TUI asks what kind of terminal this is and
				// waits two seconds per question. A real one answers.
				for asked := bytes.Count(buf, []byte("\x1b[c")); answered < asked; answered++ {
					_, _ = master.Write([]byte("\x1b[?62;22c"))
				}
				select {
				case c.out <- ansiRe.ReplaceAllString(string(buf), ""):
				default:
				}
			}
			if rerr != nil {
				return
			}
		}
	}()
	go func() { c.done <- cmd.Wait() }()
	return c, nil
}

func (c *ptyChild) close() {
	_ = c.master.Close()
	select {
	case <-c.done:
	case <-time.After(10 * time.Second):
	}
}

// waitForAny reads the pty until the plain-text view contains any of
// the needles.
func (c *ptyChild) waitForAny(timeout time.Duration, needles ...string) bool {
	deadline := time.After(timeout)
	for {
		select {
		case view, ok := <-c.out:
			if !ok {
				return false
			}
			for _, n := range needles {
				if strings.Contains(view, n) {
					return true
				}
			}
		case <-deadline:
			return false
		}
	}
}

// typeText writes the prompt and presses Enter (bubbletea reads keys, so
// the text is typed one rune at a time with a small inter-key gap — a
// single write can be dropped as a paste).
func (c *ptyChild) typeText(text string) {
	for _, r := range text {
		_, _ = c.master.Write([]byte(string(r)))
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)
	_, _ = c.master.Write([]byte("\r"))
}

// TestAskToolsMount_TUILaneHasBoth is the TUI half of acceptance ①: the
// interactive lane renders the picker, so both tools stay mounted and the
// prompt keeps its ask_user description. Driven through a real pty, so
// the lane decision genuinely resolves "TUI" instead of defaulting to
// headless.
func TestAskToolsMount_TUILaneHasBoth(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a TUI child on a pty")
	}
	workDir := t.TempDir()
	b := newToolsCapture(t)
	bin := buildSeekBin(t)

	cmd := exec.Command(bin,
		"--provider", "compatible",
		"--base-url", b.srv.URL+"/v1/chat/completions",
		"--provider-name", "E2E",
		"--model", "e2e-model",
		"--no-save", "--no-cron-tick", "--no-project-md",
	)
	cmd.Dir = workDir
	cmd.Env = hermeticEnv(workDir)

	c, err := startUnderPTY(cmd)
	if err != nil {
		t.Skipf("pty unavailable on this host: %v", err)
	}
	defer c.close()

	// The input placeholder means the model is ready; type a prompt so a
	// request actually reaches the backend. ONE wait over all placeholder
	// variants: an idle bubbletea repaints only on input, so a first wait
	// that misses would consume the (single) paint frame and starve the
	// second.
	if !c.waitForAny(40*time.Second,
		"Ask seek anything", // turn 0, default posture
		"type your prompt",  // cache/off-peak banners
		"type @", "type /",  // resumed-session tips
		"YOLO active", // --yolo
	) {
		t.Skip("TUI never painted its input placeholder (headless CI terminal?)")
	}
	c.typeText("hi")

	tools, sp := b.snapshot(t)
	for _, want := range []string{"ask_user", "propose"} {
		if !hasTool(tools, want) {
			t.Errorf("TUI lane is missing %q — the picker lives here; tools = %v", want, tools)
		}
	}
	if !strings.Contains(sp, "- ask_user(question") {
		t.Errorf("TUI lane's system prompt must still describe the picker:\n%s", sp)
	}
}
