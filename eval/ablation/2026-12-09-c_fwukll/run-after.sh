#!/usr/bin/env bash
# After-arm run (2026-12-09, card c_fwukll): the DEFAULT registry of the
# after-deletion binary — i.e. full minus `references` + `schedule_wakeup`
# (both packages deleted, so no -tools whitelist is needed or possible).
# Same shape as ../2026-12-09-opendesign-3arm/run-slim.sh: rows land in
# eval/ablation/after-c_fwukll/ (never eval/results/), tagged
# {ablate_run, ablate_pass, arm:"after"}.
# Needs SEEK_EVAL_PROVIDER=opendesign + SEEK_EVAL_API_KEY exported.
# Usage: PASSES=3 bash eval/ablation/2026-12-09-c_fwukll/run-after.sh <binary>
set -u
wt=$(cd "$(dirname "$0")/../../.." && pwd)
cd "$wt" || exit 2
passes=${PASSES:-3}
bin=${1:-$wt/seek}
run_id=$(date -u +%Y%m%dT%H%M%SZ)-after
mkdir -p eval/ablation/after-c_fwukll
for p in $(seq 1 "$passes"); do
  tmp=$(mktemp -d)
  SEEK_EVAL_RESULTS_DIR="$tmp" \
    bash eval/run.sh --lane ablation '' "$bin"
  for f in "$tmp"/*.jsonl; do
    jq -c --arg r "$run_id" --argjson p "$p" '. + {ablate_run:$r, ablate_pass:$p, arm:"after"}' "$f" \
      >> "eval/ablation/after-c_fwukll/$(basename "$f")"
  done
  rm -rf "$tmp"
done
echo "after run_id=$run_id"
