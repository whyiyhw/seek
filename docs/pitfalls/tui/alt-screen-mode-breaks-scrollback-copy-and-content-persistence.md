### Alt-screen mode breaks scrollback, copy, and content persistence
- **Saw**: M4 with `tea.WithAltScreen()`: scrollback dead (only an in-app viewport had history), copy only within the visible viewport, exiting seek wiped the conversation.
- **Why**: alt-screen swaps to a secondary buffer with no scrollback by design — right for full-screen apps (vim, less), wrong for a chat-style agent whose users expect scrollback, copy of any prior message, and the conversation left in the shell after exit.
- **Fix**: M4.5.1 switched to inline mode — `tea.WithAltScreen()` removed (commit `5d1c78c`), committed history (user prompts, tool results, completed assistant messages) published to native scrollback via `tea.Println`, the live region holding volatile state; a later drift fix switched BACK (mouse wheel and copy broke again — replayed 2026-05), then a second re-migration to inline.
- **Lesson**: alt-screen is the wrong default for any "conversation that has history" — reserve it for full-screen modal UIs; inline + `tea.Println` for committed content matches gh and gemini CLI.
- **Refs**: docs/book/chapter-07.md
