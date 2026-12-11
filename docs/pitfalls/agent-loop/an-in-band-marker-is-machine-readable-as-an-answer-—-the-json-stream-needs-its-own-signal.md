### An in-band marker is machine-readable as an ANSWER — the JSON stream needs its own signal
- **Saw**: `seek -p --json` empty upstream (reasoning ate `--max-tokens`): exit 0, `text_delta` `[empty: 上游空补全，已重试1次]`; delta-concat consumers (documented; `eval/run.sh`, `internal/controlplane`) take it as the answer.
- **Why**: self-heal (c_jdel6u) must stream the marker as `text_delta` content (legal history) with `finish_reason=stop` — like a real answer.
- **Fix**: `TurnEnd.Finish` + `jsonLine.finish_reason` (additive, `omitempty`) = `agent.FinishEmptyResponse` (`"empty_response"`) on placeholder turns; `AgentEnd.Finish` unchanged (ACP stopReason, hooks `PostTurn`); `docs/guide-commands.md` § "`--json` event-stream contract".
- **Lesson**: a synthesized "nothing" needs a typed JSON field, not a Chinese prefix to parse.
- **Refs**: `pkg/agent/events.go`, `pkg/agent/agent.go` (`placeholderTurn`), `cmd/seek/main.go` (`jsonLine.FinishReason`), `cmd/seek/json_empty_test.go`, c_jxwsfz
