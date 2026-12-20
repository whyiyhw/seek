#!/usr/bin/env python3
"""fake_fault_endpoint.py — scripted OpenAI-compatible endpoint that injects
one transport / gateway fault, for zero-cost fake-key eval cases.

Two fault modes (FAULT env; unset or "none" behaves like a plain SSE reply,
so a negative arm can reuse the same runner):

  retire    First request whose `model` is RETIRED_MODEL answers HTTP 410
            with the gateway's ModelDeprecated envelope naming REPLACEMENT
            (same shape as `pkg/llm/provider/openai/client.go`
            modelDeprecatedWire). Every other request — including the
            retry on REPLACEMENT — streams a clean reply. Pins the
            `model_migrated` contract end to end.

  transient First POST drops the connection before a status line (the
            open-phase break `pkg/retry` retries). FAIL_MODE=body instead
            sends SSE headers, then closes with no event (the body-phase
            re-open). Later POSTs stream normally. Pins the shared retry
            ladder + SEEK_LLM_TRACE's single retry line.

State: requests are counted on the wire; the transcripts are not consulted
because the point is exactly how many POSTs the process made.

Env:
    PORT       listen port on 127.0.0.1 (default 18089)
    FAULT      retire | transient | none (default none)
    RETIRED    model id that answers 410 (FAULT=retire)
    REPLACEMENT replacement id the 410 names (FAULT=retire)
    FAIL_MODE  open | body (FAULT=transient, default open)
    TEXT       reply delta text (default "FAULT OK")
    LOG        optional: append one JSON line per POST with `model`, `ok`
               and `status` so a runner can assert the wire sequence

Stdlib only, same posture as eval/tools/fake_scripted_endpoint.py.
"""
import json
import os

from http.server import BaseHTTPRequestHandler, HTTPServer

PORT = int(os.environ.get("PORT", "18089"))
FAULT = os.environ.get("FAULT", "none")
RETIRED = os.environ.get("RETIRED", "")
REPLACEMENT = os.environ.get("REPLACEMENT", "")
FAIL_MODE = os.environ.get("FAIL_MODE", "open")
TEXT = os.environ.get("TEXT", "FAULT OK")
LOG = os.environ.get("LOG", "")

_state = {"posts": 0}


def _log(rec):
    if LOG:
        with open(LOG, "a") as f:
            f.write(json.dumps(rec) + "\n")


def _sse(handler, text):
    chunks = [
        {"choices": [{"index": 0, "delta": {"role": "assistant", "content": text},
                      "finish_reason": None}]},
        {"choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
         "usage": {"prompt_tokens": 50, "completion_tokens": 3}},
    ]
    handler.send_response(200)
    handler.send_header("Content-Type", "text/event-stream")
    handler.end_headers()
    for c in chunks:
        handler.wfile.write(b"data: " + json.dumps(c).encode() + b"\n\n")
    handler.wfile.write(b"data: [DONE]\n\n")
    handler.wfile.flush()


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        body = self.rfile.read(n)
        try:
            req = json.loads(body or b"{}")
        except ValueError:
            req = {}
        model = req.get("model", "")
        _state["posts"] += 1
        post = _state["posts"]

        if FAULT == "retire" and model == RETIRED:
            msg = "Model %s has been deprecated. Use %s instead." % (RETIRED, REPLACEMENT)
            payload = {
                "type": "error",
                "error": {"type": "ModelDeprecated", "message": msg},
                "metadata": {"model": RETIRED, "replacement": REPLACEMENT},
            }
            raw = json.dumps(payload).encode()
            _log({"post": post, "model": model, "status": 410})
            self.send_response(410)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)
            self.wfile.flush()
            return

        if FAULT == "transient" and post == 1:
            _log({"post": post, "model": model, "status": 0, "fault": FAIL_MODE})
            if FAIL_MODE == "body":
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.end_headers()
                self.wfile.flush()
            # Close without a complete response: open-mode closes before
            # status line, body-mode closes after headers with zero events.
            try:
                self.connection.close()
            except OSError:
                pass
            return

        _log({"post": post, "model": model, "status": 200})
        _sse(self, TEXT)

    def log_message(self, *a):
        pass


if __name__ == "__main__":
    HTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
