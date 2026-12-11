### Retiring a tool silently narrows the built-in agent whitelists
- **Saw**: the tools-slim audit (after `references`/`schedule_wakeup` were retired in `d3ed4b89`) found nothing that would object if a retired tool were still named in the explore/plan whitelists — those agents would just lose it.
- **Why**: `subagent.Template.Filter` intersects the whitelist with the live registry without a word ("graceful degradation"), and built-ins skip the startup D13 unknown-tool check that custom types get.
- **Fix**: `internal/guards` `TestGuardBuiltinAgentTools_RealTree` — every name in `agenttypes.Builtins()` must be declared by a `Name()` under `internal/tools` (build tags ignored, so tag/config-gated tools still count; the dynamic MCP bridge is pinned).
- **Lesson**: silent intersection is right for a tool that is *conditionally* absent, a trap for one that is *gone*. Retiring a tool listed in `internal/agenttypes/builtin.go` must edit that list in the same change.
- **Refs**: `internal/subagent/templates.go` `Filter`; `internal/guards/toolnames_test.go`; `docs/notes-tools-slim-2026-12.md` §7 ③.
