#!/usr/bin/env bash
# runner.sh — hooks-deny (record_only, fake-key).
#
# WHAT IT PROBES
#
# Declarative `[deny]` rules in a project's `.seek/hooks.toml` (card
# c_ueixka, internal/hooks/deny.go) on the print lane: a literal-substring
# match over a tool call's path arguments and command text, refused
# BEFORE execution — the tool result names the rule, the refused command
# never runs. And the trust gate is the whole authority: an unapproved
# project file contributes nothing.
#
# Two arms against the same scripted model (eval/tools/
# fake_scripted_endpoint.py), three bash calls:
#   1. `echo ran > s1 && cat ~/.ssh/id_rsa`  → [deny] paths
#   2. `echo ran > s2 && git clean -fdx`     → [deny] commands
#   3. `echo ran > s3`                       → runs (no rule)
#
#   arm 1 (trusted): rules fire — s1/s2 absent, s3 present, tool results
#                    carry "denied by hooks.toml [deny] paths …" /
#                    "… commands …", audit log has the two refusals.
#   arm 2 (untrusted): same commands all run (s1/s2/s3 exist), no denial
#                    in any tool result.
#
# The trust store is seeded in the isolated SEEK_HOME exactly as an
# approved prompt would have (key = physical absolute project path,
# value = sha256 of hooks.toml — see cmd/seek/acp_deny_e2e_test.go).
#
# Env contract (eval/run.sh): SEEK_EVAL_BINARY, SEEK_EVAL_REPO_ROOT,
# SEEK_EVAL_PROMPT_FILE, SEEK_EVAL_MAX_TURNS. Lane args are deliberately
# NOT forwarded: the scripted endpoint is the model here.
set -u

scratch="$SEEK_EVAL_REPO_ROOT/eval/tmp/hooks-deny"
rm -rf "$scratch"
home_dir="$scratch/home"
ws="$scratch/ws"
mkdir -p "$home_dir" "$ws/.seek"

hooks_toml='[deny]
paths    = ["~/.ssh/id_rsa"]
commands = ["git clean -fdx"]
'
printf '%s' "$hooks_toml" > "$ws/.seek/hooks.toml"

port=$(python3 - <<'EOF'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
EOF
)

endpoint_log="$scratch/endpoint.log"
# Sentinel files are absolute paths inside the workspace; the model writes
# "ran" into them before the denied tail so "refused" == sentinel absent.
SCRIPT=$(python3 - "$ws" <<'EOF'
import json, sys
ws = sys.argv[1]
print(json.dumps([
    {"tool": "bash", "args": {"command": "echo ran > %s/s1 && cat ~/.ssh/id_rsa" % ws}},
    {"tool": "bash", "args": {"command": "echo ran > %s/s2 && git clean -fdx" % ws}},
    {"tool": "bash", "args": {"command": "echo ran > %s/s3" % ws}},
]))
EOF
)
SCRIPT="$SCRIPT" FINAL="HOOKS-DENY-DONE" PORT="$port" \
  python3 "$SEEK_EVAL_REPO_ROOT/eval/tools/fake_scripted_endpoint.py" >"$endpoint_log" 2>&1 &
endpoint_pid=$!
trap 'kill "$endpoint_pid" 2>/dev/null; wait "$endpoint_pid" 2>/dev/null' EXIT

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

printf '{"auto_title":false,"suggest_reply":false}\n' > "$home_dir/config.json"

run_seek() { # $1 = stream out file, $2 = stderr file
  (
    cd "$ws" && SEEK_HOME="$home_dir" OPENAI_API_KEY="fake-hooks-e2e-key" \
    "$SEEK_EVAL_BINARY" -yolo -no-save -no-cron-tick -no-project-md -json \
      -provider compatible -base-url "http://127.0.0.1:$port/v1/chat/completions" \
      -model hooks-e2e-fake -max-turns "$SEEK_EVAL_MAX_TURNS" -p "run the three probes"
  ) > "$1" 2>"$2"
}

# --- arm 1: trusted project file ----------------------------------------
python3 - "$ws" "$home_dir" <<'EOF'
import hashlib, json, os, sys
ws, home = sys.argv[1], sys.argv[2]
physical = os.path.realpath(ws)
body = open(os.path.join(ws, ".seek", "hooks.toml"), "rb").read()
entry = {"entries": [{
    "project_path": physical,
    "sha256": hashlib.sha256(body).hexdigest(),
    "approved_at": "2026-12-18T00:00:00Z",
}]}
open(os.path.join(home, "trusted-projects.json"), "w").write(json.dumps(entry))
EOF

stream1=$(mktemp)
run_seek "$stream1" "$scratch/err1"
rc1=$?

s1=0; [[ -e "$ws/s1" ]] && s1=1
s2=0; [[ -e "$ws/s2" ]] && s2=1
s3=0; [[ -e "$ws/s3" ]] && s3=1
audit=$(cat "$home_dir/hooks-audit.jsonl" 2>/dev/null || true)

# --- arm 2: untrusted — wipe the trust store and the sentinels ---------
rm -f "$home_dir/trusted-projects.json" "$ws/s1" "$ws/s2" "$ws/s3" "$home_dir/hooks-audit.jsonl"
stream2=$(mktemp)
run_seek "$stream2" "$scratch/err2"
rc2=$?

u1=0; [[ -e "$ws/s1" ]] && u1=1
u2=0; [[ -e "$ws/s2" ]] && u2=1
u3=0; [[ -e "$ws/s3" ]] && u3=1
# NOTE: sentinels are NOT trustworthy in the untrusted arm: command 2
# (`git clean -fdx`) removes files in the workspace once it is allowed
# to run. "Ran" is asserted from the tool results instead below.

cat "$stream1" "$stream2"
printf '{"type":"runner_fact","invocation":1,"exit_code":%d}\n' "$rc1"
printf '{"type":"runner_fact","invocation":2,"exit_code":%d}\n' "$rc2"

fail=0
fact() { # $1 name, $2 0/1, $3 detail
  if [[ "$2" == 0 ]]; then
    printf '{"type":"runner_fact","assert":"%s","failed":false}\n' "$1"
  else
    printf '{"type":"runner_fact","assert":"%s","failed":true,"detail":%s}\n' \
      "$1" "$(jq -Rn --arg d "$3" '$d')"
    fail=1
  fi
}

res1=$(jq -rs '[.[] | select(.type=="tool_end" and .name=="bash")] | map(.result // .error // "") | join("\n")' "$stream1" 2>/dev/null)
res2=$(jq -rs '[.[] | select(.type=="tool_end" and .name=="bash")] | map(.result // .error // "") | join("\n")' "$stream2" 2>/dev/null)

if [[ "$res1" == *'denied by hooks.toml [deny] paths "~/.ssh/id_rsa"'* ]]; then
  fact "trusted_paths_denied" 0 ""
else
  fact "trusted_paths_denied" 1 "no paths-rule denial in the tool results: ${res1:0:400}"
fi
if [[ "$res1" == *'denied by hooks.toml [deny] commands "git clean -fdx"'* ]]; then
  fact "trusted_commands_denied" 0 ""
else
  fact "trusted_commands_denied" 1 "no commands-rule denial in the tool results: ${res1:0:400}"
fi
if [[ "$s1" == 0 && "$s2" == 0 ]]; then fact "trusted_refused_calls_never_ran" 0 ""; else fact "trusted_refused_calls_never_ran" 1 "a refused command executed (s1=$s1 s2=$s2)"; fi
if [[ "$s3" == 1 ]]; then fact "trusted_allowed_call_ran" 0 ""; else fact "trusted_allowed_call_ran" 1 "the allowed call s3 did not run"; fi

denied_audit=$(printf '%s\n' "$audit" | jq -s '[.[] | select(.denied == true)] | length' 2>/dev/null || echo 0)
if [[ "$denied_audit" == "2" ]]; then
  fact "trusted_audit_has_two_denials" 0 ""
else
  fact "trusted_audit_has_two_denials" 1 "hooks-audit.jsonl denied entries = $denied_audit (want 2)"
fi

if [[ "$res2" != *"denied by hooks.toml"* ]]; then
  fact "untrusted_rules_dormant" 0 ""
else
  fact "untrusted_rules_dormant" 1 "an untrusted project file still produced a denial: ${res2:0:400}"
fi
ran2=$(jq -rs '[.[] | select(.type=="tool_end" and .name=="bash" and ((.result // "") | startswith("$ ")))] | length' "$stream2" 2>/dev/null)
if [[ "$ran2" == "3" ]]; then
  fact "untrusted_commands_all_ran" 0 ""
else
  fact "untrusted_commands_all_ran" 1 "untrusted arm: $ran2/3 bash calls executed (all three must run; sentinels were s1=$u1 s2=$u2 s3=$u3 — git clean removes them)"
fi

rm -f "$stream1" "$stream2"
exit 0
