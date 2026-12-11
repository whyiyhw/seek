### `-resume` silently downgraded every session to the provider-default model
- **Saw**: `seek --resume <id>` of a vision session (header `deepseek-v4-flash-vision-exp`, no `--model`) failed "deepseek api error: This model does not support image"; V4-Pro sessions resumed as V4-Flash, losing thinking.
- **Why**: sticky inheritance checked `*model == modelDefault`, but `--model` defaults to `""` → dead branch; the later `if *model == ""` fallback applied the provider default.
- **Fix**: compare against `""` (only explicit `--model` overrides the saved model); feature-vision resume smoke answers "42" from a mid-history image. Also the send path strips history images for non-vision models, so `/model` switches degrade in-band, not 400.
- **Lesson**: with a sentinel default, check overrides against the sentinel, not the resolved default — else dead code no compiler catches.
- **Refs**: `cmd/seek/main.go`, `pkg/agent/agent.go` (`runTurnDeepSeek` capability gate), feature-vision M-V.3 resume smoke
