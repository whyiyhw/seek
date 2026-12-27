package tui

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/term"
)

// Run starts the seek TUI program in inline mode. It blocks until the user
// quits or the underlying context is cancelled.
//
// CRITICAL invariant: do NOT pad the live region with trailing newlines to
// "pin" the input to the absolute terminal floor. That pattern
// (counter-tracked `scrollbackLines` + `strings.Repeat("\n", pad)`) is what
// caused the M3-era drift bugs documented in `docs/pitfalls.md` and led to the
// alt-screen detour. The renderer's cursor-up + EraseScreenBelow handles
// frame-to-frame height changes natively; trying to outsmart it reintroduces
// the drift class.
func Run(opts Options) error {
	// Apply the colour theme before anything renders so every
	// package-level style var picks up the right palette.
	SetTheme(opts.Theme)

	// When the session was loaded with prior messages (--resume / --continue),
	// dump them to scrollback BEFORE the program starts so they land as native
	// terminal output rather than as N per-message tea.Println cycles. A
	// 100-message resume without this fix triggers 100 redraw passes inside
	// Update() and visibly floods the screen at startup.
	replayWidth := 0
	if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 {
		replayWidth = w
	} else {
		replayWidth = 80
	}
	if hist := renderReplayHistory(opts.Session, false, replayWidth, opts.GlamourStyle); hist != "" {
		fmt.Fprintln(os.Stdout, hist)
	}

	m := New(opts)
	p := tea.NewProgram(m)
	finalModel, err := p.Run()
	if err != nil {
		return err
	}

	if m, ok := finalModel.(Model); ok {
		if sess := m.opts.Session; sess != nil {
			fmt.Fprintf(os.Stderr, "session: %s  (seek --resume %s)\n",
				sess.ID, sess.ID)
		}
		if s := renderExitSummary(m); s != "" {
			fmt.Fprintln(os.Stderr, s)
		}
	}

	return nil
}
