#!/usr/bin/env bash
# runner.sh — long-session-resume-chain (c_bf4q4x). One saved session
# driven through the ten prompts in steps.txt: step 1 is a fresh run,
# steps 2..10 `-resume` it, so every call re-sends the whole growing
# history — the shape of a real long working session, which the
# harness's one-shot `-p` cases never reach (they average < 4 turns,
# so the fixed prompt prefix dominates their cost and the ablation
# over-weights it).
#
# Lane-aware by construction: every invocation forwards
# SEEK_EVAL_EXTRA_ARGS (eval/ablate.sh's bare lane `-tools ...`) and
# SEEK_EVAL_PROVIDER_ARGS, so ablate.sh compares this case instead of
# excluding it as lane-invariant.
#
# Sessions are saved (no -no-save — -resume needs them) under the
# SEEK_HOME run.sh already pins to the eval sandbox; nothing touches
# the real ~/.seek, and no credential file is copied or read here.
#
# Facts for run.sh: one runner_fact exit_code per invocation, and one
# assertion fact — the last step's answer must contain the
# RestockPolicy value from testdata/inventory/config.go. Tokens: each
# agent_end is the SESSION-TO-DATE cumulative (seek replays the saved
# usage on -resume), so run.sh's billed_tokens takes the last one — it
# already covers all ten calls. Summing the ten would bill the history
# 5.5x (c_bf4q4x re-dispatch finding, see eval/run.sh billed_tokens).
#
# Env contract (eval/run.sh): SEEK_EVAL_BINARY, SEEK_EVAL_REPO_ROOT,
# SEEK_EVAL_PROMPT_FILE, SEEK_EVAL_MAX_TURNS. bash 3.2 safe.
set -u

case_dir="$(cd "$(dirname "$0")" && pwd)"
steps="$case_dir/steps.txt"
gold="margin-v3-kestrel"

# One scratch dir for the whole chain; the trap removes it on any exit.
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
out="$scratch/all.jsonl"
: > "$out"
facts=""
sid=""
n=0
last=""
while IFS= read -r prompt || [ -n "$prompt" ]; do
  [ -z "$prompt" ] && continue
  n=$((n + 1))
  step_out="$scratch/step-$n.jsonl"
  if [ -z "$sid" ]; then
    "$SEEK_EVAL_BINARY" -yolo -max-turns "$SEEK_EVAL_MAX_TURNS" -json \
      ${SEEK_EVAL_EXTRA_ARGS-} ${SEEK_EVAL_PROVIDER_ARGS-} \
      -p "$prompt" > "$step_out" 2>/dev/null
    rc=$?
    sid=$(jq -rs 'map(select(.type=="agent_end")) | .[0].session_id // empty' "$step_out")
  else
    "$SEEK_EVAL_BINARY" -yolo -max-turns "$SEEK_EVAL_MAX_TURNS" -json \
      ${SEEK_EVAL_EXTRA_ARGS-} ${SEEK_EVAL_PROVIDER_ARGS-} \
      -resume "$sid" -p "$prompt" > "$step_out" 2>/dev/null
    rc=$?
  fi
  cat "$step_out" >> "$out"
  last="$step_out"
  facts="$facts$(printf '{"type":"runner_fact","invocation":%d,"exit_code":%d}' "$n" "$rc")
"
  if [ -z "$sid" ]; then
    # No session id after step 1: nothing to resume — stop and say so
    # (the exact_agent_ends bound fails the row loudly too).
    facts="$facts$(printf '{"type":"runner_fact","assert":"session_saved","failed":true,"detail":"step %d produced no agent_end.session_id"}' "$n")
"
    break
  fi
done < "$steps"

answer=""
[ -n "$last" ] && answer=$(jq -rs '[.[] | select(.type=="text_delta" and (.reasoning | not)) | .delta] | join("")' "$last")
case "$answer" in
  *"$gold"*) facts="$facts$(printf '{"type":"runner_fact","assert":"final_answer","failed":false}')
" ;;
  *) facts="$facts$(printf '{"type":"runner_fact","assert":"final_answer","failed":true,"detail":"last answer lacks the RestockPolicy value"}')
" ;;
esac

cat "$out"
printf '%s' "$facts"
