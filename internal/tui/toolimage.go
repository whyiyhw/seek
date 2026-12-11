package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/whyiyhw/seek/pkg/agent"
)

// renderToolImageLine is the one muted line a read-vision verdict gets,
// shared by the live event and the --resume replay.
func renderToolImageLine(summary string) string {
	return styleMuted.Render("  ↳ " + summary)
}

// toolImageSummary words a live verdict.
func toolImageSummary(e agent.ToolImageAttached) string {
	if !e.Attached {
		return "image not attached: " + e.Reason
	}
	s := "image attached: " + filepath.Base(e.Path)
	if e.Width > 0 {
		s += fmt.Sprintf(" · %dx%d", e.Width, e.Height)
	}
	return s + " · " + humanImageBytes(e.Bytes)
}

// replayToolImageLines rebuilds the same lines from the persisted marker
// ("[image: /abs/x.png — from read call_1, attached natively · WxH · N KiB]",
// one per image; a trailing mode reminder is skipped).
func replayToolImageLines(content string) []string {
	var out []string
	for _, ln := range strings.Split(content, "\n") {
		path, rest, ok := strings.Cut(strings.TrimPrefix(ln, "[image: "), " — from ")
		if !ok || !strings.HasPrefix(ln, "[image: ") {
			continue
		}
		_, tail, _ := strings.Cut(rest, ", attached natively")
		out = append(out, renderToolImageLine("image attached: "+filepath.Base(path)+strings.TrimSuffix(tail, "]")))
	}
	return out
}

func humanImageBytes(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}
