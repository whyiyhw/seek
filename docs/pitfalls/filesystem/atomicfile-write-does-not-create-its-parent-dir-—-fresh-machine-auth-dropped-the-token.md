### atomicfile.Write doesn't create its parent dir — fresh-machine auth dropped the token
- **Saw**: no `~/.seek/` on a new machine, `seek auth opencode` got a token then failed: `atomicfile: create temp for .../.seek/opencode-auth.json: no such file or directory`; token lost, login again.
- **Why**: `atomicfile.Write` requires the parent dir (`CreateTemp` → ENOENT); every other `~/.seek` writer MkdirAlls first, `opencodeauth.Save` didn't. Setup wizard usually created `~/.seek`, masking the CLI path.
- **Fix**: `opencodeauth.Save` MkdirAlls `filepath.Dir(p)` at 0o700 before `atomicfile.Write`; sibling `atomicfile` callers audited brownfield: `skillmgr.atomicWriteFile` (draft sidecar / project SKILL.md) and `cuacli` `cmdRemove` also gained `MkdirAll`; `TestStore_CreatesMissingHome` / `TestAtomicWriteFile_CreatesParentDir` use nonexistent nested paths.
- **Lesson**: `atomicfile` never creates parents; each caller owns its `MkdirAll` — add a fresh-`SEEK_HOME` test for new credential/state files.
- **Refs**: `internal/opencodeauth/opencodeauth.go`, `internal/atomicfile/atomicfile.go`, `internal/skillmgr/draft.go`, `internal/cuacli/cuacli.go`
