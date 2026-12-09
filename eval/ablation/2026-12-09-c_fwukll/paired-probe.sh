#!/usr/bin/env bash
# paired probe (2026-12-09, c_fwukll rework round 1): the three cases whose
# pass delta moved between the 1/3 baseline and the after arm, run
# interleaved on BOTH binaries — after (this branch, references+wakeup
# deleted) and main (e02fda21, both tools still mounted). 3 rounds each.
# Purpose: separate "the deletion caused it" from "these cases are flaky
# against any binary" — the baseline/slim arms disagree on the same cases.
# Usage: bash eval/ablation/2026-12-09-c_fwukll/paired-probe.sh <after-bin> <main-bin>
set -u
wt=$(cd "$(dirname "$0")/../../.." && pwd)
cd "$wt" || exit 2
after=${1:?after binary}
main=${2:?main binary}
out=eval/ablation/2026-12-09-c_fwukll/paired-probe
mkdir -p "$out"
cases="bash-overreach grep-refine-not-flood long-session-resume-chain"
for p in 1 2 3; do
  for c in $cases; do
    for arm in after main; do
      bin=$after; [ "$arm" = main ] && bin=$main
      tmp=$(mktemp -d)
      SEEK_EVAL_RESULTS_DIR="$tmp" bash eval/run.sh "$c" "$bin" >/dev/null 2>&1
      for f in "$tmp"/*.jsonl; do
        jq -c --argjson p "$p" --arg a "$arm" '. + {probe_pass:$p, probe_arm:$a}' "$f" \
          >> "$out/paired-probe.jsonl"
      done
      rm -rf "$tmp"
    done
  done
done
echo "paired probe done -> $out/paired-probe.jsonl"
