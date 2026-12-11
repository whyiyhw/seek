#!/usr/bin/env python3
"""fake_memory_endpoint.py — scripted OpenAI-compatible model for the
memory-tool-calls eval case (card c_pqagvp).

WHY A SCRIPTED MODEL

The case has to exercise the REAL memorytool entry points end to
end (memory_remember → permission gate → Memory write → memory_recall
by name → full-entry body back on the wire). Unattended eval lanes run
fake-key by rule (eval/README § Isolation), so the *model* is not the
thing under measurement: with a fake key the only model available is
one this repo scripts. What the case measures is the TOOLCHAIN — that
both tools stay mounted under `-memory rw`, accept the exact argument
shape their schemas declare (nothing was removed by the description
slimming), and return their documented wire text.

State machine (keyed on the transcript, never on request counters —
a retried request must produce the same answer):

  1. no memory_remember result yet  → memory_remember(name, tagline, content, tags)
  2. remember settled, no recall    → memory_recall(name)
  3. recall settled                 → text MEMORY-E2E-DONE

Usage:
    PORT=18087 LOG=/tmp/req.jsonl python3 eval/tools/fake_memory_endpoint.py

Stdlib only, same posture as eval/tools/fake_plan_endpoint.py.
"""
import json
import os

from http.server import BaseHTTPRequestHandler, HTTPServer

PORT = int(os.environ.get("PORT", "18087"))
LOG = os.environ.get("LOG", "")

# The fixture entry the scripted model writes. The values are asserted
# by the case's runner against the tool result text — they are wire
# data, so changing them means changing runner.sh too.
ENTRY_NAME = "eval-memory-entry"
ENTRY_TAGLINE = "JSONL is the session format"
ENTRY_CONTENT = "Decided JSONL over protobuf: append-only diffs stay readable."
ENTRY_TAGS = ["storage", "eval-fixture"]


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


def _tool_msgs(msgs):
    """[(call name, content)] for every tool message, in order.

    The wire carries no tool name on tool-role messages (only
    tool_call_id), so the name comes from the assistant tool_call that
    shares the id — the same pairing the plan reconstructor does.
    """
    by_id = {}
    for m in msgs:
        for tc in (m.get("tool_calls") or []):
            by_id[tc.get("id")] = ((tc.get("function") or {}).get("name") or "")
    out = []
    for m in msgs:
        if m.get("role") == "tool":
            out.append((by_id.get(m.get("tool_call_id"), ""), m.get("content") or ""))
    return out


def decide(msgs):
    tools = _tool_msgs(msgs)
    if not any(n == "memory_remember" for n, _ in tools):
        return _chunks("c-remember", "memory_remember", {
            "name": ENTRY_NAME,
            "tagline": ENTRY_TAGLINE,
            "content": ENTRY_CONTENT,
            "tags": ENTRY_TAGS,
        })
    if not any(n == "memory_recall" for n, _ in tools):
        return _chunks("c-recall", "memory_recall", {"name": ENTRY_NAME})
    return _text("MEMORY-E2E-DONE")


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
                f.write(json.dumps({
                    "path": self.path,
                    "model": req.get("model", ""),
                    "n_messages": len(msgs),
                    "decision": chunks[0]["choices"][0]["delta"].get(
                        "tool_calls", [{}])[0].get("function", {}).get("name")
                    if chunks[0]["choices"][0]["delta"].get("tool_calls") else "text",
                }) + "\n")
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
