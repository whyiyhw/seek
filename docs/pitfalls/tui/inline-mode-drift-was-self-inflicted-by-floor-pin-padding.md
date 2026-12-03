### Inline-mode drift was self-inflicted by floor-pin padding
- **Saw**: under inline mode the input line drifted off the terminal floor after a few turns (commits `16b13ef`, `59bd9a9`, `f218c57` each chased a facet; the alt-screen "fix" broke mouse wheel/copy).
- **Why**: `View()` padded `sb` with `strings.Repeat("\n", pad)` every frame to pin the input, pad length from a manual `scrollbackLines` counter that lost sync against `tea.ClearScreen`, multi-line `tea.Println` from `/help`, and async resize.
- **Fix**: back to inline — `tea.WithAltScreen()` removed AND no floor-pin padding: the live region height varies per frame, handled via cursor-up + EraseScreenBelow; the welcome banner prints once to stdout BEFORE `tea.NewProgram`.
- **Lesson**: never pad the live region with trailing newlines — `m.height - rowsIn(...)` is the M3-era drift recomputed; when a decision only fixes a symptom, question the root cause.
- **Refs**: `internal/tui/run.go`、`internal/tui/view.go:View`、PRD §4.9；同族「Alt-screen mode breaks scrollback…」「Status bar scrolled away with live content」「/clear left input pinned to TOP」
