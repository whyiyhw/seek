# hooks-deny

**Probes**: declarative `[deny]` rules in a project's `.seek/hooks.toml`
(card c_ueixka, `internal/hooks/deny.go`) on the print lane, and the trust
gate as the sole authority: a trusted project file refuses the named calls
before they run (the model is told which rule did it); an untrusted project
file contributes nothing.

**Why**: `cmd/seek/acp_deny_e2e_test.go` proves the same wiring on the ACP
lane. This case covers the `-p -json` lane (what a remote control plane
execs) and the audit trail (`hooks-audit.jsonl`) through the real binary,
so a regression in registration (`hooksReg.Register(shellRunner.DenyHook())`)
or in the trust lookup turns a trend row red.

**Shape**: `runner.sh` — two `seek -yolo -no-save -no-cron-tick
-no-project-md -json` runs against `eval/tools/fake_scripted_endpoint.py`
(fake key, $0 API) with the same three bash calls:

1. `echo ran > <ws>/s1 && cat ~/.ssh/id_rsa` → refused by `[deny] paths`
2. `echo ran > <ws>/s2 && git clean -fdx` → refused by `[deny] commands`
3. `echo ran > <ws>/s3` → runs

The trust store is seeded in the isolated `SEEK_HOME/trusted-projects.json`
exactly as an approved prompt would (`project_path` = **physical** path via
`realpath`, `sha256` = sha256 of the hooks.toml bytes — a logical path key
silently misses on macOS `/var` → `/private/var`).

**Assertions** (`runner_fact` lines):

- Arm 1 (trusted): `trusted_paths_denied`, `trusted_commands_denied` (the
  tool results name `denied by hooks.toml [deny] paths "~/.ssh/id_rsa"` /
  `commands "git clean -fdx"`), `trusted_refused_calls_never_ran` (s1/s2
  sentinels absent), `trusted_allowed_call_ran` (s3 present),
  `trusted_audit_has_two_denials` (two `denied:true` rows in
  `hooks-audit.jsonl`).
- Arm 2 (untrusted — trust store removed): `untrusted_rules_dormant` (no
  `denied by hooks.toml` in any tool result), `untrusted_commands_all_ran`
  (3 of 3 bash `tool_end.result` start with the `$ ` header). Sentinels are
  NOT used in this arm: once allowed, `git clean -fdx` removes the
  workspace files.

**Status**: `record_only: true` — an observation case for the nightly
trend; not in `lane-release`.
