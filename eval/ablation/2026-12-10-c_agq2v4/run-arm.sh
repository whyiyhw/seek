#!/usr/bin/env bash
# run-arm.sh — one measurement arm for card c_agq2v4 (headless lanes stop
# mounting ask_user/propose).
#
# Same measurement as c_bf4q4x's fixed ablation and c_pqagvp's follow-up:
# eval/lane-ablation.txt (20 cases) x 3 passes, provider lane opendesign,
# judge riding the lane, `eval/run.sh --lane ablation`.
#
# What is measured: the FULL registry (no -tools filter) of two binaries —
#   before = main (0b78ef06, i.e. 67c9c3e0's merge base; the state where
#            every lane mounts ask_user + propose and pays their schema
#            bytes on every request)
#   after  = this card's branch (lane-gated mount set)
# so the delta is exactly this card's change, not a tool-whitelist cut.
#
# usage: ARM=before|after PASSES=3 bash run-arm.sh <binary>
# Needs SEEK_EVAL_API_KEY (opendesign lane) exported by the caller.
# Rows land in eval/ablation/2026-12-10-c_agq2v4/<arm>/ (never
# eval/results/), tagged {ablate_run, ablate_pass, arm}.
#
# SEEK_HOME is a fresh scratch dir per PASS, so a pass cannot inherit the
# previous pass's project state (hermetic, same rule as run-arm.sh in
# eval/ablation/2026-12-09-c_pqagvp/).
set -u
wt=$(cd "$(dirname "$0")/../../.." && pwd)
cd "$wt" || exit 2
arm=${ARM:?ARM=before|after required}
passes=${PASSES:-3}
bin=${1:?binary path required}

if [[ ! -x "$bin" ]]; then
  echo "run-arm: not executable: $bin" >&2
  exit 2
fi

out="eval/ablation/2026-12-10-c_agq2v4/$arm"
mkdir -p "$out"
run_id=$(date -u +%Y%m%dT%H%M%SZ)-"$arm"

for p in $(seq 1 "$passes"); do
  tmp=$(mktemp -d)
  pass_home=$(mktemp -d)
  SEEK_HOME="$pass_home" \
  SEEK_EVAL_RESULTS_DIR="$tmp" \
    bash eval/run.sh --lane ablation '' "$bin"
  for f in "$tmp"/*.jsonl; do
    jq -c --arg r "$run_id" --argjson p "$p" --arg a "$arm" \
      '. + {ablate_run:$r, ablate_pass:$p, arm:$a}' "$f" \
      >> "$out/$(basename "$f")"
  done
  rm -rf "$tmp" "$pass_home"
done
echo "$arm run_id=$run_id bin=$bin"
