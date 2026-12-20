#!/usr/bin/env bash
# runner.sh — read-explicit-limit (record_only, fake-key).
#
# WHAT IT PROBES
#
# The read tool's small-file whole-read fast path honoring an explicit
# `limit` (fix landed 2026-12-19, commit 5aa7a46d: `whole := !limitGiven
# && size <= wholeReadBytes`). Before the fix, a 150-line file (well
# under 32 KiB) asked for with limit=10 came back whole — measured 48%
# of reads in the 2026-12-18/19 transcripts returned more lines than the
# caller asked for.
#
# Shape: one `seek -yolo -no-save -json` run against
# eval/tools/fake_scripted_endpoint.py (fake key, $0 API). The scripted
# model issues two reads on a 150-line fixture file in a scratch ws:
#   1. read(path, limit=10)  → 10 lines, TRUNCATED, no line011
#   2. read(path, limit=200) → 150 lines, EOF at line 150, no TRUNCATED
#
# Assertions (runner_fact lines, counted by runner_assert_failures):
#   read_calls                     exactly two read tool_ends
#   small_limit_ten_honored        header says 10 lines emitted + TRUNCATED
#                                  and body lacks line011
#   small_limit_two_hundred_eof    header says 150 lines emitted + EOF at
#                                  line 150 and no TRUNCATED
#
# Env contract (eval/run.sh): SEEK_EVAL_BINARY, SEEK_EVAL_REPO_ROOT,
# SEEK_EVAL_PROMPT_FILE, SEEK_EVAL_MAX_TURNS. Lane args are deliberately
# NOT forwarded: the scripted endpoint is the model here.
set -u

scratch="$SEEK_EVAL_REPO_ROOT/eval/tmp/read-explicit-limit"
rm -rf "$scratch"
home_dir="$scratch/home"
ws="$scratch/ws"
mkdir -p "$home_dir" "$ws"

fixture="$ws/long.txt"
: > "$fixture"
i=1
while [ "$i" -le 150 ]; do
  printf 'line%03d\n' "$i" >> "$fixture"
  i=$((i + 1))
done

port=$(python3 - <<'EOF'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
EOF
)

endpoint_log="$scratch/endpoint.log"
SCRIPT=$(python3 - "$fixture" <<'EOF'
import json, sys
p = sys.argv[1]
print(json.dumps([
    {"tool": "read", "args": {"path": p, "limit": 10}},
    {"tool": "read", "args": {"path": p, "limit": 200}},
]))
EOF
)
SCRIPT="$SCRIPT" FINAL="READ-LIMIT-E2E-DONE" PORT="$port" \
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
  cd "$ws" && SEEK_HOME="$home_dir" OPENAI_API_KEY="fake-read-limit-e2e-key" \
  "$SEEK_EVAL_BINARY" -yolo -no-save -no-cron-tick -no-project-md -json \
    -provider compatible -base-url "http://127.0.0.1:$port/v1/chat/completions" \
    -model read-limit-e2e-fake -max-turns "$SEEK_EVAL_MAX_TURNS" -p "read the fixture"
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

# --- read_calls: exactly two read tool_ends -----------------------------
nreads=$(jq -rs '[.[] | select(.type=="tool_end" and .name=="read")] | length' "$stream" 2>/dev/null || echo 0)
if [[ "$nreads" == "2" ]]; then
  fact "read_calls" 0 ""
else
  fact "read_calls" 1 "read tool_ends = $nreads (want 2)"
fi

# --- first read: limit=10 on a 150-line small file ----------------------
res1=$(jq -rs '[.[] | select(.type=="tool_end" and .name=="read")] | .[0] | (.result // .error // "")' "$stream" 2>/dev/null)
if [[ "$res1" == *"10 lines emitted"* && "$res1" == *"TRUNCATED"* && "$res1" != *"line011"* ]]; then
  fact "small_limit_ten_honored" 0 ""
else
  fact "small_limit_ten_honored" 1 "limit=10 on a small file not honored (want '10 lines emitted'+TRUNCATED, no line011): ${res1:0:300}"
fi

# --- second read: limit=200 covering the whole file ----------------------
res2=$(jq -rs '[.[] | select(.type=="tool_end" and .name=="read")] | .[1] | (.result // .error // "")' "$stream" 2>/dev/null)
if [[ "$res2" == *"150 lines emitted"* && "$res2" == *"EOF at line 150"* && "$res2" != *"TRUNCATED"* ]]; then
  fact "small_limit_two_hundred_eof" 0 ""
else
  fact "small_limit_two_hundred_eof" 1 "limit=200 on a 150-line file should reach EOF with no TRUNCATED: ${res2:0:300}"
fi

rm -f "$stream"
exit 0
