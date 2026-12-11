#!/usr/bin/env bash
# paired-probe.sh — the three cases whose pass delta moved between the
# two arms, run INTERLEAVED on BOTH binaries (before = main at the same
# commit, after = this branch). 3 rounds each.
#
# Purpose (c_fwukll's discipline, reused): separate "the slimming
# caused it" from "this case is flaky against any binary". A call-count
# / turn-count bound flips on one round's tail regardless of which
# description text the registry shipped.
#
# Usage: SEEK_EVAL_PROVIDER=opendesign SEEK_EVAL_API_KEY=… \
#        bash eval/ablation/2026-12-09-c_pqagvp/paired-probe.sh <before-bin> <after-bin>
set -u
wt=$(cd "$(dirname "$0")/../../.." && pwd)
cd "$wt" || exit 2
before=${1:?before binary}
after=${2:?after binary}
out=eval/ablation/2026-12-09-c_pqagvp/paired-probe
mkdir -p "$out"
cases="edit-unicode-read-first write-elided-edit-fallback write-guard-fallback"
for p in 1 2 3; do
  for c in $cases; do
    for arm in before after; do
      bin=$before; [ "$arm" = after ] && bin=$after
      tmp=$(mktemp -d)
      home=$(mktemp -d)
      SEEK_HOME="$home" SEEK_EVAL_RESULTS_DIR="$tmp" \
        SEEK_EVAL_EXTRA_ARGS="-memory rw" \
        bash eval/run.sh "$c" "$bin" >/dev/null 2>&1
      for f in "$tmp"/*.jsonl; do
        jq -c --argjson p "$p" --arg a "$arm" '. + {probe_pass:$p, probe_arm:$a}' "$f" \
          >> "$out/paired-probe.jsonl"
      done
      rm -rf "$tmp" "$home"
    done
  done
done
echo "paired probe done -> $out/paired-probe.jsonl"
