<!-- pitfalls-absorbed: original-section: tui -->
### [已吸收] Shift+Enter is indistinguishable from Enter — bubbletea drops the modifiers on VK_RETURN
- **Saw**: on Windows, Shift+Enter SENT the message (user report "Shift+Enter 换不了行了"); the feature was never implemented (M4 comment: "added when terminal keymap support catches up").
- **Why**: bubbletea v1's Windows coninput reader maps `VK_RETURN → KeyEnter` unconditionally (`key_windows.go:keyType`); `KeyMsg` has no Shift field, no `KeyShiftEnter`, no CSI-u (`ESC[13;2u`).
- **Fix**: documented in `docs/guide-windows.md` (Ctrl+J; WT `sendInput: "\n"`); fixed by the v2 migration — the input layer keeps modifiers on VK_RETURN (`key.Mod = translateControlKeyState(cks)`), parses CSI-u/kitty on Unix, and seek binds `SetKeys("ctrl+j", "shift+enter")`. `TestHandleKey_ShiftEnterInsertsNewline` pins it.
- **Lesson**: before designing a modified-key binding, verify the whole input chain carries the modifier (KeyMsg fields, platform reader, escape sequences).
- **Refs**: `internal/tui/model.go:626`、`internal/tui/update_key.go:505`、`key.go:Key`
- **已吸收**: 标题主语（「bubbletea 把 VK_RETURN 的修饰键丢了、Shift+Enter 无法与 Enter 区分」）已随 Bubble Tea v2 迁移消失——`internal/tui/update_test.go:161` 的 `TestHandleKey_ShiftEnterInsertsNewline` 与 `model.go` 的 `SetKeys("ctrl+j", "shift+enter")` 现在正是它成立的证据，跟着本条走会以为该限制仍在。留存只为 Lesson 那句「设计带修饰键的绑定前，先确认整条输入链都携带修饰键」；现行平台事实见 `docs/guide-windows.md`。
