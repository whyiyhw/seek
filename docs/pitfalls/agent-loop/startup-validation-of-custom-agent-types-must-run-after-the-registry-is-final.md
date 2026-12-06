### Startup validation of custom agent types must run AFTER the registry is final
- **Saw**: P2-b's D13 startup pass (warn when a custom type's `tools` aren't in the parent registry), placed next to `agenttypes.Load` or at Manager construction, flags `plan`/`propose` as unknown for EVERY custom type — both are `reg.Add`ed later than either point.
- **Why**: the parent tool registry is built in stages (initial set → `agent.New` → agent tool → plan/propose → memory_observe, some env-gated), which is why `ManagerOpts.ParentToolNamesFn` is a closure; any snapshot before the last `reg.Add` is a partial registry.
- **Fix**: the pass runs after the last registration in `cmd/seek/main.go` (comment pins the constraint); spawn-time resolution (`Manager.resolveType` → `ResolveCustomType`) re-checks against the live `ParentToolNamesFn()` as the authority, so the startup pass is UX only.
- **Lesson**: "validate against the registry" needs a registry-final anchor: gate validation at the point of use (spawn) and treat startup passes as advisory echoes, else staged construction manufactures phantom config errors.
- **Refs**: `internal/subagent/manager.go`, `internal/subagent/custom.go`
