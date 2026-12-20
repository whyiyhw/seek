#!/usr/bin/env bash
# runner.sh — tool-arg-maxima (record_only, fake-key).
#
# WHAT IT PROBES
#
# The runtime guards behind the schema-maxima sweep (commit 4e632855):
# every size-bearing parameter carries a JSON Schema maximum / maxItems,
# and Execute rejects an over-ceiling value with a clear in-band error
# instead of clamping silently.
#
# Shape: one `seek -yolo -no-save -memory rw -json` run against
# eval/tools/fake_scripted_endpoint.py (fake key, $0 API) in a scratch
# workspace. The scripted model issues five oversized calls:
#   1. read  offset=1000001                (max 1000000)
#   2. read  limit=201                     (max 200)
#   3. git   subcommand=log, args × 33     (max 32)
#   4. edit  expected_replacements=1001    (max 1000)
#   5. memory_remember with 11 tags        (max 10)
#
# Assertions (runner_fact lines, counted by runner_assert_failures):
#   read_offset_rejected          error contains "offset=1000001 exceeds maximum (1000000)"
#   read_limit_rejected           error contains "limit=201 exceeds maximum (200)"
#   git_args_rejected             error contains "too many args (got 33, max 32)"
#   edit_replacements_rejected    error contains "expected_replacements=1001 exceeds maximum (1000)"
#   memory_tags_rejected          error contains "too many tags (got 11, max 10)"
#
# Env contract (eval/run.sh): SEEK_EVAL_BINARY, SEEK_EVAL_REPO_ROOT,
# SEEK_EVAL_PROMPT_FILE, SEEK_EVAL_MAX_TURNS. Lane args are deliberately
# NOT forwarded: the scripted endpoint is the model here.
set -u

scratch="$SEEK_EVAL_REPO_ROOT/eval/tmp/tool-arg-maxima"
rm -rf "$scratch"
home_dir="$scratch/home"
ws="$scratch/ws"
mkdir -p "$home_dir" "$ws"

fixture="$ws/fixture.txt"
printf 'alpha\nbeta\ngamma\n' > "$fixture"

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
    {"tool": "read", "args": {"path": p, "offset": 1000001}},
    {"tool": "read", "args": {"path": p, "limit": 201}},
    {"tool": "git", "args": {"subcommand": "log", "args": ["--oneline"] * 33}},
    {"tool": "edit", "args": {"path": p, "old_string": "alpha", "new_string": "omega", "expected_replacements": 1001}},
    {"tool": "memory_remember", "args": {"name": "eval-maxima-entry", "tagline": "t", "content": "c",
                                          "tags": ["t%d" % i for i in range(11)]}},
]))
EOF
)
SCRIPT="$SCRIPT" FINAL="TOOL-ARG-MAXIMA-DONE" PORT="$port" \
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
  cd "$ws" && SEEK_HOME="$home_dir" OPENAI_API_KEY="fake-arg-maxima-e2e-key" \
  "$SEEK_EVAL_BINARY" -yolo -no-save -no-cron-tick -no-project-md -json -memory rw \
    -provider compatible -base-url "http://127.0.0.1:$port/v1/chat/completions" \
    -model arg-maxima-e2e-fake -max-turns "$SEEK_EVAL_MAX_TURNS" -p "call the tools"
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

# nth tool_end of a given tool name: err text ("error // result // """)
te() { # $1 name, $2 index (0-based)
  jq -rs --arg n "$1" --argjson i "$2" \
    '[.[] | select(.type=="tool_end" and .name==$n)] | .[$i] | ((.error // "") + " " + (.result // ""))' \
    "$stream" 2>/dev/null || true
}

r=$(te read 0)
if [[ "$r" == *"offset=1000001 exceeds maximum (1000000)"* ]]; then
  fact "read_offset_rejected" 0 ""
else
  fact "read_offset_rejected" 1 "read offset=1000001 must be rejected: ${r:0:200}"
fi
r=$(te read 1)
if [[ "$r" == *"limit=201 exceeds maximum (200)"* ]]; then
  fact "read_limit_rejected" 0 ""
else
  fact "read_limit_rejected" 1 "read limit=201 must be rejected: ${r:0:200}"
fi
r=$(te git 0)
if [[ "$r" == *"too many args (got 33, max 32)"* ]]; then
  fact "git_args_rejected" 0 ""
else
  fact "git_args_rejected" 1 "git args × 33 must be rejected: ${r:0:200}"
fi
r=$(te edit 0)
if [[ "$r" == *"expected_replacements=1001 exceeds maximum (1000)"* ]]; then
  fact "edit_replacements_rejected" 0 ""
else
  fact "edit_replacements_rejected" 1 "edit expected_replacements=1001 must be rejected: ${r:0:200}"
fi
r=$(te memory_remember 0)
if [[ "$r" == *"too many tags (got 11, max 10)"* ]]; then
  fact "memory_tags_rejected" 0 ""
else
  fact "memory_tags_rejected" 1 "memory_remember with 11 tags must be rejected: ${r:0:200}"
fi

rm -f "$stream"
exit 0
