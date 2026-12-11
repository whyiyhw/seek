### Fake-LLM e2e scripting must discriminate on the LAST message, not on history
- **Saw**: 2-turn ACP e2e stalled 60 s at turn 2's tool call: fake answered "done." to turn 2's FIRST request; a mode-reminder assertion matched turn 2 after the switch back.
- **Why**: turn 1's tool result persists, so "body mentions a tool result" (or "[Mode: plan") fits every later turn; history is immutable (prefix cache); only the CURRENT turn shows state. `prefGate` also deems an inside-cwd `write` NOT dangerous.
- **Fix**: key the fake on the LAST message's role (user ⇒ tool call; tool result ⇒ wrap up), assert per-turn labels on the LAST user message only, expect inside-cwd writes ungated outside plan mode (c_cotikz).
- **Lesson**: state assertions name their message ("current turn's user message", never "the request"); check `prefGate` before a fixture expects a permission frame.
- **Refs**: `cmd/seek/acp_mode_e2e_test.go` (`endsInToolResult`, `lastUserContent`),`internal/permission/permission.go`,`docs/guide-zed.md` §5.3
