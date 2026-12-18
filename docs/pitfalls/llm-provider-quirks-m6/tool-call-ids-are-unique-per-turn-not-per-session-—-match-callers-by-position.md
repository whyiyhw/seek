### Tool-call ids are unique per turn, not per session — match callers by position
- **Saw**: on a Gemini history, mid-turn compaction's plan carry (`plan.StateCallIndices`) selected nearly every tool round, so compaction freed almost nothing.
- **Why**: it gathered the approval's and plan calls' ids into a set and matched every assistant message against it; Gemini's ids are minted per turn (`gemini_0`, `gemini_1`, …), so `gemini_0` names a call in almost every turn.
- **Fix**: each tool result's caller is the NEAREST preceding assistant carrying its id (`callerAt`), the same positional rule `toolNameAt` uses. `TestMidTurnCarry_RepeatingCallIDs`.
- **Lesson**: an id only pairs a result with the call just before it; any history-wide lookup by id must walk backwards from the result, never build a global set.
- **Refs**: `internal/tools/plan/reconstruct.go` (`StateCallIndices`, `callerAt`), `pkg/llm/provider/gemini/client.go` (id minting), `docs/pitfalls/llm-provider-quirks-m6/gemini-omits-tool-call-ids-…`
