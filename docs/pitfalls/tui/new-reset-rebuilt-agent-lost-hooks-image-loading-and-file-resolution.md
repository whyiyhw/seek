### /new, /reset rebuilt agent lost hooks, image loading and @file resolution
- **Saw**: after `/new` or `/reset`, user hooks stopped firing, a pasted image failed the DeepSeek request build, `@file` docs went unresolved.
- **Why**: `cmd/seek/main.go` hand-wrote `agent.Config` twice; `RebuildAgent`'s copy lacked Hooks, ImageLoader, FileResolver, PrepareMessages, Guidance (AskTools earlier). Zero values fail silently.
- **Fix**: one literal; `rebuildAgentConfig` copies it, overriding only the per-conversation resets (c_6bz57e). A reflection test checks every field.
- **Lesson**: derive every variant of a config from one literal by copy; list the resets, inherit the rest.
