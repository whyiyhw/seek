### trace `Detail` doc said it carried token counts on a compact — the producer writes the trigger
- **Saw**: wiring compact duration into `ui-trace` (c_x2qga6): `uitrace.Event.Detail`'s comment said "_token counts on a compact_", but `internal/tui/update_agent.go:handleCompactDone` writes `msg.trigger` (`"manual"` / `"auto"`); tokens live in the separate `Tokens` field.
- **Why**: the comment predated `Tokens`' split into its own field; nothing tests a comment, and `TestTrace_CompactRowCarriesTrigger` only pins the produced value — both individually consistent while disagreeing.
- **Fix**: corrected the comment (`internal/uitrace/uitrace.go`) and added `DurMSByEvent` so the duration axis has an aggregate slot. A field whose meaning changed keeps its wire spelling — renaming `detail` would break every row.
- **Lesson**: when a field's payload is split, the doc comment is part of the contract and must change in the same commit — a test asserts the value written, never the prose telling the next reader how to query it.
- **Refs**: `Event.Detail`、`Summary.DurMSByEvent`、`internal/uitracecli/uitracecli.go:printSummary`
