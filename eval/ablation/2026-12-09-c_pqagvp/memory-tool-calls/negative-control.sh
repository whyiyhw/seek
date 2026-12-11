#!/usr/bin/env bash
# negative-control.sh — prove the memory-tool-calls assertions are not
# vacuous (card c_pqagvp, rework round 1).
#
# The mounted tool set is the thing this card could break: memory_remember
# and memory_am* only mount under `-memory rw`, memory_recall alone under
# `-memory ro`. So flip the case's own runner to `ro` and assert the two
# runner_facts turn RED. A `record_only` case prints RECORD either way, so
# the verdict must be read off the per-round line / the facts, never the
# summary (docs/pitfalls/eval/record-only-…-reading-the-record-line-passes-anything.md).
#
# usage: bash negative-control.sh <binary>
# Writes the facts to negative-control-memory-ro.runner-facts.jsonl next to
# this script. Everything runs in a /tmp copy — the real case dir is untouched.
set -u
dir=$(cd "$(dirname "$0")" && pwd)
wt=$(cd "$dir/../../../.." && pwd)
bin=${1:?binary path required}

scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
cp -r "$wt/eval/cases/memory-tool-calls" "$scratch/"
# portable in-place edit (BSD sed needs the empty -i arg, GNU does not)
perl -pi -e 's/^ *-memory rw /    -memory ro / if /-memory rw -max-turns/' \
  "$scratch/memory-tool-calls/runner.sh" 2>/dev/null \
  || sed -i.bak 's/-memory rw -max-turns/-memory ro -max-turns/' \
       "$scratch/memory-tool-calls/runner.sh"
rm -f "$scratch/memory-tool-calls/runner.sh.bak"
grep -n -- '-memory ro' "$scratch/memory-tool-calls/runner.sh"

SEEK_EVAL_BINARY="$bin" \
SEEK_EVAL_REPO_ROOT="$wt" \
SEEK_EVAL_PROMPT_FILE="$wt/eval/cases/memory-tool-calls/prompt.txt" \
SEEK_EVAL_MAX_TURNS=6 \
  bash "$scratch/memory-tool-calls/runner.sh" 2>/dev/null \
  | jq -c 'select(.type=="runner_fact")' > "$dir/negative-control-memory-ro.runner-facts.jsonl"

echo "--- facts (expect remember_result_text / recall_result_body failed:true) ---"
cat "$dir/negative-control-memory-ro.runner-facts.jsonl"
fails=$(jq -s '[.[] | select(.failed==true)] | length' "$dir/negative-control-memory-ro.runner-facts.jsonl")
echo "failed facts: $fails (want >= 3: two assertions + the memory_case rollup)"
[[ "$fails" -ge 3 ]]
