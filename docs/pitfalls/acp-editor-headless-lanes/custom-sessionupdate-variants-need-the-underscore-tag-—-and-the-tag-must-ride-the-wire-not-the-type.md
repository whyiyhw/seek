### Custom sessionUpdate variants need the underscore tag — and the tag must ride the wire, not the type
- **Saw**: `_seek_turn_stop` reached clients as `{"stopReason":…,"detail":…}` — no `sessionUpdate` discriminant to route by (smoke grep times out).
- **Why**: ACP updates are tagged unions (`{"sessionUpdate":"agent_message_chunk","content":…}`); `acpUpdate` builds `map[string]any` with the tag inline, a fields-only struct drops it. v2 reserves `_`-prefixed names for implementation-specific updates; v1-schema clients (current Zed) log-and-drop unknown tags.
- **Fix**: `TurnStopUpdate` carries `SessionUpdate string \`json:"sessionUpdate"\``, built only via `NewTurnStop`; wire-shape test asserts full JSON, tag first (c_vfgeam).
- **Lesson**: custom variant: `_`-prefix, constructor-pin the tag, assert exact bytes; v1 clients drop it, so mirror client-critical data on the spec surface (response `stopReason`).
- **Refs**: `internal/acp/stopreason.go`, `internal/acp/stopreason_test.go` (`TestTurnStopUpdateWireShape`), `docs/guide-zed.md` §4.1, agentclientprotocol.com v2 extensibility (`SessionUpdate::Other`)
