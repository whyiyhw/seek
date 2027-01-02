### Status-bar glyph-width oracle mismatch soft-wraps the frame and ghosts the welcome banner
- **Saw**: after `/model` switched to `deepseek-v4-flash-vision-exp` the pixel banner showed TWICE — the prior frame's top block, never repainted.
- **Why**: lipgloss and the terminal disagree 1–2 cols on ambiguous-width glyphs (☀️ U+2600+VS16, ○ U+25CB on CJK Windows Terminal), so the status bar (the frame's LAST line) soft-wrapped to 2 rows once the longer vision-exp id pushed it past width 90–110.
- **Fix**: foldStatusBar reserves 2 cols; RenderStatusBar draws width−2 with MaxWidth truncation; "(current)" off the `%-32s` column; glyphs replaced with ASCII; pinned by `TestRenderStatusBar_NeverExceedsTerminalWidth` + `TestStatusBar_NoRetiredEmojiGlyphs`.
- **Lesson**: under inline bubbletea an over-wide line wraps at the BOTTOM and ghosts at the TOP; measure with the strictest oracle.
- **Refs**: `internal/tui/statusbar.go`, `internal/tui/view.go` (`renderModelPicker`), Windows Terminal zh-CN after /model → vision-exp
