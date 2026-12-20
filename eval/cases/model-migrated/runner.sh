#!/usr/bin/env bash
# runner.sh — model-migrated (record_only, fake-key).
#
# WHAT IT PROBES
#
# A retired model id (HTTP 410 ModelDeprecated) must not kill the turn:
# llm.ModelDeprecatedError carries the vendor's replacement, pkg/agent
# migrates once per turn and re-issues on the same attempt slot, and the
# `--json` lane emits a `model_migrated` line (ccec3b75). The saved
# session header must name the NEW id — a resume on the dead id would hit
# 410 on its first request.
#
# Shape: one `seek -yolo -json` run (session SAVED) against
# eval/tools/fake_fault_endpoint.py (FAULT=retire, fake key, $0 API). The
# endpoint answers 410 for RETIRED (longcat-2.5-free) with the gateway
# envelope naming REPLACEMENT (longcat-2.5), then streams a clean reply
# for anything else, logging every POST to LOG.
#
# Assertions (runner_fact lines, counted by runner_assert_failures):
#   migrated_line_present       exactly one model_migrated line:
#                               from_model=longcat-2.5-free,
#                               model=longcat-2.5, reason has "deprecated"
#   replacement_text_streamed   a text_delta "MIGRATED OK" reached stdout
#   session_header_migrated     sessions/*.jsonl line 1 has model=longcat-2.5
#   wire_old_then_new           LOG has exactly two POSTs, in order:
#                               old id 410 → new id 200
#   raw_envelope_absent         stderr carries neither "ModelDeprecated" nor
#                               `"metadata"` (the raw JSON was typed away)
#   no_error_line               stdout has no `error` line
#   exit_zero                   the process exited 0
#
# Env contract (eval/run.sh): SEEK_EVAL_BINARY, SEEK_EVAL_REPO_ROOT,
# SEEK_EVAL_PROMPT_FILE, SEEK_EVAL_MAX_TURNS. Lane args are deliberately
# NOT forwarded: the scripted endpoint is the model here.
set -u

scratch="$SEEK_EVAL_REPO_ROOT/eval/tmp/model-migrated"
rm -rf "$scratch"
home_dir="$scratch/home"
ws="$scratch/ws"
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
FAULT=retire RETIRED="longcat-2.5-free" REPLACEMENT="longcat-2.5" TEXT="MIGRATED OK" \
  PORT="$port" LOG="$endpoint_log" \
  python3 "$SEEK_EVAL_REPO_ROOT/eval/tools/fake_fault_endpoint.py" \
  >"$scratch/endpoint.py.log" 2>&1 &
endpoint_pid=$!
trap 'kill "$endpoint_pid" 2>/dev/null; wait "$endpoint_pid" 2>/dev/null' EXIT

ready=0
for _ in $(seq 1 40); do
  # GET (not POST): do_GET is unimplemented so the 501 response proves the
  # socket is up without adding a fake POST to the wire-order log.
  if curl -s -o /dev/null -m 2 "http://127.0.0.1:$port/"; then
    ready=1
    break
  fi
  sleep 0.25
done
if [[ "$ready" != 1 ]]; then
  printf '{"type":"runner_fact","assert":"runner_precondition","failed":true,"detail":"fixture endpoint never came up on port %s (log: %s)"}\n' "$port" "$scratch/endpoint.py.log"
  printf '{"type":"runner_fact","invocation":0,"exit_code":64}\n'
  exit 64
fi

stream=$(mktemp)
(
  cd "$ws" && SEEK_HOME="$home_dir" OPENAI_API_KEY="fake-migrated-e2e-key" \
  SEEK_NO_WEBFETCH=1 SEEK_NO_WEBSEARCH=1 SEEK_AUTO_DISTILL=0 \
  "$SEEK_EVAL_BINARY" -yolo -no-cron-tick -no-project-md -json \
    -provider compatible -base-url "http://127.0.0.1:$port/v1/chat/completions" \
    -provider-name "Fault" -model "longcat-2.5-free" \
    -max-turns "$SEEK_EVAL_MAX_TURNS" -p "say hello"
) >"$stream" 2>"$scratch/err"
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

# --- migrated_line_present ----------------------------------------------
mig=$(jq -rs '[.[] | select(.type=="model_migrated")] | length' "$stream" 2>/dev/null || echo 0)
from=$(jq -rs '[.[] | select(.type=="model_migrated")] | .[0].from_model // ""' "$stream" 2>/dev/null)
to=$(jq -rs '[.[] | select(.type=="model_migrated")] | .[0].model // ""' "$stream" 2>/dev/null)
reason=$(jq -rs '[.[] | select(.type=="model_migrated")] | .[0].reason // ""' "$stream" 2>/dev/null)
if [[ "$mig" == "1" && "$from" == "longcat-2.5-free" && "$to" == "longcat-2.5" && "$reason" == *"deprecated"* ]]; then
  fact "migrated_line_present" 0 ""
else
  fact "migrated_line_present" 1 "want one model_migrated longcat-2.5-free→longcat-2.5 with vendor wording, got count=$mig from=$from to=$to reason=$reason"
fi

# --- replacement_text_streamed -------------------------------------------
txt=$(jq -rs '[.[] | select(.type=="text_delta") | .delta // ""] | join("")' "$stream" 2>/dev/null)
if [[ "$txt" == *"MIGRATED OK"* ]]; then
  fact "replacement_text_streamed" 0 ""
else
  fact "replacement_text_streamed" 1 "replacement model's reply did not reach stdout: got ${txt:0:200}"
fi

# --- session_header_migrated --------------------------------------------
sess=$(find "$home_dir/sessions" -name '*.jsonl' 2>/dev/null | head -1)
if [[ -z "$sess" ]]; then
  fact "session_header_migrated" 1 "no session JSONL under the isolated SEEK_HOME"
else
  hdr_model=$(head -1 "$sess" | jq -r '.model // ""' 2>/dev/null)
  if [[ "$hdr_model" == "longcat-2.5" ]]; then
    fact "session_header_migrated" 0 ""
  else
    fact "session_header_migrated" 1 "saved session header model = '$hdr_model', want longcat-2.5"
  fi
fi

# --- wire_old_then_new ---------------------------------------------------
if [[ -f "$endpoint_log" ]]; then
  wire=$(jq -s '[.[] | {model, status}]' "$endpoint_log" 2>/dev/null)
  n=$(printf '%s' "$wire" | jq 'length' 2>/dev/null || echo 0)
  m1=$(printf '%s' "$wire" | jq -r '.[0].model // ""' 2>/dev/null)
  s1=$(printf '%s' "$wire" | jq -r '.[0].status // 0' 2>/dev/null)
  m2=$(printf '%s' "$wire" | jq -r '.[1].model // ""' 2>/dev/null)
  s2=$(printf '%s' "$wire" | jq -r '.[1].status // 0' 2>/dev/null)
  if [[ "$n" == "2" && "$m1" == "longcat-2.5-free" && "$s1" == "410" && "$m2" == "longcat-2.5" && "$s2" == "200" ]]; then
    fact "wire_old_then_new" 0 ""
  else
    fact "wire_old_then_new" 1 "wire sequence = $wire (want exactly old 410 → new 200)"
  fi
else
  fact "wire_old_then_new" 1 "no endpoint LOG (the fixture never saw a POST)"
fi

# --- raw_envelope_absent -------------------------------------------------
err_text=$(cat "$scratch/err" 2>/dev/null)
if [[ "$err_text" != *"ModelDeprecated"* && "$err_text" != *'"metadata"'* && "$stream" != *'"metadata"'* ]]; then
  fact "raw_envelope_absent" 0 ""
else
  fact "raw_envelope_absent" 1 "the raw 410 JSON envelope leaked to stdout/stderr"
fi

# --- no_error_line -------------------------------------------------------
nerr=$(jq -rs '[.[] | select(.type=="error")] | length' "$stream" 2>/dev/null || echo 0)
if [[ "$nerr" == "0" ]]; then
  fact "no_error_line" 0 ""
else
  fact "no_error_line" 1 "stdout carried $nerr error line(s): the migration should keep the turn alive"
fi

# --- exit_zero -----------------------------------------------------------
if [[ "$rc" == "0" ]]; then
  fact "exit_zero" 0 ""
else
  fact "exit_zero" 1 "seek exited $rc (stderr: ${err_text:0:200})"
fi

rm -f "$stream"
exit 0
