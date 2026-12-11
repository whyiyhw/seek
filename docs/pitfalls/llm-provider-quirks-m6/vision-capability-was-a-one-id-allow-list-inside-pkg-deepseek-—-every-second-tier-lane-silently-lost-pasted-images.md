### Vision capability was a one-id allow-list inside pkg/deepseek — every second-tier lane silently lost pasted images
- **Saw**: a pasted screenshot on the OpenCode lane (`deepseek-v4.1-flash`) produced `[image: pasted-image.png — 当前模型不支持图片输入，/model deepseek-flash 切换]`; the model accepts images.
- **Why**: `deepseek.IsVisionModel` was `model == ModelV41Flash`, with no lane info; and `pkg/llm.Message` was text-only — `msgsToLLM` dropped `Images` in-band.
- **Fix**: `internal/modelcap` is now the single authority (per-lane tables + `internal/opencatalog` grants); `llm.Message.Images []llm.Image` as data URLs, text-only messages keeping exact wire bytes; send station mirrors `runTurnDeepSeek`（`ResolveImages` → `PrepareMessages`）.
- **Lesson**: "which models support X" is cross-cutting, not a provider fact — parked where X first shipped, every new lane answers "no"; a silent in-band downgrade makes the wrong answer look like design.
- **Refs**: `internal/modelcap/modelcap.go`、`internal/opencatalog/opencatalog.go`、`pkg/llm/llm.go`、`pkg/llm/provider/{openai,anthropic,gemini}/client.go`、`pkg/agent/translate.go`、`pkg/agent/agent.go:runTurnLLM`、`cmd/seek/visioninput.go:switchModelNote`
