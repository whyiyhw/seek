### Inline-mode drift was self-inflicted by floor-pin padding
- **Saw**: inline input line drifted off the terminal floor after a few turns (`16b13ef`/`59bd9a9`/`f218c57` chased facets; alt-screen "fix" broke mouse wheel/copy).
- **Why**: `View()` padded `sb` with `strings.Repeat("\n", pad)` per frame to pin input, pad from a manual `scrollbackLines` counter desynced by `tea.ClearScreen`, multi-line `tea.Println` (`/help`), async resize, dropped `tea.Println` cmds.
- **Fix**: inline, no `tea.WithAltScreen()` AND no floor-pin padding: live region height varies (cursor-up + EraseScreenBelow); welcome banner prints once to stdout BEFORE `tea.NewProgram` (scrollback, outside redraw).
- **Lesson**: never pad the live region with trailing newlines (`m.height - rowsIn(...)` = M3-era drift); symptom-only fix → question the root (gh, gemini CLI: inline, no floor-pin math).
- **Refs**: `internal/tui/run.go`, `internal/tui/view.go:View`, PRD §4.9; same family: "Alt-screen mode breaks scrollback…", "Status bar scrolled away with live content", "/clear left input pinned to TOP", "Mouse drag-to-select did nothing"
