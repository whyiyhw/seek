#!/usr/bin/env bash
# cap_run_full.sh <binary> <out.json> <port> — one full-request capture
# for card c_pqagvp. Same posture as
# eval/ablation/2026-12-09-c_fwukll/cap_run.sh, but stores the WHOLE
# tools array instead of aggregate sizes, so a reader can split bytes
# per tool name (the audit's per-package denominator).
#
# One local fake endpoint, no real API, no ~/.seek writes: `env -i`
# with SEEK_HOME=HOME=<temp dir>, SEEK_AUTO_DISTILL=0 so memory_observe
# does not mount (same default mount set as a plain `-memory rw` run).
# NO -tools whitelist: this measures the bytes of the packages in the
# DEFAULT registry.
set -u
dir=$(cd "$(dirname "$0")" && pwd)
bin=$1; out=$2; port=$3
rm -f "$out"
python3 "$dir/cap_full.py" "$out" "$port" &
srv=$!
for _ in $(seq 1 50); do
  sleep 0.1
  curl -s -o /dev/null "http://127.0.0.1:$port/" 2>/dev/null && break
done
work=$(mktemp -d)
env -i PATH="$PATH" HOME="$work" SEEK_HOME="$work" OPENAI_API_KEY=capfake \
  SEEK_NO_WEBFETCH=1 SEEK_NO_WEBSEARCH=1 SEEK_AUTO_DISTILL=0 \
  "$bin" -p hi -yolo -no-save -no-cron-tick -no-project-md \
  --provider compatible --base-url "http://127.0.0.1:$port/v1/chat/completions" \
  --provider-name CAP --model cap-model >/dev/null 2>&1
sleep 0.3
kill $srv 2>/dev/null
wait $srv 2>/dev/null
rm -rf "$work"
