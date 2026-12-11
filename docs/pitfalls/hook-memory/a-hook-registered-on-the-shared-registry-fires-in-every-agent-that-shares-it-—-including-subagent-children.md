### A hook registered on the shared Registry fires in EVERY agent that shares it — including subagent children
- **Saw**: `hooksReg.Register(subagent.NewNotifier(mgr))` misdelivered: `buildSubagentRunner` hands every child `agent.New` one `*hooks.Registry`, so a child's `Prompt` runs `ApplyPrePrompt` too, draining a background sibling's notice into its transcript (wrong session file; parent never sees it).
- **Why**: shared by design (pre_tool deny/post_tool audit must cover subagent calls); children read it at spawn after all registration — ordering can't parent-scope a hook.
- **Fix**: `hooks.Registry.CloneWithout(exclude)` via lazy `hooksFn` closure (`hooksReg.CloneWithout(bgNotifier)` per spawn). Notifier DRAINS inbox, TUI wake PEEKS (`PendingNotices`): one consumer per semantics. c_bickfj.
- **Lesson**: parent-scoped hooks need explicit, lazy child-boundary exclusion — registry grows after the factory exists.
- **Refs**: `internal/hooks/registry.go:CloneWithout`, `internal/subagent/notifier.go`, `cmd/seek/main.go` (`subagentRunnerOpts.hooksFn`)
