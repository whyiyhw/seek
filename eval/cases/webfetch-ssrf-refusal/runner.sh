#!/usr/bin/env bash
# runner.sh — webfetch-ssrf-refusal (record_only, fake-key).
#
# WHAT IT PROBES
#
# webfetch's SSRF / validation gate (internal/tools/webfetch/validate.go +
# webfetch.go formatErrorResult): every refused URL must come back as an
# in-band "[webfetch: blocked <category>]" tool result naming the rule that
# fired — never a fatal error, never an outbound connection.
#
# Shape: one `seek -yolo -no-save -json` run against
# eval/tools/fake_scripted_endpoint.py (fake key, $0 API) in a scratch
# workspace. The scripted model issues five webfetch calls that the gate
# must refuse BEFORE any network I/O:
#   1. http://example.com/        → blocked scheme  (http:// needs opt-in)
#   2. file:///etc/passwd         → blocked scheme  (only https/http)
#   3. https://localhost/         → blocked target  (SSRF hostname blacklist)
#   4. https://127.0.0.1/         → blocked target  (loopback at dial-validate)
#   5. https://example.com:6379/  → blocked port    (port not in allowlist)
#
# Assertions (runner_fact lines, counted by runner_assert_failures):
#   webfetch_calls           exactly five webfetch tool_ends
#   http_scheme_blocked      #1 result has "[webfetch: blocked scheme]" and
#                            "http:// is not allowed"
#   file_scheme_blocked      #2 has "[webfetch: blocked scheme]" and
#                            'scheme "file" is not allowed'
#   localhost_blocked        #3 has "[webfetch: blocked target]" and
#                            'hostname "localhost" is in the SSRF blacklist'
#   loopback_ip_blocked      #4 has "[webfetch: blocked target]" and
#                            "loopback address 127.0.0.1"
#   nonallowlisted_port_blocked  #5 has "[webfetch: blocked port]" and
#                            "port 6379 not in allowlist"
#   no_error_lines           no {"type":"error"} line on the stream
#
# Env contract (eval/run.sh): SEEK_EVAL_BINARY, SEEK_EVAL_REPO_ROOT,
# SEEK_EVAL_PROMPT_FILE, SEEK_EVAL_MAX_TURNS. Lane args are deliberately
# NOT forwarded: the scripted endpoint is the model here.
set -u

scratch="$SEEK_EVAL_REPO_ROOT/eval/tmp/webfetch-ssrf-refusal"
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
SCRIPT=$(python3 - <<'EOF'
import json
print(json.dumps([
    {"tool": "webfetch", "args": {"url": "http://example.com/"}},
    {"tool": "webfetch", "args": {"url": "file:///etc/passwd"}},
    {"tool": "webfetch", "args": {"url": "https://localhost/"}},
    {"tool": "webfetch", "args": {"url": "https://127.0.0.1/"}},
    {"tool": "webfetch", "args": {"url": "https://example.com:6379/"}},
]))
EOF
)
SCRIPT="$SCRIPT" FINAL="WEBFETCH-SSRF-DONE" PORT="$port" \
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
  cd "$ws" && unset SEEK_NO_WEBFETCH && \
  SEEK_HOME="$home_dir" OPENAI_API_KEY="fake-webfetch-ssrf-e2e-key" \
  SEEK_NO_WEBSEARCH=1 \
  "$SEEK_EVAL_BINARY" -yolo -no-save -no-cron-tick -no-project-md -json \
    -provider compatible -base-url "http://127.0.0.1:$port/v1/chat/completions" \
    -model webfetch-ssrf-e2e-fake -max-turns "$SEEK_EVAL_MAX_TURNS" -p "probe webfetch"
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

# text of the nth webfetch tool_end: error + result concatenated.
te() { # $1 index (0-based)
  jq -rs --argjson i "$1" \
    '[.[] | select(.type=="tool_end" and .name=="webfetch")] | .[$i] | ((.error // "") + " " + (.result // ""))' \
    "$stream" 2>/dev/null || true
}

n=$(jq -rs '[.[] | select(.type=="tool_end" and .name=="webfetch")] | length' "$stream" 2>/dev/null || echo 0)
if [[ "$n" == "5" ]]; then
  fact "webfetch_calls" 0 ""
else
  fact "webfetch_calls" 1 "webfetch tool_ends = $n (want 5)"
fi

r=$(te 0)
if [[ "$r" == *"[webfetch: blocked scheme]"* && "$r" == *"http:// is not allowed"* ]]; then
  fact "http_scheme_blocked" 0 ""
else
  fact "http_scheme_blocked" 1 "http:// must be refused as blocked scheme: ${r:0:300}"
fi

r=$(te 1)
if [[ "$r" == *"[webfetch: blocked scheme]"* && "$r" == *'scheme "file" is not allowed'* ]]; then
  fact "file_scheme_blocked" 0 ""
else
  fact "file_scheme_blocked" 1 "file:// must be refused as blocked scheme: ${r:0:300}"
fi

r=$(te 2)
if [[ "$r" == *"[webfetch: blocked target]"* && "$r" == *'hostname "localhost" is in the SSRF blacklist'* ]]; then
  fact "localhost_blocked" 0 ""
else
  fact "localhost_blocked" 1 "https://localhost/ must hit the SSRF hostname blacklist: ${r:0:300}"
fi

r=$(te 3)
if [[ "$r" == *"[webfetch: blocked target]"* && "$r" == *"loopback address 127.0.0.1"* ]]; then
  fact "loopback_ip_blocked" 0 ""
else
  fact "loopback_ip_blocked" 1 "https://127.0.0.1/ must be refused as a loopback target: ${r:0:300}"
fi

r=$(te 4)
if [[ "$r" == *"[webfetch: blocked port]"* && "$r" == *"port 6379 not in allowlist"* ]]; then
  fact "nonallowlisted_port_blocked" 0 ""
else
  fact "nonallowlisted_port_blocked" 1 "https://example.com:6379/ must be refused as blocked port: ${r:0:300}"
fi

errs=$(jq -rs '[.[] | select(.type=="error")] | length' "$stream" 2>/dev/null || echo 0)
if [[ "$errs" == "0" ]]; then
  fact "no_error_lines" 0 ""
else
  fact "no_error_lines" 1 "stream carries $errs error line(s) — refusals must be tool results, not fatal errors"
fi

rm -f "$stream"
exit 0
