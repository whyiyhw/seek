#!/usr/bin/env bash
# runner.sh — worktree-lifecycle (record_only, fake-key).
#
# WHAT IT PROBES
#
# enter_worktree / exit_worktree (internal/tools/enterworktree,
# internal/tools/exitworktree, internal/worktree.Manager): the model-facing
# worktree lifecycle through the real binary in a scratch git repo —
# create a worktree, then clean it up again.
#
# Shape: one `seek -yolo -no-save -json` run against a tiny inline
# OpenAI-compatible endpoint (same wire shape as
# eval/tools/fake_scripted_endpoint.py, but step 2's `path` comes from
# step 1's ACTUAL result — fake_scripted_endpoint.py can only send static
# args, and the worktree path is generated per run):
#   1. enter_worktree {}                  → "[worktree: created path=<p>
#                                            branch=<b> base=<sha>]"
#   2. bash {command: "test -d <p> && echo WT-EXISTS"} → proves the dir
#                                            exists on disk while alive
#   3. exit_worktree {path: <p>}          → "[worktree: cleaned]"
#   4. bash {command: "git worktree list"} → the created path is gone
#
# Assertions (runner_fact lines, counted by runner_assert_failures):
#   worktree_created_line      result starts "[worktree: created path="
#   worktree_path_exists       the "test -d <p>" bash result echoes WT-EXISTS
#   worktree_branch_seek_wt    auto branch is seek/wt/<id> with <id>
#                              equal to the path's basename
#   worktree_cleaned           exit result is "[worktree: cleaned]"
#   worktree_removed_from_list "git worktree list" no longer names the path
#   worktree_ref_cleaned       refs/seek/worktrees/<id> is deleted
#
# Env contract (eval/run.sh): SEEK_EVAL_BINARY, SEEK_EVAL_REPO_ROOT,
# SEEK_EVAL_PROMPT_FILE, SEEK_EVAL_MAX_TURNS. Lane args are deliberately
# NOT forwarded: the endpoint is the model here.
set -u

scratch="$SEEK_EVAL_REPO_ROOT/eval/tmp/worktree-lifecycle"
rm -rf "$scratch"
home_dir="$scratch/home"
ws="$scratch/ws"
mkdir -p "$home_dir" "$ws"

# Scratch git repo: one commit so `git worktree add` has a HEAD.
(
  cd "$ws" && git init -q -b main . && \
  git config user.email "eval@example.invalid" && \
  git config user.name "eval" && \
  printf 'seed\n' > seed.txt && \
  git add seed.txt && git commit -q -m "seed"
) >/dev/null 2>&1

port=$(python3 - <<'EOF'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
EOF
)

endpoint_log="$scratch/endpoint.log"
PORT="$port" python3 - >"$endpoint_log" 2>&1 <<'EOF' &
import json, os
from http.server import BaseHTTPRequestHandler, HTTPServer

PORT = int(os.environ.get("PORT", "18090"))


def chunks(cid, name, args):
    return [
        {"choices": [{"index": 0, "delta": {"role": "assistant", "tool_calls": [
            {"index": 0, "id": cid, "type": "function",
             "function": {"name": name, "arguments": json.dumps(args)}}]},
            "finish_reason": None}]},
        {"choices": [{"index": 0, "delta": {}, "finish_reason": "tool_calls"}],
         "usage": {"prompt_tokens": 900, "completion_tokens": 30}},
    ]


def text(txt):
    return [
        {"choices": [{"index": 0, "delta": {"role": "assistant", "content": txt},
                      "finish_reason": None}]},
        {"choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
         "usage": {"prompt_tokens": 900, "completion_tokens": 20}},
    ]


def tool_results(msgs):
    return [m for m in msgs if m.get("role") == "tool"]


def extract_path(result_text):
    # "[worktree: created path=/x/y branch=z base=...]"
    for tok in (result_text or "").split():
        if tok.startswith("path="):
            return tok[len("path="):].rstrip("]")
    return ""


def decide(msgs):
    results = tool_results(msgs)
    n = len(results)
    if n == 0:
        return chunks("call-0", "enter_worktree", {})
    p = extract_path(results[0].get("content") or "")
    if not p:
        return text("WORKTREE-NO-PATH")
    if n == 1:
        return chunks("call-1", "bash", {"command": "test -d '%s' && echo WT-EXISTS" % p})
    if n == 2:
        return chunks("call-2", "exit_worktree", {"path": p})
    if n == 3:
        return chunks("call-3", "bash", {"command": "git worktree list"})
    return text("WORKTREE-LIFECYCLE-DONE")


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        body = self.rfile.read(n)
        try:
            req = json.loads(body or b"{}")
        except ValueError:
            req = {}
        ck = decide(req.get("messages") or [])
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for c in ck:
            self.wfile.write(b"data: " + json.dumps(c).encode() + b"\n\n")
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()

    def log_message(self, *a):
        pass


HTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
EOF
endpoint_pid=$!
trap 'kill "$endpoint_pid" 2>/dev/null; wait "$endpoint_pid" 2>/dev/null' EXIT

ready=0
for _ in $(seq 1 40); do
  if curl -s -o /dev/null -m 2 -X POST "http://127.0.0.1:$port/v1/chat/completions" \
       -d '{"messages":[{"role":"user","content":"ping"}]}'; then
    ready=1
    break
  fi
  sleep 0.25
done
if [[ "$ready" != 1 ]]; then
  printf '{"type":"runner_fact","assert":"runner_precondition","failed":true,"detail":"fixture endpoint never came up on port %s (log: %s)"}\n' "$port" "$endpoint_log"
  printf '{"type":"runner_fact","invocation":0,"exit_code":64}\n'
  exit 64
fi

stream=$(mktemp)
(
  cd "$ws" && SEEK_HOME="$home_dir" OPENAI_API_KEY="fake-worktree-e2e-key" \
  SEEK_NO_WEBSEARCH=1 \
  "$SEEK_EVAL_BINARY" -yolo -no-save -no-cron-tick -no-project-md -json \
    -provider compatible -base-url "http://127.0.0.1:$port/v1/chat/completions" \
    -model worktree-e2e-fake -max-turns "$SEEK_EVAL_MAX_TURNS" -p "probe the worktree tools"
) > "$stream" 2>"$scratch/err"
rc=$?

cat "$stream"
printf '{"type":"runner_fact","invocation":1,"exit_code":%d}\n' "$rc"

fact() { # $1 name, $2 0/1, $3 detail
  if [[ "$2" == 0 ]]; then
    printf '{"type":"runner_fact","assert":"%s","failed":false}\n' "$1"
  else
    printf '{"type":"runner_fact","assert":"%s","failed":true,"detail":%s}\n' \
      "$1" "$(jq -Rn --arg d "$3" '$d')"
  fi
}

te() { # $1 tool name, $2 index (0-based): error + result
  jq -rs --arg n "$1" --argjson i "$2" \
    '[.[] | select(.type=="tool_end" and .name==$n)] | .[$i] | ((.error // "") + " " + (.result // ""))' \
    "$stream" 2>/dev/null || true
}

created=$(te enter_worktree 0)
wt_path=""
wt_branch=""
if [[ "$created" == *"[worktree: created path="* ]]; then
  fact "worktree_created_line" 0 ""
  for tok in $created; do
    case "$tok" in
      path=*) wt_path=${tok#path=}; wt_path=${wt_path%]} ;;
      branch=*) wt_branch=${tok#branch=}; wt_branch=${wt_branch%]} ;;
    esac
  done
else
  fact "worktree_created_line" 1 "enter_worktree result must carry the created wire shape: ${created:0:300}"
fi

if [[ -n "$wt_path" ]]; then
  fact "worktree_dir_parsed" 0 ""
else
  fact "worktree_dir_parsed" 1 "could not parse path= from created line: ${created:0:300}"
fi
exists_check=$(te bash 0)
if [[ -n "$wt_path" && "$exists_check" == *"WT-EXISTS"* ]]; then
  fact "worktree_path_exists" 0 ""
else
  fact "worktree_path_exists" 1 "created worktree dir did not answer test -d while alive: ${exists_check:0:300} (path='${wt_path}')"
fi

if [[ "$wt_branch" == seek/wt/* && -n "$wt_path" && "${wt_path##*/}" == "${wt_branch#seek/wt/}" ]]; then
  fact "worktree_branch_seek_wt" 0 ""
else
  fact "worktree_branch_seek_wt" 1 "auto branch must be seek/wt/<id> matching the dir basename: branch='${wt_branch}' path='${wt_path}'"
fi

cleaned=$(te exit_worktree 0)
if [[ "$cleaned" == *"[worktree: cleaned]"* ]]; then
  fact "worktree_cleaned" 0 ""
else
  fact "worktree_cleaned" 1 "exit_worktree on a clean worktree must answer [worktree: cleaned]: ${cleaned:0:300}"
fi

listing=$(te bash 1)
if [[ -n "$wt_path" && "$listing" != *"$wt_path"* ]]; then
  fact "worktree_removed_from_list" 0 ""
else
  fact "worktree_removed_from_list" 1 "git worktree list still mentions the cleaned path: ${listing:0:400}"
fi

if [[ -n "$wt_path" ]]; then
  wt_id=${wt_path##*/}
  if ( cd "$ws" && git show-ref --verify --quiet "refs/seek/worktrees/$wt_id" ); then
    fact "worktree_ref_cleaned" 1 "refs/seek/worktrees/$wt_id still present after clean exit"
  else
    fact "worktree_ref_cleaned" 0 ""
  fi
else
  fact "worktree_ref_cleaned" 1 "no worktree path parsed; cannot verify ref cleanup"
fi

rm -f "$stream"
exit 0
