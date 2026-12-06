### ProjectID hashes the path STRING, not the directory — one physical dir via /tmp and /private/tmp is two projects
- **Saw**: 2026-11-13 paseo smoke (c_bnjrw5): the same dir as `/tmp/...` vs `/private/tmp/...` gave two ProjectIDs (be6a800f… vs 6e7915a5…) under `~/.seek/projects/`.
- **Why**: `paths.ProjectID` = `sha256(absPath)[:16]`; macOS `/tmp` symlinks to `/private/tmp`, and `os.Getwd` returns the shell's logical `$PWD` — spelling follows arrival, not location.
- **Fix**: c_4c6dar (`5bc9846`): ProjectID stays byte-pure (`TestProjectID_AliasSpellingsDiffer`, no internal EvalSymlinks); callers EvalSymlinks cwd once; `<project>/.seek/project-id` (`internal/memory` `resolveProjectID`) pins the ID.
- **Lesson**: internal EvalSymlinks is an identity migration in disguise: it errors on not-yet-created paths and re-keys stored symlinked paths, orphaning state (checkpoints, subagents.jsonl, plans/, assets/).
- **Refs**: `internal/paths/paths.go`、`internal/paths/paths_test.go:TestProjectID_AliasSpellingsDiffer`、`internal/memory/project.go`、`docs/prd/archive/feature-paseo-provider.md` §2.2
