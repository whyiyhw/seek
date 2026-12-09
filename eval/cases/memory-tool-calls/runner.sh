#!/usr/bin/env bash
# runner.sh — memory-tool-calls (card c_pqagvp). Deterministic, fake-key,
# zero API spend: the "model" is eval/tools/fake_memory_endpoint.py, so
# what this case measures is the TOOLCHAIN — that memory_remember and
# memory_recall stay mounted under `-memory rw`, still accept exactly
# the argument shape their (slimmed) schemas declare, and still return
# their documented wire text.
#
# Why a runner instead of the default invocation: the case needs its own
# endpoint, its own isolated SEEK_HOME (the memory project must not
# accumulate the machine's real M index) and an explicit `-memory rw`
# (the memorytools are mounted only in that mode; absent --memory
# already means rw, this pins it).
#
# Assertions (runner_fact lines, consumed by eval/run.sh's
# runner_assert_failures / nonzero_exits):
#   remember_result_text   memory_remember's tool_end result contains
#                          `remembered "<name>" in project memory`
#   recall_result_body     memory_recall's tool_end result carries the
#                          entry's content (the full-body path, i.e. the
#                          name branch, not the query listing)
#   no_denied              zero permission-denied tool_ends
#
# Env contract (eval/run.sh): SEEK_EVAL_BINARY, SEEK_EVAL_REPO_ROOT,
# SEEK_EVAL_PROMPT_FILE, SEEK_EVAL_MAX_TURNS. Lane args are deliberately
# NOT forwarded: the fixture endpoint is the model here, by construction
# (same split as plan-e2e).
set -u

scratch="$SEEK_EVAL_REPO_ROOT/eval/tmp/memory-tool-calls"
home_dir="$scratch/home"
ws="$scratch/ws"
rm -rf "$scratch"
mkdir -p "$home_dir" "$ws"

port=$(python3 - <<'EOF'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
EOF
)

endpoint_log="$scratch/endpoint.log"
PORT="$port" python3 "$SEEK_EVAL_REPO_ROOT/eval/tools/fake_memory_endpoint.py" \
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
  # A silent early exit hands run.sh an EMPTY stream: every metric reads
  # 0 and the bounds vacuously PASS. Plant failed facts instead.
  printf '{"type":"runner_fact","assert":"runner_precondition","failed":true,"detail":"fixture endpoint never came up on port %s (log: %s)"}\n' "$port" "$endpoint_log"
  printf '{"type":"runner_fact","invocation":0,"exit_code":64}\n'
  exit 64
fi

prompt=$(cat "$SEEK_EVAL_PROMPT_FILE")
stream=$(mktemp)

# -memory rw pins the mount; -yolo passes the memory_remember gate
# (PrefYolo) so the scripted driver never needs a picker. -no-save keeps
# the isolated SEEK_HOME's sessions dir empty; the transcript is stdout.
(
  cd "$ws"
  SEEK_HOME="$home_dir" OPENAI_API_KEY="fake-memory-e2e-key" \
  "$SEEK_EVAL_BINARY" -yolo -no-save -no-cron-tick -no-project-md -json \
    -memory rw -max-turns "$SEEK_EVAL_MAX_TURNS" \
    -provider compatible -base-url "http://127.0.0.1:$port/v1/chat/completions" \
    -model memory-e2e-fake -p "$prompt"
) > "$stream" 2>/dev/null
seek_rc=$?

# --- assertions ---------------------------------------------------------
fail=0
remember_text=""
if [[ -s "$stream" ]]; then
  remember_text=$(jq -rs '
    [ .[] | select(.type=="tool_end" and .name=="memory_remember") ] | .[0]
    | ((.result // "") + " " + (.error // ""))' "$stream" 2>/dev/null)
  recall_text=$(jq -rs '
    [ .[] | select(.type=="tool_end" and .name=="memory_recall") ] | .[0]
    | ((.result // "") + " " + (.error // ""))' "$stream" 2>/dev/null)
else
  recall_text=""
fi

if [[ "$remember_text" == *'remembered "eval-memory-entry" in project memory'* ]]; then
  printf '{"type":"runner_fact","assert":"remember_result_text","failed":false}\n'
else
  printf '{"type":"runner_fact","assert":"remember_result_text","failed":true,"detail":%s}\n' \
    "$(jq -Rn --arg d "${remember_text:0:300}" '$d')"
  fail=1
fi

if [[ "$recall_text" == *"Decided JSONL over protobuf"* && "$recall_text" == *"JSONL is the session format"* ]]; then
  printf '{"type":"runner_fact","assert":"recall_result_body","failed":false}\n'
else
  printf '{"type":"runner_fact","assert":"recall_result_body","failed":true,"detail":%s}\n' \
    "$(jq -Rn --arg d "${recall_text:0:300}" '$d')"
  fail=1
fi

denied=$(jq -s '[.[] | select(.type=="tool_end" and (.error // "" | contains("permission denied")))] | length' "$stream" 2>/dev/null || echo 1)
if [[ "$denied" == "0" ]]; then
  printf '{"type":"runner_fact","assert":"no_denied","failed":false}\n'
else
  printf '{"type":"runner_fact","assert":"no_denied","failed":true,"detail":"denied tool_ends: %s"}\n' "$denied"
  fail=1
fi

# The transcript is stdout's payload for the metrics (tool_start counts
# etc.); the facts above ride on top of it.
cat "$stream"
printf '{"type":"runner_fact","invocation":1,"exit_code":%d}\n' "$seek_rc"
[[ "$fail" == "0" ]] || printf '{"type":"runner_fact","assert":"memory_case","failed":true,"detail":"one or more assertions failed"}\n'
rm -f "$stream"
exit 0
