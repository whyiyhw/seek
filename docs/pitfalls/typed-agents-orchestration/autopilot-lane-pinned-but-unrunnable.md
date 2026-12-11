### Pinning the autopilot lane is not enough — its control flow was hard-wired to the metered client
- **Saw**: c_kdblc4 pinned `seek autopilot run` to flat-rate OpenCode: "autopilot requires a model provider" (key OK).
- **Why**: `runAutopilot`/decomposer: `*deepseek.Client` only (`dsClient` nil off-DeepSeek); no `llm.Provider`→`verifier.JudgeClient` adapter.
- **Fix**: decomposer: `autopilot.DecomposeClient` (= JudgeClient) + `llmChatClient` (one-shot `ChatStream`); `runAutopilot` takes both. `llm.ChatRequest` lost `SessionID`; openai omits `x-opencode-session` if empty → prod `400 MissingSessionID` (fake green) → one `session.EphemeralID()`/run.
- **Lesson**: prove the pinned lane runs it; adapters inherit required wire fields; fakes must require the remote's mandatory headers.
- **Refs**: `cmd/seek/autopilotcron.go`,`cmd/seek/main.go`,`pkg/llm/provider/openai/client.go:329`,`scripts/autopilot-cron-e2e.sh`,`internal/autopilot/decompose.go`,`internal/verifier/judge.go`,`docs/prd/v8.md` §9.5 ⑧
