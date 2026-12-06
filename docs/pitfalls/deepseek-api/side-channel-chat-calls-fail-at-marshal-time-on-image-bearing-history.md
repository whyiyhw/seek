### Side-channel Chat calls fail at marshal time on image-bearing history
- **Saw**: `/compact` (Summarise) is a one-shot Chat over agent history; once feature-vision landed, any history holding an Asset-only `ImagePart` made `ChatRequest.MarshalJSON` error ("image part … has no URL — run ResolveImages") before any HTTP byte. Intentional: silently dropping a user-attached image is worse.
- **Why**: the main send path resolves Assets via `Config.ImageLoader` at the `StripReasoningContent` station; side channels (Summarise, think, memory distill, goal judge) build their own `ChatRequest` from history and know nothing about images.
- **Fix**: Summarise runs `deepseek.WithoutImages(StripReasoningContent(history))`; the in-band `[image: …]` markers stay in Content, so the transcript remains self-describing. Pinned by `TestSummarise_StripsImages`
- **Lesson**: any path marshalling agent history into a `ChatRequest` must either `ResolveImages` (loader available) or `WithoutImages` (side-channel). Keep the loud marshal error — handle it at the call site, never by weakening `toWire`
- **Refs**: `pkg/deepseek/vision.go`, `pkg/agent/agent.go`, `pkg/agent/vision_test.go`
