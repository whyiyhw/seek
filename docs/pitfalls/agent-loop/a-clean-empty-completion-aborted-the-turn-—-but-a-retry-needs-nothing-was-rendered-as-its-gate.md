### A clean empty completion aborted the turn — but a retry needs "nothing was rendered" as its gate
- **Saw**: `agent: model returned an empty response (no content and no tool calls)` after a clean stream (200, `finish=stop`, zero deltas): upstream flake.
- **Why**: guard rightly refuses a content/tool-less message (DeepSeek 400s next request) but made every empty fatal; retry is safe only before any event (else reasoning deltas double-render).
- **Fix**: `errEmptyResponse` + retry-once, from `runTurnDeepSeek`/`runTurnLLM` only if `started == false` and finish ""/`stop`; reasoning-only/finish=length empties stay fatal. `TestAgent_EmptyResponse_RetriedOnceAndRecovers` (2 requests, 1 MessageStart, 1 TurnEnd), `TestAgent_ReasoningOnlyEmpty_NotRetried` (1 request), `TestAgent_EmptyChoicesUsageOnly` (exhaustion non-fatal: c_jdel6u).
- **Lesson**: retryable = error AND what the consumer saw → decide in the streaming function.
- **Refs**: `pkg/agent/agent.go` (`Prompt`, `runTurn*`), `pkg/agent/agent_test.go`
