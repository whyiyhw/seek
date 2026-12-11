#!/usr/bin/env python3
"""Capture every request body of one seek turn; report byte sizes.

usage: capture.py <out.json> <port>
Prints nothing on the wire except an SSE turn; writes <out.json> with
per-request {tools_bytes, tools_n, system_bytes, body_bytes}.
"""
import json
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

OUT = sys.argv[1]
PORT = int(sys.argv[2])
REQS = []

CHUNK = ('{"id":"chatcmpl-cap","choices":[{"index":0,"delta":{"role":"assistant",'
         '"content":"CAP OK"},"finish_reason":null}]}')
END = ('{"id":"chatcmpl-cap","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],'
       '"usage":{"prompt_tokens":100,"completion_tokens":5,'
       '"prompt_tokens_details":{"cached_tokens":0}}}')


class H(BaseHTTPRequestHandler):
    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        raw = self.rfile.read(n)
        try:
            body = json.loads(raw)
        except Exception:
            body = {}
        tools = body.get("tools") or []
        msgs = body.get("messages") or []
        system = "".join(
            m.get("content") if isinstance(m.get("content"), str)
            else json.dumps(m.get("content"))
            for m in msgs if m.get("role") == "system"
        )
        REQS.append({
            "tools_n": len(tools),
            "tools_bytes": len(json.dumps(tools, separators=(",", ":")),
                               ),
            "tools_names": [t.get("function", {}).get("name") for t in tools],
            "system_bytes": len(system),
            "body_bytes": len(raw),
        })
        with open(OUT, "w") as f:
            json.dump(REQS, f, indent=1)
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for c in (CHUNK, END):
            self.wfile.write(b"data: " + c.encode() + b"\n\n")
        self.wfile.flush()

    def log_message(self, *a):
        pass


HTTPServer(("127.0.0.1", PORT), H).serve_forever()
