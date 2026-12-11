### ACP ToolCallContent has NO shape that validates on every SDK generation — diff blocks do; text blocks silently degrade
- **Saw**: v1 `(Content & {type:"content"})` → zod `zContent.and(type:"content")` (`type` both "text" and "content"); a text-block send stuck every call in_progress.
- **Why**: `oneOf {type:const}+allOf $ref` codegen breaks on a conflicting discriminator; `x-deserialize-default-on-error` skips failing items, but paseo's `zToolCallUpdate` is bare `z.array(zToolCallContent).nullish()` — one bad item kills the update.
- **Fix**: DIFF blocks only (`{type:"diff", path, oldText, newText}`); detail rides rawOutput/rawInput as parsed objects + `title` (77f2250).
- **Lesson**: read the client's bundled SDK; prefer shapes without conflicting discriminators; leniency unknown → send only provably-valid items; `grep -abo` + byte slicing, plain grep over .asar misses.
- **Refs**: `cmd/seek/main.go`（`acpToolContent` / `acpRawValue` / `acpToolTitle`）、`@agentclientprotocol/sdk`（`zToolCallContent` ~byte 2619232、`z.array(zToolCallContent)` ~2622104、raw objects ~2559484）、`toolCallDetails:{input,output,empty}`、`zcode-acp-server` `dispatch.js:406`
