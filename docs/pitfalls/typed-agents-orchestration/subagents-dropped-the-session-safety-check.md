### Subagents dropped the session's safety_check
- **Saw**: with `"safety_check": "high"`, the parent's DeepSeek requests carried `safety_check` but every subagent's did not — the operator's compliance opt-in silently covered only half the traffic.
- **Why**: `cmd/seek/subagent_glue.go` builds the child `agent.Config` by hand from `subagentRunnerOpts`; temperature/effort were threaded, `SafetyCheck` never was. Zero value = key absent, no error.
- **Fix**: `subagentRunnerOpts.safetyCheck` from `main.go`'s `safetyCheck`; `TestBuildSubagentRunner_InheritsSafetyCheck` asserts the child body has it (and lacks it when off).
- **Lesson**: a process-wide posture must reach every agent the process builds; the second hand-written config (child) is where it drops — same root as the `/new` rebuild entry.
- **Refs**: `cmd/seek/subagent_glue.go`, `cmd/seek/subagent_safety_test.go`, `docs/pitfalls/tui/new-reset-rebuilt-agent-lost-hooks-image-loading-and-file-resolution.md`
