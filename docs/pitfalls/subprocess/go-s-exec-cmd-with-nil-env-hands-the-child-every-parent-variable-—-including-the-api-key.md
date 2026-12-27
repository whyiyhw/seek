### Go's `exec.Cmd` with nil `Env` hands the child EVERY parent variable — including the API key
- **Saw**: the bash tool never set `cmd.Env`; a model-issued `env` printed `DEEPSEEK_API_KEY`, `GH_TOKEN` and the rest, and any npm postinstall could read them; same hole in MCP/LSP.
- **Why**: `Env == nil` means "inherit everything"; the OS sandbox confines only file effects.
- **Fix**: `internal/childenv` name-based scrub (`KEY|SECRET|TOKEN|PASSWORD|PASSWD|CREDENTIAL` + `SEEK_` prefix) at bash tool (fg+bg), `pkg/mcp`, `internal/lspclient`; escape hatches explicit-only (`config.BashEnvPassthrough`, `ServerConfig.Env`). NOT `internal/routines/tick.go` (re-spawns seek).
- **Lesson**: `cmd.Env = nil` is a decision — audit it wherever argv is model-chosen or the binary third-party; match NAMES, never values; `AUTH` would scrub `SSH_AUTH_SOCK`, breaking ssh-backed `git push`.
- **Refs**: `internal/childenv/childenv.go`, `internal/tools/bash/bash.go:childEnv`, `internal/tools/bash/bash_test.go:TestBash_ScrubsCredentialsFromChildEnv`, dsh `packages/subprocess/subprocess/src/index.ts:44-65`
