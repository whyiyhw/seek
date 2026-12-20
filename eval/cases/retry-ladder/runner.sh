#!/usr/bin/env bash
# runner.sh — retry-ladder (record_only, fake-key).
#
# WHAT IT PROBES
#
# The shared transport retry ladder (pkg/retry, commit 7ddf271f): one
# attempt pool spans the OpenAI-compatible client's open phase and its
# stream-read phase, and a single transient break must not kill the round.
# Two arms, mirroring cmd/seek/openai_lane_retry_e2e_test.go:
#   open — the socket dies before any status line (openStream re-issues)
#   body — SSE headers land, then zero events (pumpStream re-opens)
#
# Shape: two `seek -yolo -no-save -json` runs against
# eval/tools/fake_fault_endpoint.py (FAULT=transient, fake key, $0 API),
# each with its own endpoint instance and LOG. SEEK_LLM_TRACE=1 turns the
# silent recovery into one stderr line — the operator-visible record.
#
# Assertions (runner_fact lines, counted by runner_assert_failures), per
# arm (prefix open_/body_):
#   <arm>_recovered_text         text_delta "recovered" reached stdout
#   <arm>_turn_stopped           turn_end finish_reason=stop
#   <arm>_agent_end              exactly one agent_end
#   <arm>_wire_two_posts         endpoint LOG holds exactly 2 POSTs
#   <arm>_trace_single_retry     stderr has exactly 1 `[llm-trace] retry`
#                                line and it names the phase (open/reopen)
#   <arm>_no_error_line          no `error` line on stdout
#   exit_zero_<arm>              seek exited 0
#
# Env contract (eval/run.sh): SEEK_EVAL_BINARY, SEEK_EVAL_REPO_ROOT,
# SEEK_EVAL_PROMPT_FILE, SEEK_EVAL_MAX_TURNS. Lane args are deliberately
# NOT forwarded: the scripted endpoint is the model here.
set -u

scratch="$SEEK_EVAL_REPO_ROOT/eval/tmp/retry-ladder"
rm -rf "$scratch"
mkdir -p "$scratch"

# Globals set by run_arm (bash 3.2: no namerefs).
arm_rc=0
arm_skip=""

port_of() {
  python3 - <<'EOF'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
EOF
}

wait_up() { # $1 port
  for _ in $(seq 1 40); do
    if curl -s -o /dev/null -m 2 "http://127.0.0.1:$1/"; then
      return 0
    fi
    sleep 0.25
  done
  return 1
}

# fact NAME FLAG DETAIL  (FLAG: 0 pass, 1 fail)
fact() {
  if [[ "$2" == 0 ]]; then
    printf '{"type":"runner_fact","assert":"%s","failed":false}\n' "$1"
  else
    printf '{"type":"runner_fact","assert":"%s","failed":true,"detail":%s}\n' \
      "$1" "$(jq -Rn --arg d "$3" '$d')"
  fi
}

# run_arm NAME FAIL_MODE — starts its own endpoint, runs seek, sets arm_rc
run_arm() {
  local arm="$1" mode="$2"
  local dir="$scratch/$arm"
  local home_dir="$dir/home" ws="$dir/ws"
  mkdir -p "$home_dir" "$ws"
  local port; port=$(port_of)
  arm_rc=0; arm_skip=""

  FAULT=transient FAIL_MODE="$mode" TEXT="recovered" PORT="$port" LOG="$dir/wire.log" \
    python3 "$SEEK_EVAL_REPO_ROOT/eval/tools/fake_fault_endpoint.py" \
    >"$dir/endpoint.py.log" 2>&1 &
  local ep=$!
  if ! wait_up "$port"; then
    kill "$ep" 2>/dev/null; wait "$ep" 2>/dev/null
    arm_skip="fixture endpoint never came up on port $port ($(cat "$dir/endpoint.py.log" 2>/dev/null | head -c 200))"
    return 0
  fi

  (
    cd "$ws" && SEEK_HOME="$home_dir" OPENAI_API_KEY="fake-retry-e2e-key" \
    SEEK_NO_WEBFETCH=1 SEEK_NO_WEBSEARCH=1 SEEK_AUTO_DISTILL=0 SEEK_LLM_TRACE=1 \
    "$SEEK_EVAL_BINARY" -yolo -no-save -no-cron-tick -no-project-md -json \
      -provider compatible -base-url "http://127.0.0.1:$port/v1/chat/completions" \
      -provider-name "Fault" -model "fault-model" \
      -max-turns "$SEEK_EVAL_MAX_TURNS" -p "say hello"
  ) >"$dir/stream.jsonl" 2>"$dir/err"
  arm_rc=$?
  kill "$ep" 2>/dev/null; wait "$ep" 2>/dev/null
  return 0
}

check_arm() { # ARM FAIL_MODE
  local arm="$1" mode="$2"
  local dir="$scratch/$arm"
  local stream="$dir/stream.jsonl" errf="$dir/err" log="$dir/wire.log"
  local err_text; err_text=$(cat "$errf" 2>/dev/null)

  cat "$stream"
  printf '{"type":"runner_fact","invocation":1,"exit_code":%d}\n' "$arm_rc"

  if [[ -n "$arm_skip" ]]; then
    fact "${arm}_endpoint_up" 1 "$arm_skip"
    return 0
  fi

  local txt; txt=$(jq -rs '[.[] | select(.type=="text_delta") | .delta // ""] | join("")' "$stream" 2>/dev/null)
  if [[ "$txt" == *"recovered"* ]]; then fact "${arm}_recovered_text" 0 ""; else fact "${arm}_recovered_text" 1 "text_delta did not carry recovered: ${txt:0:200}"; fi

  local fin; fin=$(jq -rs '[.[] | select(.type=="turn_end")] | .[0].finish_reason // ""' "$stream" 2>/dev/null)
  if [[ "$fin" == "stop" ]]; then fact "${arm}_turn_stopped" 0 ""; else fact "${arm}_turn_stopped" 1 "turn_end finish_reason = '$fin', want stop"; fi

  local ends; ends=$(jq -rs '[.[] | select(.type=="agent_end")] | length' "$stream" 2>/dev/null || echo 0)
  if [[ "$ends" == "1" ]]; then fact "${arm}_agent_end" 0 ""; else fact "${arm}_agent_end" 1 "agent_end count = $ends, want 1"; fi

  local posts=0
  if [[ -f "$log" ]]; then posts=$(jq -s 'length' "$log" 2>/dev/null || echo 0); fi
  if [[ "$posts" == "2" ]]; then fact "${arm}_wire_two_posts" 0 ""; else fact "${arm}_wire_two_posts" 1 "endpoint saw $posts POSTs, want 2 (one fault + one retry)"; fi

  local traces; traces=$(printf '%s\n' "$err_text" | grep -c '^\[llm-trace\] retry' || true)
  local first; first=$(printf '%s\n' "$err_text" | grep '^\[llm-trace\] retry' | head -1)
  local want="open"; [[ "$mode" == "body" ]] && want="reopen"
  if [[ "$traces" == "1" && "$first" == *"($want)"* ]]; then
    fact "${arm}_trace_single_retry" 0 ""
  else
    fact "${arm}_trace_single_retry" 1 "stderr retry lines=$traces first='$first' (want exactly one naming ($want))"
  fi

  local nerr; nerr=$(jq -rs '[.[] | select(.type=="error")] | length' "$stream" 2>/dev/null || echo 0)
  if [[ "$nerr" == "0" ]]; then fact "${arm}_no_error_line" 0 ""; else fact "${arm}_no_error_line" 1 "stdout carried $nerr error line(s)"; fi

  if [[ "$arm_rc" == 0 ]]; then fact "exit_zero_${arm}" 0 ""; else fact "exit_zero_${arm}" 1 "seek exited $arm_rc (stderr: ${err_text:0:200})"; fi
}

run_arm open open
check_arm open open
run_arm body body
check_arm body body

exit 0
