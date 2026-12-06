### Long streaming replies freeze the screen — inline renderer can't cursor-up past a screen height
- **Saw**: a 30+ rendered-row reply streamed, then the visible text froze on an old frame while the stream continued; the turn ended normally, the content WAS present — only the display stuck.
- **Why**: the inline renderer assumes the live region fits the terminal height; once exceeded, full redraws must cursor-up past the screen top, the terminal clamps there, and later frames paint at wrong rows.
- **Fix**: chunking in `applyAgentEvent`: when the live block exceeds `chunkThreshold` rows (`height-10`, floor 4), commit the segment to scrollback and reset buffers; later segments carry "▸ seek (续)"; an unclosed ``` fence defers the split (2x bound); MessageEnd's `lastAssistantText` reads `e.Message.Content`, not `m.curContent`. Floor 4 because higher floors re-enable the overflow.
- **Lesson**: inline live regions must never exceed the terminal height; unbounded streaming needs a height cap with a commit-to-scrollback escape hatch.
- **Refs**: `internal/tui/update_agent.go:shouldChunkCommit` / `commitChunk`、`internal/tui/view.go:relayout`、`internal/tui/chunk_test.go`
