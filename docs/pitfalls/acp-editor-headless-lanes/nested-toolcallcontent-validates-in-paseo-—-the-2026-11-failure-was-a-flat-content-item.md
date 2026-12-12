### Nested ToolCallContent validates in Paseo — the 2026-11 failure was a flat content item
- **Saw**: read-vision was scoped "no ACP image block": `acpToolContent` said any non-diff item poisons Paseo's update.
- **Why**: acf8f8d9 sent `{"type":"content","text":…}` (no nested block) and the zod intersection rejected it; the "no shape validates" conclusion generalised that. `zContent = {content: zContentBlock}` ∩ `{type:"content"}` accepts `{type:"content",content:{type:"image",data,mimeType}}` in all three SDK generations Paseo 0.21.1 bundles.
- **Fix**: c_a4k65o sends the nested image item on read cards (`cmd/seek/acp_toolimage.go`); old entry fact-fixed.
- **Lesson**: before inheriting a "client rejects X" rule, check what was actually sent; re-read the bundled schema (`grep -abo 'zToolCallContent = ' app.asar`).
- **Refs**: Paseo 0.21.1 `app.asar` ~2660532 / 24052001 / 24301638.
