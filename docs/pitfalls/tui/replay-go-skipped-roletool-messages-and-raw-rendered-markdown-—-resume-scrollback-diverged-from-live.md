### replay.go skipped RoleTool messages and raw-rendered Markdown — --resume scrollback diverged from live
- **Saw**: `--resume` with tools: no tool results, raw Markdown, stray `▸ seek` blocks on reasoning-only turns.
- **Why**: `renderReplayHistory` always skipped `deepseek.RoleTool` (line 32: `continue`); `formatReplayAssistant` used raw `msg.Content`, not `renderMarkdown()`, emitted `▸ seek` for tool_calls messages with `msg.Content == ""` (live `update_agent.go:178` gates on `m.curContent != ""`), and left args untruncated.
- **Fix**: RoleTool→`↳ name(args) → N bytes` via cross-message `toolCallMap`; glamour via `newMarkdownRenderer()`; `formatReplayAssistant`→`""` on empty content; args through `truncateOneLine(args, 80)` as live.
- **Lesson**: "replay mirrors live" is documented; a live-path display feature (view.go + update_agent.go) without replay.go in one commit silently drifts `--resume`.
- **Refs**: `internal/tui/replay.go`,`internal/tui/update_agent.go:178`,`internal/tui/run.go:56`
