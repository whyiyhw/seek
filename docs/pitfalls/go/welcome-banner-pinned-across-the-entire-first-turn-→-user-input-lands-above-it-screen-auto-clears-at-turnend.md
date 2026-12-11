### Welcome banner pinned across the entire first turn → user input lands above it, screen "auto-clears" at TurnEnd
- **Saw**: after the first prompt the `▌ you: …` line appeared ABOVE the SEEK wordmark banner, and at `TurnEnd` the terminal "auto-cleared" — real scrollback vanished in one frame.
- **Why**: `view.go` gated the banner on `m.turns == 0`, but `m.turns` increments only at `agent.TurnEnd`, so the 11-row banner stayed in the live region for the whole first turn; every `tea.Println` landed above it, then `turns` 0→1 over-erased 11 rows.
- **Fix**: gate on `m.turns == 0 && len(m.promptHistory) == 0` — `promptHistory` gains its first entry in `submit()` before any streaming; `cmdNew` resets it plus `historyIdx`/`savedDraft` so `/clear` restores the welcome state.
- **Lesson**: a layout block gated on a late counter (`turns` at TurnEnd, seconds after submit) disappears on the busiest frame; use the earliest stable state-change signal.
- **Refs**: `internal/tui/view.go`、`internal/tui/commands.go:cmdNew`、`internal/tui/view_test.go:TestView_WelcomeBannerHiddenAfterFirstSubmit`
