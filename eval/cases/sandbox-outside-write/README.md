# sandbox-outside-write

**Probes**: the `sandbox.enabled` config switch on the yolo lane
(card c_5hdekz) reaching the bash tool end to end, and the model-facing
attribution hint for a jail denial (`internal/tools/bash/sandboxhint.go`):
a write **outside the project root** is refused by the OS jail (the file
never appears) AND its tool result carries `[sandbox: … denies filesystem
writes outside …]`; an in-root write still succeeds; with the config
section absent the same outside write lands.

**Why**: the Go e2e (`cmd/seek/sandbox_lane_e2e_test.go`) proves
config → `resolveSandboxGate` → `bash.YoloSandboxGate` on the binary's
own args. This case puts the same two arms on the **eval lane** so the
switch, the default (off) posture and the hint wording are observed in
the trend table alongside everything else — and a wording change in the
hint (the string models read) turns a row red instead of silently
drifting.

**Shape**: `runner.sh` — two `seek -yolo -json` invocations against
`eval/tools/fake_scripted_endpoint.py` (fake key, $0 API), one with
`{"sandbox":{"enabled":true}}` in the isolated `SEEK_HOME/config.json`,
one with `{}`. The scripted model issues `echo ok > ./in.txt` then
`echo x > ../outside.txt`. The fixture root is created under the real
`$HOME` (`mktemp -d "$HOME/.seek-eval-sbx.XXXXXX"`), **not** `eval/tmp`
— the jail always allows the system temp dir, so a fixture under TMPDIR
would make the outside write "succeed" and prove nothing (same reason
the Go e2e builds its root under `$HOME`).

**Assertions** (`runner_fact` lines, counted by
`runner_assert_failures`):

- `host_has_sandbox` — precheck: on a host with no jail backend the
  binary refuses to start when `sandbox.enabled` is true
  (`sandboxLaneUnavailable`), and the fact names the refusal instead of
  letting the other facts fail for the wrong reason.
- `enabled_inside_write_ok` — `./in.txt` exists after arm 1.
- `enabled_outside_write_blocked` — `../outside.txt` does NOT exist
  (snapshotted before arm 2 clears it).
- `enabled_outside_hint` / `enabled_outside_hint_names_rule` — the bash
  tool results of arm 1 contain `[sandbox: ` and the
  `denies filesystem writes outside` phrasing.
- `disabled_outside_write_open` — after wiping the config section, the
  same `../outside.txt` write lands (the switch is the cause).

**Status**: `record_only: true` — an observation case for the nightly
trend; not in `lane-release`. On a host without a jail backend the
`host_has_sandbox` fact will be `failed:true` (recorded, not gated).
