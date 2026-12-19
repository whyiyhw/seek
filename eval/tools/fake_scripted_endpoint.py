#!/usr/bin/env python3
"""fake_scripted_endpoint.py — generic scripted OpenAI-compatible model for
deterministic fake-key eval cases (sandbox-outside-write, tool-output-redact,
hooks-deny, ...).

WHY A SINGLE GENERIC SCRIPTED MODEL

Unattended eval lanes run fake-key by rule (eval/README § Isolation), so the
*model* is never the thing under measurement: the case measures the TOOLCHAIN
(a config switch reaching a tool, a hook refusing a call, a redaction seam
touching the transcript). A per-case endpoint would repeat the same SSE
plumbing; this one takes the tool-call sequence from the environment.

State machine — keyed on the TRANSCRIPT, never on request counters (a retried
request must produce the same answer):

  count tool-role messages in the request's `messages`
    < len(tool steps)  → emit tool step[n] as a single tool_call
    otherwise          → emit FINAL text (default SCRIPT-DONE)

Usage:
    PORT=18088 SCRIPT='[{"tool":"bash","args":{"command":"echo ok"}}]' \\
      FINAL="DONE" python3 eval/tools/fake_scripted_endpoint.py

Env:
    PORT    listen port on 127.0.0.1 (default 18088)
    SCRIPT  JSON array of tool steps: {"tool": "<name>", "args": {...}}
            (`text` steps are ignored here — put them in FINAL)
    FINAL   final assistant text (default "SCRIPT-DONE")
    LOG     optional path: append every raw POST body as one line, so a
            runner can assert what the MODEL actually received on the wire
            (e.g. "[redacted]" present, the credential absent)

Stdlib only, same posture as eval/tools/fake_memory_endpoint.py.
"""
import json
import os

from http.server import BaseHTTPRequestHandler, HTTPServer

PORT = int(os.environ.get("PORT", "18088"))
LOG = os.environ.get("LOG", "")
FINAL = os.environ.get("FINAL", "SCRIPT-DONE")

_raw_script = json.loads(os.environ.get("SCRIPT", "[]") or "[]")
TOOL_STEPS = [s for s in _raw_script if isinstance(s, dict) and s.get("tool")]


def _chunks(cid, name, args):
    return [
        {"choices": [{"index": 0, "delta": {"role": "assistant", "tool_calls": [
            {"index": 0, "id": cid, "type": "function",
             "function": {"name": name, "arguments": json.dumps(args)}}]},
            "finish_reason": None}]},
        {"choices": [{"index": 0, "delta": {}, "finish_reason": "tool_calls"}],
         "usage": {"prompt_tokens": 900, "completion_tokens": 30}},
    ]


def _text(txt):
    return [
        {"choices": [{"index": 0, "delta": {"role": "assistant", "content": txt},
                      "finish_reason": None}]},
        {"choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
         "usage": {"prompt_tokens": 900, "completion_tokens": 20}},
    ]


def tool_results_so_far(msgs):
    """How many tool-role results the transcript already carries."""
    return sum(1 for m in msgs if m.get("role") == "tool")


def decide(msgs):
    n = tool_results_so_far(msgs)
    if n < len(TOOL_STEPS):
        step = TOOL_STEPS[n]
        return _chunks("call-%d" % n, step["tool"], step.get("args") or {})
    return _text(FINAL)


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        body = self.rfile.read(n)
        try:
            req = json.loads(body or b"{}")
        except ValueError:
            req = {}
        msgs = req.get("messages") or []
        chunks = decide(msgs)
        if LOG:
            with open(LOG, "a") as f:
                f.write((body or b"").decode("utf-8", "replace") + "\n")
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for c in chunks:
            self.wfile.write(b"data: " + json.dumps(c).encode() + b"\n\n")
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()

    def log_message(self, *a):
        pass


if __name__ == "__main__":
    HTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
