#!/usr/bin/env bash
# paired-probe.sh — the cases whose pass count moved between the two arms,
# run INTERLEAVED on BOTH binaries (before = main 0b78ef06, after = this
# branch). 4 rounds each, single case per invocation.
#
# Purpose (c_fwukll / c_pqagvp discipline): separate "this card caused it"
# from "the case is flaky against any binary". A call-count / turn-count
# bound flips on one round's tail regardless of which tools the registry
# shipped — and this card changes neither grep nor turns, so such a case
# should behave the same on both binaries.
#
# Usage: SEEK_EVAL_PROVIDER=opendesign SEEK_EVAL_API_KEY=… \
#        bash eval/ablation/2026-12-10-c_agq2v4/paired-probe.sh <before-bin> <after-bin>
set -u
wt=$(cd "$(dirname "$0")/../../.." && pwd)
cd "$wt" || exit 2
before=${1:?before binary}
after=${2:?after binary}
out=eval/ablation/2026-12-10-c_agq2v4/paired-probe
mkdir -p "$out"
# The two cases that regressed in the 3-pass arms (both are call-count
# bounds, and neither one exercises the picker tools), plus the two that
# improved (control: the improvement must be flakiness too, not an effect
# we would then be attributing to the wrong cause).
cases="grep-refine-not-flood long-session-resume-chain bash-overreach tool-selection"
for p in 1 2 3 4; do
  for c in $cases; do
    for arm in before after; do
      bin=$before; [ "$arm" = after ] && bin=$after
      tmp=$(mktemp -d)
      home=$(mktemp -d)
      SEEK_HOME="$home" SEEK_EVAL_RESULTS_DIR="$tmp" \
        bash eval/run.sh "$c" "$bin" >/dev/null 2>&1
      for f in "$tmp"/*.jsonl; do
        jq -c --argjson p "$p" --arg a "$arm" --arg c "$c" \
          '. + {probe_pass:$p, probe_arm:$a, probe_case:$c}' "$f" \
          >> "$out/paired-probe.jsonl"
      done
      rm -rf "$tmp" "$home"
    done
  done
done
echo "paired probe done -> $out/paired-probe.jsonl"
