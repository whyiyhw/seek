### Slash menu / status bar floated mid-screen on /clear, /help close, and other "banner gone" states
- **Saw**: after `/clear` + `/`, `/help` then Esc + `/`, or slash-menu open on a tall terminal, the input/status assembly sat 14 rows above the floor; each `bannerWiped` patch fixed one path and another re-broke it.
- **Why**: `cursorRow := welcomeFixedLines(14) + scrollbackLines` assumed the banner printed to stdout before `tea.NewProgram` still sat at rows 0..13; inline bubbletea can't query the cursor, so `tea.ClearScreen` or a tall `/help` overlay scrolls it away.
- **Fix**: render the banner inside `View()` via `renderWelcomeHeader(opts)`, gated on `scrollbackLines == 0`; `cursorRow = m.scrollbackLines`; deleted `bannerWiped`, `welcomeFixedLines`, `PrintPixelWelcomeBanner` and friends.
- **Lesson**: an invariant resting on "X sits at terminal row N" drifts when the program can't observe the terminal — render it inside `View()` so the row count is owned state.
- **Refs**: `internal/tui/view.go`, `internal/tui/banner.go` (`renderWelcomeHeader`), `internal/tui/run.go`
