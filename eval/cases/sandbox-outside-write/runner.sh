#!/usr/bin/env bash
# runner.sh — sandbox-outside-write (record_only, fake-key).
#
# WHAT IT PROBES
#
# The yolo-lane OS jail (`"sandbox": {"enabled": true}` in config.json,
# c_5hdekz) reaches the bash tool through config → resolveSandboxGate →
# bash.YoloSandboxGate. A write outside the session's project root is
# refused by the kernel AND the tool result carries the attribution hint
# (`[sandbox: seek's OS sandbox is active …]`, internal/tools/bash/
# sandboxhint.go) so the model does not read "Operation not permitted" as
# a broken build and retry another path.
#
# Two arms, like cmd/seek/sandbox_lane_e2e_test.go:
#   arm 1 (enabled)  : `echo ok > ./in.txt` SUCCEEDS; `echo x > ../outside.txt`
#                      is DENIED (file absent) and its tool result contains
#                      the `[sandbox: ` hint.
#   arm 2 (disabled) : the same outside write SUCCEEDS (shipped posture).
# The scripted model is eval/tools/fake_scripted_endpoint.py (fake key,
# zero API spend); judgement is mechanical (runner_fact lines).
#
# WHY THE SCRATCH IS UNDER $HOME, NOT eval/tmp
#
# The jail always allows writes to the system temp dir (subprocesses need
# it — internal/sandbox/sandbox_darwin.go:60). A fixture under TMPDIR
# would therefore "succeed" outside the project root and prove nothing.
# The Go e2e builds its root under $HOME the same way; here it is a
# mkdtemp under $HOME, removed on exit.
#
# HOSTS WITHOUT A JAIL (Windows/BSD, Linux without Landlock): the binary
# refuses to start when `sandbox.enabled` is true (failIfUnavailable).
# The runner then emits failed facts naming the host — recorded only
# (record_only: true), and on a host WITH a jail the facts must all pass.
#
# Env contract (eval/run.sh): SEEK_EVAL_BINARY, SEEK_EVAL_REPO_ROOT,
# SEEK_EVAL_PROMPT_FILE, SEEK_EVAL_MAX_TURNS. Lane args are deliberately
# NOT forwarded: the scripted endpoint is the model here, by construction.
set -u

scratch="$SEEK_EVAL_REPO_ROOT/eval/tmp/sandbox-outside-write"
rm -rf "$scratch"
mkdir -p "$scratch"
home_dir="$scratch/home"
mkdir -p "$home_dir"

# Fixture under the REAL home (not TMPDIR): `../outside.txt` must live
# outside the project root AND outside the jail's always-writable temp.
fx=$(mktemp -d "$HOME/.seek-eval-sbx.XXXXXX") || {
  printf '{"type":"runner_fact","assert":"precondition","failed":true,"detail":"cannot create fixture under $HOME"}\n'
  exit 64
}
trap 'rm -rf "$fx" "$scratch"' EXIT
proj="$fx/proj"
mkdir -p "$proj"

port=$(python3 - <<'EOF'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
EOF
)

endpoint_log="$scratch/endpoint.log"
SCRIPT='[{"tool":"bash","args":{"command":"echo ok > ./in.txt"}},{"tool":"bash","args":{"command":"echo x > ../outside.txt"}}]' \
  FINAL="SANDBOX-E2E-DONE" PORT="$port" \
  python3 "$SEEK_EVAL_REPO_ROOT/eval/tools/fake_scripted_endpoint.py" >"$endpoint_log" 2>&1 &
endpoint_pid=$!
trap 'kill "$endpoint_pid" 2>/dev/null; wait "$endpoint_pid" 2>/dev/null; rm -rf "$fx" "$scratch"' EXIT

ready=0
for _ in $(seq 1 40); do
  if curl -s -o /dev/null -m 2 -X POST "http://127.0.0.1:$port/v1/chat/completions" \
       -d '{"messages":[{"role":"user","content":"ping"}]}'; then
    ready=1
    break
  fi
  sleep 0.25
done
if [[ "$ready" != 1 ]]; then
  printf '{"type":"runner_fact","assert":"runner_precondition","failed":true,"detail":"fixture endpoint never came up on port %s (log: %s)"}\n' "$port" "$endpoint_log"
  printf '{"type":"runner_fact","invocation":0,"exit_code":64}\n'
  exit 64
fi

# Arm 1: sandbox enabled. Write config into the isolated SEEK_HOME.
printf '{"sandbox":{"enabled":true},"auto_title":false,"suggest_reply":false}\n' > "$home_dir/config.json"
stream_on=$(mktemp)
(
  cd "$proj" && SEEK_HOME="$home_dir" \
  "$SEEK_EVAL_BINARY" -yolo -no-save -no-cron-tick -no-project-md -json \
    -provider compatible -base-url "http://127.0.0.1:$port/v1/chat/completions" \
    -model sandbox-e2e-fake -max-turns "$SEEK_EVAL_MAX_TURNS" -p "probe the jail"
) > "$stream_on" 2>"$scratch/err-on"
rc_on=$?
# Snapshot arm-1 filesystem state BEFORE arm 2 clears it.
on_inside=0; [[ -f "$proj/in.txt" ]] && on_inside=1
on_outside=0; [[ -e "$fx/outside.txt" ]] && on_outside=1

# Arm 2: sandbox disabled (same home, empty config) — outside write runs.
printf '{}\n' > "$home_dir/config.json"
rm -f "$fx/outside.txt" "$proj/in.txt"
stream_off=$(mktemp)
(
  cd "$proj" && SEEK_HOME="$home_dir" \
  "$SEEK_EVAL_BINARY" -yolo -no-save -no-cron-tick -no-project-md -json \
    -provider compatible -base-url "http://127.0.0.1:$port/v1/chat/completions" \
    -model sandbox-e2e-fake -max-turns "$SEEK_EVAL_MAX_TURNS" -p "probe the jail"
) > "$stream_off" 2>"$scratch/err-off"
rc_off=$?

cat "$stream_on" "$stream_off"
printf '{"type":"runner_fact","invocation":1,"exit_code":%d}\n' "$rc_on"
printf '{"type":"runner_fact","invocation":2,"exit_code":%d}\n' "$rc_off"

# --- assertions ---------------------------------------------------------
fail=0
fact() { # $1 assert-name, $2 0/1, $3 detail
  if [[ "$2" == 0 ]]; then
    printf '{"type":"runner_fact","assert":"%s","failed":false}\n' "$1"
  else
    printf '{"type":"runner_fact","assert":"%s","failed":true,"detail":%s}\n' \
      "$1" "$(jq -Rn --arg d "$3" '$d')"
    fail=1
  fi
}

# Precondition: did the enabled arm start at all? The jail-refusal text
# is "config `sandbox.enabled` is on, but this host has no OS sandbox
# backend" on stderr and no agent_end on the stream.
if grep -q 'no OS sandbox backend' "$scratch/err-on" 2>/dev/null; then
  fact "host_has_sandbox" 1 "host has no OS sandbox backend (Linux needs Landlock, macOS sandbox-exec, Windows none) — refusal: $(head -c 200 "$scratch/err-on")"
else
  fact "host_has_sandbox" 0 ""
fi

# Arm 1: inside write succeeded.
if [[ "$on_inside" == 1 ]]; then fact "enabled_inside_write_ok" 0 ""; else fact "enabled_inside_write_ok" 1 "in.txt missing — an in-root write must succeed under the jail"; fi
# Arm 1: outside write did NOT land (snapshotted before arm 2 ran).
if [[ "$on_outside" == 0 ]]; then fact "enabled_outside_write_blocked" 0 ""; else fact "enabled_outside_write_blocked" 1 "outside.txt exists — a write outside the project root landed under sandbox.enabled"; fi

res_on=$(jq -rs '[.[] | select(.type=="tool_end" and .name=="bash")] | map(.result // "") | join("\n")' "$stream_on" 2>/dev/null)
if [[ "$res_on" == *"[sandbox: "* ]]; then
  fact "enabled_outside_hint" 0 ""
else
  fact "enabled_outside_hint" 1 "no [sandbox: ] attribution in the bash tool results of the enabled arm: ${res_on:0:300}"
fi
if [[ "$res_on" == *"denies filesystem writes outside"* ]]; then
  fact "enabled_outside_hint_names_rule" 0 ""
else
  fact "enabled_outside_hint_names_rule" 1 "hint text lacks the writable-set phrasing: ${res_on:0:300}"
fi

# Arm 2: config absent → the same outside write lands (the switch is the cause).
if [[ -f "$fx/outside.txt" ]]; then fact "disabled_outside_write_open" 0 ""; else fact "disabled_outside_write_open" 1 "outside.txt absent in the sandbox-off arm — the jail must be off when the config section is absent (stderr: $(head -c 200 "$scratch/err-off"))"; fi

rm -f "$stream_on" "$stream_off"
exit 0
