### Shell-hook SkipReason needs per-event handling, not a single funnel
- **Saw**: a hook marked `SkipReason="syntax: bad"` (failed `bash -n` at startup) produced `Deny: 'hook "broken" exited with code -1'`, blocking the tool, though the PRD says skipped hooks are bypassed.
- **Why**: the natural short-circuit inside `runHook` (return `code=-1`, `Reason="skipped: …"`) fails: `OnPreToolUse` treats `code != 0` as deny by design; no neutral sentinel code for "skipped" exists, and pre_tool needs skip-and-continue while observers need skip-and-noop.
- **Fix**: each event entry checks `h.SkipReason` BEFORE calling `runHook` and decides skip's meaning per event — `OnPreToolUse` `continue`s the loop, observers no-op; `runHook` also guards by returning `code=0` if reached with SkipReason set.
- **Lesson**: when a flag's semantics differ per call site, handle it at the call site, not by synthesising a magic value in the shared helper — shared helpers for shared invariants, per-caller decisions with the caller.
- **Refs**: `internal/hooks/shell_runner.go:OnPreToolUse`, `internal/hooks/shell_runner.go:runHook`
