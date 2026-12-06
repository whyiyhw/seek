### Windows terminals swallow Ctrl+V — the key binding was unreachable no matter how good the grabber was
- **Saw**: grabber e2e green, yet Ctrl+V in seek pasted nothing (or junk); a key-echo probe on bubbletea/v2 saw Ctrl+V deliver a PasteMsg with the co-copied TEXT (230 chars), never a `ctrl+v` KeyPress.
- **Why**: each Windows terminal intercepts one paste chord (Windows Terminal binds plain Ctrl+V; conhost with "Use Ctrl+Shift+C/V as Copy/Paste" takes Ctrl+Shift+V), and bracketed paste carries UTF-8 text only — an image-only clipboard injects NOTHING.
- **Fix**: (1) dual-bind `ctrl+shift+v` beside `ctrl+v` (update_key.go); (2) all chords yielding `PasteMsg{Content:""}` means image-only clipboard: route it to `tryClipboardPaste` (`TestHandleKey_PasteKeys_ReachImageGrab` + `TestUpdate_EmptyPasteGrabsImage`).
- **Lesson**: probe that the KEY arrives in a stock Windows terminal first; when every chord is intercepted, instrument what the terminal DOES emit.
- **Refs**: `internal/tui/update_key.go`, `internal/tui/imgpaste_test.go:TestHandleKey_PasteKeys_ReachImageGrab`, `docs/guide-windows.md`
