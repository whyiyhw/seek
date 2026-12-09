#!/bin/bash
# cap_run.sh <binary> <out.json> <port> <extra -tools arg or empty>
set -u
bin=$1; out=$2; port=$3; toolsarg=${4:-}
rm -f "$out"
python3 "$(dirname "$0")/c_fwukll_capture.py" "$out" "$port" &
srv=$!
for i in $(seq 1 50); do
  sleep 0.1
  if curl -s -o /dev/null "http://127.0.0.1:$port/" 2>/dev/null; then break; fi
done
work=$(mktemp -d)
env -i PATH="$PATH" HOME="$work" SEEK_HOME="$work" \
  OPENAI_API_KEY=capfake SEEK_NO_WEBFETCH=1 SEEK_NO_WEBSEARCH=1 SEEK_AUTO_DISTILL=0 \
  "$bin" -p hi -yolo -no-save -no-cron-tick -no-project-md \
  --provider compatible --base-url "http://127.0.0.1:$port/v1/chat/completions" \
  --provider-name CAP --model cap-model $toolsarg > /dev/null 2>&1
sleep 0.5
kill $srv 2>/dev/null
wait $srv 2>/dev/null
rm -rf "$work"
python3 - "$out" <<'PY'
import json,sys
rows=json.load(open(sys.argv[1]))
last=rows[-1]
print("requests:", len(rows))
print("tools_n:", last["tools_n"])
print("tools_bytes:", last["tools_bytes"])
print("system_bytes:", last["system_bytes"])
print("body_bytes:", last["body_bytes"])
print("names:", ",".join(x for x in last["tools_names"]))
PY
