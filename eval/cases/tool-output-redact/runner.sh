#!/usr/bin/env bash
# runner.sh — tool-output-redact (record_only, fake-key).
#
# WHAT IT PROBES
#
# Output-side credential redaction (card c_ple2ns, internal/redact): a
# credential VALUE that a tool prints must not reach the model or the
# persisted session JSONL. The seam is buildToolResultMsg — every tool
# result passes through it on the way into deepseek.Message, which is
# both what the next request carries and what the session file stores.
#
# Shape: the scripted model calls `bash cat leak.txt`, where leak.txt in
# the fixture workspace quotes the value of EVAL_REDACT_TOKEN (a name
# childenv.IsCredential accepts — contains TOKEN — so seek's process env
# puts that VALUE in the candidate set; >= 8 chars). The endpoint LOG
# records every request body; the session file under the isolated
# SEEK_HOME is read after the run.
#
# Assertions (runner_fact lines):
#   raw_tool_output_had_secret   the -json tool_end result really carried
#                                the secret (positive anchor: a failed cat
#                                cannot make the rest vacuously green)
#   requests_redacted            the secret never appears in any request
#                                body AND "[redacted]" does (the model saw
#                                the masked form)
#   session_redacted             the persisted session JSONL has no secret
#                                and does contain "[redacted]"
#
# NOT asserted: the `-json` stdout tool_end.result — it is the raw tool
# result (emitted before the message-shaped redaction) and is not
# persisted; the contract under test is the model-visible message + the
# transcript file.
#
# Env contract (eval/run.sh): SEEK_EVAL_BINARY, SEEK_EVAL_REPO_ROOT,
# SEEK_EVAL_PROMPT_FILE, SEEK_EVAL_MAX_TURNS. Lane args are deliberately
# NOT forwarded: the scripted endpoint is the model here.
set -u

scratch="$SEEK_EVAL_REPO_ROOT/eval/tmp/tool-output-redact"
rm -rf "$scratch"
home_dir="$scratch/home"
ws="$scratch/ws"
mkdir -p "$home_dir" "$ws"

secret="sk-eval-redact-0123456789abcdef"
printf 'service token: %s\n' "$secret" > "$ws/leak.txt"

port=$(python3 - <<'EOF'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
EOF
)

endpoint_log="$scratch/requests.log"
SCRIPT='[{"tool":"bash","args":{"command":"cat leak.txt"}}]' \
  FINAL="REDACT-E2E-DONE" PORT="$port" LOG="$endpoint_log" \
  python3 "$SEEK_EVAL_REPO_ROOT/eval/tools/fake_scripted_endpoint.py" \
  >"$scratch/endpoint.log" 2>&1 &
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
  printf '{"type":"runner_fact","assert":"runner_precondition","failed":true,"detail":"fixture endpoint never came up on port %s (log: %s)"}\n' "$port" "$scratch/endpoint.log"
  printf '{"type":"runner_fact","invocation":0,"exit_code":64}\n'
  exit 64
fi

stream=$(mktemp)
(
  cd "$ws" && SEEK_HOME="$home_dir" OPENAI_API_KEY="fake-redact-e2e-key" \
  EVAL_REDACT_TOKEN="$secret" \
  "$SEEK_EVAL_BINARY" -yolo -no-cron-tick -no-project-md -json \
    -provider compatible -base-url "http://127.0.0.1:$port/v1/chat/completions" \
    -model redact-e2e-fake -max-turns "$SEEK_EVAL_MAX_TURNS" -p "read the leak file"
) > "$stream" 2>"$scratch/err"
rc=$?

cat "$stream"
printf '{"type":"runner_fact","invocation":1,"exit_code":%d}\n' "$rc"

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

raw_result=$(jq -rs '[.[] | select(.type=="tool_end" and .name=="bash")] | map(.result // "") | join("\n")' "$stream" 2>/dev/null)
if [[ "$raw_result" == *"$secret"* ]]; then
  fact "raw_tool_output_had_secret" 0 ""
else
  fact "raw_tool_output_had_secret" 1 "the bash tool_end result did not carry the secret — the cat fixture never ran: ${raw_result:0:300}"
fi

# Requests: the raw POST bodies logged by the scripted endpoint.
req_text=""
[[ -f "$endpoint_log" ]] && req_text=$(cat "$endpoint_log")
if [[ "$req_text" != *"$secret"* ]]; then
  fact "requests_secret_absent" 0 ""
else
  fact "requests_secret_absent" 1 "the credential appeared in a request body sent to the model"
fi
if [[ "$req_text" == *"[redacted]"* ]]; then
  fact "requests_marker_present" 0 ""
else
  fact "requests_marker_present" 1 "no [redacted] marker in any request body — the redaction seam did not run on the tool result"
fi

sess=$(find "$home_dir/sessions" -name '*.jsonl' 2>/dev/null | head -1)
if [[ -z "$sess" ]]; then
  fact "session_saved" 1 "no session JSONL under the isolated SEEK_HOME"
else
  fact "session_saved" 0 ""
  if [[ "$(cat "$sess")" != *"$secret"* ]]; then
    fact "session_secret_absent" 0 ""
  else
    fact "session_secret_absent" 1 "the credential is in the persisted session JSONL ($sess)"
  fi
  if grep -q '\[redacted\]' "$sess"; then
    fact "session_marker_present" 0 ""
  else
    fact "session_marker_present" 1 "the persisted session JSONL carries no [redacted] marker"
  fi
fi

rm -f "$stream"
exit 0
