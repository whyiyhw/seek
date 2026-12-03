### Garbage `]11;rgb:fae0/fae0/fae0\[1;1R` in the input box
- **Saw**: opening the TUI, the input field had escape-sequence-looking junk pre-filled; Enter would send it to the LLM
- **Why**: `glamour.WithAutoStyle()` lazily probes the terminal background with an **OSC 11** query (`ESC ] 11 ; ? ESC \`); its response (`ESC ] 11 ; rgb:... ESC \`) plus a stray cursor-position report land on stdin **after** bubbletea takes over the TTY, get parsed as keystrokes and inserted into the textarea.
- **Fix**: `cmd/seek` now probes the background **before** entering bubbletea's alt-screen (`lipgloss.HasDarkBackground`, formerly `termenv`), so the handshake completes synchronously while we still own stdin; the result goes into `Options.GlamourStyle` and glamour gets `WithStandardStyle(style)` (no runtime query). Commit `24342b3`.
- **Lesson**: any library that auto-probes the terminal must run before your TUI grabs the TTY, else its probe responses leak in as input; `SEEK_STYLE=dark|light` overrides for odd terminals.
- **Refs**: `cmd/seek/main.go:detectGlamourStyle`
