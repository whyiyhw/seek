#!/usr/bin/env python3
"""capture.py — wire-level evidence for card c_agq2v4 (no provider spend).

usage: python3 -I capture.py <before-binary> <after-binary> > capture.json

Runs each binary once on the headless print lane (-p, --json) against a
LOCAL fake OpenAI-compatible endpoint and records what the request body
carried:
  - tools: count, total JSON bytes of the array, and whether ask_user /
    propose are present
  - system prompt: bytes
  - the model-visible prompt/message bytes that mention the picker tools

This is the deterministic half of acceptance ①: the ablation arm (see
run-arm.sh) answers "does it help", this answers "are the bytes actually
gone, and did the instructions go with them".

The endpoint never leaves the machine and answers with a canned SSE, so
the run costs nothing and needs no key (a fake one satisfies the shape
checks).
"""
import json
import os
import subprocess
import sys
import threading
import tempfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

SSE = (
    'data: {"choices":[{"delta":{"content":"ok."},"finish_reason":null}]}\n\n'
    'data: {"choices":[{"delta":{},"finish_reason":"stop"}],"usage":'
    '{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}\n\n'
    "data: [DONE]\n\n"
)


class Capture:
    def __init__(self):
        self.body = None
        self.raw_len = 0


def serve(cap):
    class H(BaseHTTPRequestHandler):
        def do_POST(self):  # noqa: N802
            n = int(self.headers.get("Content-Length", 0))
            raw = self.rfile.read(n)
            if cap.body is None:
                cap.body = json.loads(raw)
                cap.raw_len = len(raw)
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            self.wfile.write(SSE.encode())

        def log_message(self, *a):  # silence
            pass

    srv = ThreadingHTTPServer(("127.0.0.1", 0), H)
    th = threading.Thread(target=srv.serve_forever, daemon=True)
    th.start()
    return srv


def run(binary, url, home):
    env = dict(os.environ)
    env.update({
        "SEEK_HOME": home,
        "HOME": home,
        "OPENAI_API_KEY": "capture-key",
        "OPENAI_BASE_URL": url,
        "SEEK_NO_WEBFETCH": "1",
        "SEEK_NO_WEBSEARCH": "1",
        "SEEK_AUTO_DISTILL": "0",
        "SEEK_REMOTE_GUARD": "",
        # Plenty of headroom; the request must not include a picker either
        # way, so the value is only about reproducing the production shape.
        "NO_COLOR": "1",
    })
    cmd = [
        binary, "-p", "hi", "--json",
        "--provider", "compatible", "--base-url", url + "/v1/chat/completions",
        "--provider-name", "CAPTURE", "--model", "capture-model",
        "--no-save", "--no-cron-tick", "--no-project-md",
    ]
    subprocess.run(cmd, env=env, cwd=home, check=True,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                   timeout=180)
    return env


def summarize(binary, cap, home):
    tools = cap.body.get("tools") or []
    names = [t.get("function", {}).get("name") for t in tools]
    tools_bytes = len(json.dumps(tools, separators=(",", ":")))
    messages = cap.body.get("messages") or []
    sys_prompt = next((m.get("content", "") for m in messages
                       if m.get("role") == "system"), "")
    # The tools block is the prompt segment this card owns. Below it ride
    # the SKILLS manifest and the skills' own description text (user
    # content, e.g. the plan-mode skill's one-liner) — recorded separately
    # so a mention there is not mistaken for a leaked instruction.
    tools_block = ""
    i = sys_prompt.find("Available tools:")
    if i >= 0:
        j = sys_prompt.find("\n\nWorkflow:", i)
        tools_block = sys_prompt[i:j] if j >= 0 else sys_prompt[i:]
    mention = {}
    for needle in ("ask_user", "propose("):
        mention[needle] = sum(1 for m in messages
                              if needle in (m.get("content") or ""))
    tools_block_mention = {n: (n in tools_block) for n in mention}
    return {
        "binary": binary,
        "tools_count": len(tools),
        "tools_json_bytes": tools_bytes,
        "request_body_bytes": cap.raw_len,
        "has_ask_user": "ask_user" in names,
        "has_propose": "propose" in names,
        "tools": names,
        "system_prompt_bytes": len(sys_prompt),
        "tools_block_bytes": len(tools_block),
        "tools_block_mentions": tools_block_mention,
        "messages_mentioning": mention,
        "home": home,
    }


def main():
    if len(sys.argv) != 3:
        print(__doc__, file=sys.stderr)
        return 2
    out = {}
    for label, binary in (("before", sys.argv[1]), ("after", sys.argv[2])):
        cap = Capture()
        srv = serve(cap)
        url = f"http://127.0.0.1:{srv.server_address[1]}"
        home = tempfile.mkdtemp(prefix=f"capture-{label}-")
        try:
            run(binary, url, home)
            if cap.body is None:
                print(f"capture: {label} made no request", file=sys.stderr)
                return 2
            out[label] = summarize(binary, cap, home)
        finally:
            srv.shutdown()
    json.dump(out, sys.stdout, indent=2, ensure_ascii=False)
    print()
    return 0


if __name__ == "__main__":
    sys.exit(main())
