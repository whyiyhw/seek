### Paseo has no ACP subagent channel — the private subagent UI belongs to the OMP provider

- **Saw**: wanted subagent progress in paseo's cards over ACP; a seek (`extends:"acp"`) provider produced none, only a plain `agent` tool card.
- **Why**: `Paseo.app/Contents/Resources/app.asar` shows `translateSessionUpdate` handling 11 fixed variants and dropping the rest (`default` branch); `subagent_update` appears zero times. Rich cards come from `subagent_lifecycle`/`subagent_progress`/`subagent_event` on the Oh-My-OpenCode (OMP) provider's private JSON-RPC channel (`OmpSubagentCardTracker` with `parentToolCallId`) — unreachable from the ACP wire.
- **Fix**: stream child text as standard `agent_thought_chunk` frames (prefixed `[<sub-sid>]`); a per-turn context sink rides the sync subagent's runCtx; no `StreamingTool`/`EmitEvent` (they'd break the streaming×readonly invariant).
- **Lesson**: confirm the client's UI is fed by the protocol you speak before designing a client-side feature; frames a strict client drops are a dead end.
- **Refs**: `cmd/seek/subagent_progress.go`, `cmd/seek/main.go` (`acpBackend.Prompt`), `cmd/seek/subagent_glue.go`, `docs/guide-zed.md` §5.
