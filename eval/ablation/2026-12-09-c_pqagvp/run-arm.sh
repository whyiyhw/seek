#!/usr/bin/env bash
# run-arm.sh — one measurement arm for card c_pqagvp (memorytool +
# skillinstall description/schema slimming).
#
# Same measurement as the 1/3 baseline (c_bf4q4x's fixed ablation:
# eval/lane-ablation.txt, 20 cases x 3 passes, provider lane opendesign,
# judge riding the lane), differing only in TWO ways that the card
# requires:
#   - `-memory rw` is passed explicitly (SEEK_EVAL_EXTRA_ARGS), so the
#     memorytool lane is provably mounted during measurement; absent
#     --memory already means rw (cmd/seek/main.go resolveMemoryMode),
#     so the mount set is byte-identical to the baseline.
#   - SEEK_HOME is a per-arm fresh scratch dir, so an arm cannot inherit
#     the other arm's project memory index (hermetic, like the eval
#     harness's own isolation rule).
#
# usage: ARM=before|after PASSES=3 bash run-arm.sh <binary>
# Needs SEEK_EVAL_API_KEY (opendesign lane) exported by the caller.
# Rows land in eval/ablation/2026-12-09-c_pqagvp/<arm>/ (never
# eval/results/), tagged {ablate_run, ablate_pass, arm}.
set -u
wt=$(cd "$(dirname "$0")/../../.." && pwd)
cd "$wt" || exit 2
arm=${ARM:?ARM=before|after required}
passes=${PASSES:-3}
bin=${1:?binary path required}

home="$wt/eval/tmp/c_pqagvp-home-$arm"
rm -rf "$home"
mkdir -p "$home"
out="eval/ablation/2026-12-09-c_pqagvp/$arm"
mkdir -p "$out"
run_id=$(date -u +%Y%m%dT%H%M%SZ)-"$arm"

for p in $(seq 1 "$passes"); do
  tmp=$(mktemp -d)
  # Fresh per-pass SEEK_HOME: the isolated store must not accumulate the
  # previous pass's project memory index (that would move the prefix
  # bytes between passes for reasons other than this card).
  pass_home=$(mktemp -d)
  SEEK_HOME="$pass_home" \
  SEEK_EVAL_RESULTS_DIR="$tmp" \
  SEEK_EVAL_EXTRA_ARGS="-memory rw" \
    bash eval/run.sh --lane ablation '' "$bin"
  for f in "$tmp"/*.jsonl; do
    jq -c --arg r "$run_id" --argjson p "$p" --arg a "$arm" \
      '. + {ablate_run:$r, ablate_pass:$p, arm:$a}' "$f" \
      >> "$out/$(basename "$f")"
  done
  rm -rf "$tmp" "$pass_home"
done
echo "$arm run_id=$run_id bin=$bin home=$home"
