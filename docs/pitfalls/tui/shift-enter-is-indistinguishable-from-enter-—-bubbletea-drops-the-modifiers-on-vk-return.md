### Shift+Enter is indistinguishable from Enter — bubbletea drops the modifiers on VK_RETURN
- **Saw**: on Windows, Shift+Enter SENT the message (user report "Shift+Enter 换不了行了"); the feature was never implemented (M4 comment: "added when terminal keymap support catches up").
- **Why**: bubbletea v1's Windows coninput reader maps `VK_RETURN → KeyEnter` unconditionally (`key_windows.go:keyType`); `KeyMsg` has no Shift field, no `KeyShiftEnter`, no CSI-u (`ESC[13;2u`).
- **Fix**: documented in `docs/guide-windows.md` (Ctrl+J; WT `sendInput: "\n"`); fixed by the v2 migration — the input layer keeps modifiers on VK_RETURN (`key.Mod = translateControlKeyState(cks)`), parses CSI-u/kitty on Unix, and seek binds `SetKeys("ctrl+j", "shift+enter")`. `TestHandleKey_ShiftEnterInsertsNewline` pins it.
- **Lesson**: before designing a modified-key binding, verify the whole input chain carries the modifier (KeyMsg fields, platform reader, escape sequences).
- **Refs**: `internal/tui/model.go:626`、`internal/tui/update_key.go:505`、`key_windows.go:keyType`、`key.go:Key`、`docs/guide-windows.md`
