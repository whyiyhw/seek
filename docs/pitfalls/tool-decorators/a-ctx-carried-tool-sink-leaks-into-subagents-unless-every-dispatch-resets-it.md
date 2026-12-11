### A ctx-carried tool sink leaks into subagents unless every dispatch resets it
- **Saw**: (caught in design) the `agent` tool runs a child under the parent's ctx, so the parent's image sink would collect the child's `read` images.
- **Why**: ctx values pass through every decorator (why the sink rides ctx) and also into nested agent loops.
- **Fix**: `sinkCtx` sets the sink on every dispatch; feature off → `WithImageSink(ctx, nil)` clears it (c_ki7gdn).
- **Lesson**: a per-call ctx value must be set or cleared at each dispatch, never only when on.
- **Refs**: `pkg/agent/toolimage.go`, `TestToolImages_OffClearsOuterSink`
