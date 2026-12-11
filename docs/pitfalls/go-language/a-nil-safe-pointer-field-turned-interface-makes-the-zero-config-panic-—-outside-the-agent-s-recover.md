### A nil-safe pointer field turned interface makes the zero Config panic — outside the agent's recover
- **Saw**: `Config.Hooks *hooks.Registry` → kernel interface `agenthook.Hooks` (v8 U3), nil guard dropped: `TestAgent_NilHooksRunsCleanly` crashed the test binary (nil pointer dereference), no `ErrorEvent`.
- **Why**: `*Registry` methods are nil-receiver safe; a nil *interface* has no method set. `ApplyPrePrompt` panics are recovered into `ErrorEvent`, but `NotifyStop` in Prompt's outermost defer runs *after* that recover → process crash.
- **Fix**: single read point `Agent.hooks()`: nil interface → `noHooks` (= nil `*Registry` results; `TestNoHooks_MatchesNilRegistry`); typed-nil `*Registry` dispatches as-is; all three "no hooks" shapes send byte-identical requests.
- **Lesson**: pointer→interface: run both nil shapes (nil interface, typed-nil pointer) through the real loop; resolve nil per call, not once in `New` — fields get reassigned after construction.
- **Refs**: `pkg/agent/agent.go` (`hooks`, `noHooks`), `pkg/agent/hooks_test.go`, `internal/agenthook`, `docs/prd/v8.md` §9.9
