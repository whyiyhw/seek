### Write paths must own their parent-dir creation — fresh home lost the first write
- **Saw**: no `~/.seek/` yet: `seek auth opencode` got a token then died `atomicfile: create temp …: no such file` (token dropped); `<serve>/voice-usage.jsonl` first append ENOENT, swallowed as WARN (row lost).
- **Why**: `O_CREATE` / `CreateTemp` make the FILE, not parents; each path relied on a sibling's MkdirAll (`BindingStore.saveLocked`; the TUI wizard). `atomicfile.Write` requires the parent, never creates it.
- **Fix**: each writer MkdirAll's its own parent: `opencodeauth.Save`, `appendVoiceUsageLine` (0o700), `skillmgr.atomicWriteFile`, `cuacli cmdRemove`; nested-path tests (`TestStore_CreatesMissingHome` etc.; c_yc2thl).
- **Lesson**: a write path must own its parent-dir creation — not another component's side effect.
- **Refs**: `internal/opencodeauth/opencodeauth.go`, `internal/atomicfile/atomicfile.go`, `internal/controlplane/voiceusage.go`, `internal/skillmgr/draft.go`, `internal/cuacli/cuacli.go`
