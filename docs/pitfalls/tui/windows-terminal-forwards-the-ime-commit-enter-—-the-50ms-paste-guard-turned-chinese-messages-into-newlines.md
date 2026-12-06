### Windows Terminal forwards the IME-commit Enter — the 50ms paste guard turned Chinese messages into newlines
- **Saw**: Windows Terminal: Enter on a Chinese message inserted a newline; sending took two Enters.
- **Why**: `enterInsertsNewlineDuringPaste()` treats any Enter within 50ms of the last KeyRunes as a paste newline; Windows Terminal delivers an IME-commit as text AND closing Enter in one dispatch, and `lastInputRunesAt` stamps at event-PROCESSING time, so a busy loop handles both in microseconds.
- **Fix**: the guard fires ONLY on legacy conhost — `m.legacyConhostInput`, set in `tui.New()` via `paste.go:detectLegacyConhostInput` (`GOOS==windows` AND no `WT_SESSION`, `TERM_PROGRAM`, `ConEmuPID`); `SEEK_LEGACY_CONHOST_INPUT=1/0` overrides.
- **Lesson**: a time window on "recent runes" can't tell paste from IME-commit or a busy loop — scope it to the environment that needs it; on Windows bubbletea reads raw console events, so it's the only defense for non-bracketed paste.
- **Refs**: `internal/tui/paste.go`, `internal/tui/update_key.go:452`, commit 84aa379, microsoft/terminal#20039 + #20471, docs/guide-windows.md (multi-line paste section)
