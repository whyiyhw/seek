import json, sys, os
from http.server import BaseHTTPRequestHandler, HTTPServer
OUT = sys.argv[1]; PORT = int(sys.argv[2])
CHUNK = ('{"id":"c","choices":[{"index":0,"delta":{"role":"assistant","content":"OK"},"finish_reason":null}]}')
END = ('{"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":0}}}')
class H(BaseHTTPRequestHandler):
    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        raw = self.rfile.read(n)
        body = json.loads(raw)
        json.dump({"tools": body.get("tools") or [], "body_bytes": len(raw)},
                  open(OUT, "w"))
        self.send_response(200); self.send_header("Content-Type","text/event-stream"); self.end_headers()
        for c in (CHUNK, END):
            self.wfile.write(b"data: " + c.encode() + b"\n\n")
        self.wfile.flush()
    def log_message(self, *a): pass
HTTPServer(("127.0.0.1", PORT), H).serve_forever()
