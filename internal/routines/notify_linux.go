//go:build linux

package routines

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// With $DISPLAY and $WAYLAND_DISPLAY both empty it is a no-op, avoiding stderr
// spam on headless servers.
var DefaultNotifier Notifier = pickLinuxNotifier()

func pickLinuxNotifier() Notifier {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return noopNotifier
	}
	return notifySendNotify
}

func notifySendNotify(title, body string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// notify-send takes title + optional body as separate args
	// — no shell quoting headaches. Truncate so the dispatcher
	// doesn't choke on a multi-MB body.
	cmd := exec.CommandContext(ctx, "notify-send",
		truncBodyLinux(title, 256),
		truncBodyLinux(body, 4096),
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("notify-send: %w (output: %s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func truncBodyLinux(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	return s[:n-1] + "…"
}
