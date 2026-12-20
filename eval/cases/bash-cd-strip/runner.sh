#!/usr/bin/env bash
# runner.sh — bash-cd-strip (record_only, fake-key).
#
# WHAT IT PROBES
#
# The bash tool's redundant-`cd` stripping (internal/tools/bash/stripcd.go,
# wired in Execute / formatResult). A leading `cd <session cwd> && <cmd>`
# is dropped before the shell sees it and the result header says
# "ran without the redundant `cd` prefix"; a cd to ANOTHER directory and a
# `cd X; cmd` (semicolon) control flow are left intact.
#
# Shape: one `seek -yolo -no-save -json` run against
# eval/tools/fake_scripted_endpoint.py (fake key, $0 API). The scripted
# model issues three bash calls with $ws as the session cwd:
#   1. cd $ws && echo inside-ok   → prefix stripped; echo runs in $ws
#   2. cd $other && pwd           → kept; pwd prints $other
#   3. cd $ws; echo semi          → kept (semicolon); echoes semi
#
# Assertions (runner_fact lines, counted by runner_assert_failures):
#   bash_calls              exactly three bash tool_ends
#   redundant_cd_stripped   #1 header has the marker, echoes the ORIGINAL
#                           `$ cd ... && echo inside-ok`, output has inside-ok
#   foreign_cd_kept         #2 has no marker and its output contains $other
#   semicolon_cd_kept       #3 has no marker and contains semi
#
# Env contract (eval/run.sh): SEEK_EVAL_BINARY, SEEK_EVAL_REPO_ROOT,
# SEEK_EVAL_PROMPT_FILE, SEEK_EVAL_MAX_TURNS. Lane args are deliberately
# NOT forwarded: the scripted endpoint is the model here.
set -u

scratch="$SEEK_EVAL_REPO_ROOT/eval/tmp/bash-cd-strip"
rm -rf "$scratch"
home_dir="$scratch/home"
ws="$scratch/ws"
other="$scratch/other"
mkdir -p "$home_dir" "$ws" "$other"

port=$(python3 - <<'EOF'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
EOF
)

endpoint_log="$scratch/endpoint.log"
SCRIPT=$(python3 - "$ws" "$other" <<'EOF'
import json, sys
ws, other = sys.argv[1], sys.argv[2]
print(json.dumps([
    {"tool": "bash", "args": {"command": "cd %s && echo inside-ok" % ws}},
    {"tool": "bash", "args": {"command": "cd %s && pwd" % other}},
    {"tool": "bash", "args": {"command": "cd %s; echo semi" % ws}},
]))
EOF
)
SCRIPT="$SCRIPT" FINAL="CD-STRIP-E2E-DONE" PORT="$port" \
  python3 "$SEEK_EVAL_REPO_ROOT/eval/tools/fake_scripted_endpoint.py" \
  >"$endpoint_log" 2>&1 &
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

stream=$(mktemp)
(
  cd "$ws" && SEEK_HOME="$home_dir" OPENAI_API_KEY="fake-cd-strip-e2e-key" \
  "$SEEK_EVAL_BINARY" -yolo -no-save -no-cron-tick -no-project-md -json \
    -provider compatible -base-url "http://127.0.0.1:$port/v1/chat/completions" \
    -model cd-strip-e2e-fake -max-turns "$SEEK_EVAL_MAX_TURNS" -p "run the probes"
) > "$stream" 2>"$scratch/err"
rc=$?

cat "$stream"
printf '{"type":"runner_fact","invocation":1,"exit_code":%d}\n' "$rc"

fact() { # $1 name, $2 0/1, $3 detail
  if [[ "$2" == 0 ]]; then
    printf '{"type":"runner_fact","assert":"%s","failed":false}\n' "$1"
  else
    printf '{"type":"runner_fact","assert":"%s","failed":true,"detail":%s}\n' \
      "$1" "$(jq -Rn --arg d "$3" '$d')"
  fi
}

n=$(jq -rs '[.[] | select(.type=="tool_end" and .name=="bash")] | length' "$stream" 2>/dev/null || echo 0)
if [[ "$n" == "3" ]]; then fact "bash_calls" 0 ""; else fact "bash_calls" 1 "bash tool_ends = $n (want 3)"; fi

r1=$(jq -rs '[.[] | select(.type=="tool_end" and .name=="bash")] | .[0] | (.result // .error // "")' "$stream" 2>/dev/null)
if [[ "$r1" == *'ran without the redundant `cd` prefix'* && "$r1" == *"\$ cd $ws && echo inside-ok"* && "$r1" == *"inside-ok"* ]]; then
  fact "redundant_cd_stripped" 0 ""
else
  fact "redundant_cd_stripped" 1 "redundant cd into session cwd must be stripped (marker + original echo + output): ${r1:0:300}"
fi

r2=$(jq -rs '[.[] | select(.type=="tool_end" and .name=="bash")] | .[1] | (.result // .error // "")' "$stream" 2>/dev/null)
if [[ "$r2" != *'ran without the redundant `cd` prefix'* && "$r2" == *"$other"* ]]; then
  fact "foreign_cd_kept" 0 ""
else
  fact "foreign_cd_kept" 1 "a cd into another directory must be kept intact: ${r2:0:300}"
fi

r3=$(jq -rs '[.[] | select(.type=="tool_end" and .name=="bash")] | .[2] | (.result // .error // "")' "$stream" 2>/dev/null)
if [[ "$r3" != *'ran without the redundant `cd` prefix'* && "$r3" == *"semi"* ]]; then
  fact "semicolon_cd_kept" 0 ""
else
  fact "semicolon_cd_kept" 1 "a `cd X; cmd` semicolon chain must not be stripped: ${r3:0:300}"
fi

rm -f "$stream"
exit 0
