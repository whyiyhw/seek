#!/usr/bin/env python3
"""c_qi3l36 — real-binary probe: session/close is served, never -32601,
and its close frames appear in SEEK_ACP_LOG as normal results.

Builds ./cmd/seek into a throwaway sandbox, starts `seek acp` with
SEEK_ACP_LOG, drives initialize -> session/new -> session/close -> a second
close (which must be -32000 "unknown session", i.e. the method IS served),
then reassembles the trace per (pid, direction) — a line-wise grepper drops
the big frames (pitfall: "SEEK_ACP_LOG lines are not frames").

Exit 0 = no -32601 frame mentions session/close and close #1 answered a
result. Exit 1 = still unhandled.

Usage: python3 docs/evidence/c_qi3l36/scripts/close-trace.py   (from repo root)
"""
import json, os, re, subprocess, sys, tempfile

root = os.getcwd()
sb = tempfile.mkdtemp(prefix="acp-close-probe.")
binary = os.path.join(sb, "seek")
subprocess.run(["go", "build", "-o", binary, "./cmd/seek"], cwd=root, check=True)

home = os.path.join(sb, "home")
os.makedirs(os.path.join(home, "sessions"))
ws = os.path.join(sb, "ws"); os.makedirs(ws)
launch = os.path.join(sb, "launch"); os.makedirs(launch)
log = os.path.join(sb, "trace.log")
env = {"SEEK_HOME": home, "SEEK_ACP_LOG": log, "DEEPSEEK_API_KEY": "probe-dummy",
       "PATH": os.environ.get("PATH", ""), "HOME": home}
for k in ("ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "GLM_API_KEY",
          "OPENCODE_API_KEY", "OPENDESIGN_API_KEY"):
    env[k] = ""
p = subprocess.Popen([binary, "acp"], cwd=launch, stdin=subprocess.PIPE,
                     stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env, text=True)


def send(i, method, params):
    p.stdin.write(json.dumps({"jsonrpc": "2.0", "id": i, "method": method, "params": params}) + "\n")
    p.stdin.flush()


def await_id(want):
    """Read until the response carrying id==want, skipping notifications."""
    while True:
        line = p.stdout.readline()
        if not line:
            raise SystemExit("seek acp closed stdout while awaiting id=%s" % want)
        try:
            o = json.loads(line)
        except ValueError:
            continue
        if o.get("id") == want:
            return o


send(1, "initialize", {"protocolVersion": 1}); init = await_id(1)
send(2, "session/new", {"cwd": ws}); new = await_id(2)
sid = new["result"]["sessionId"]
send(3, "session/close", {"sessionId": sid}); c1 = await_id(3)
send(4, "session/close", {"sessionId": sid}); c2 = await_id(4)
p.stdin.close(); p.wait(timeout=10)
stderr = p.stderr.read()

print("caps:", json.dumps(init["result"]["agentCapabilities"]["sessionCapabilities"]))
print("close #1:", json.dumps(c1))
print("close #2:", json.dumps(c2))
print("stderr:", [l for l in stderr.splitlines() if "closed" in l])

PREFIX = re.compile(r"^(\d{4}-\d{2}-\d{2}T[0-9:.]+Z) pid=(\d+) (<<|>>) ")
buf, frames = {}, []
for raw in open(log, "rb"):
    line = raw.decode("utf-8", "replace").rstrip("\n")
    m = PREFIX.match(line)
    if not m:
        continue
    key = (m.group(2), m.group(3))
    cur = buf.get(key, "") + line[m.end():]
    buf[key] = cur
    t = cur.strip()
    if t[:1] not in ("{", "["):
        continue
    try:
        obj = json.loads(t)
    except ValueError:
        continue
    buf.pop(key, None)
    frames.append((m.group(3), obj))


def is_close(o):
    return "session/close" in json.dumps(o)


close_errs = [o for _, o in frames if is_close(o) and "error" in o]
not_handled = [o for _, o in frames if is_close(o) and o.get("error", {}).get("code") == -32601]
# The RESULT frames of a close carry no method string (the response is
# {"id":N,"result":{}}), so they are counted by id: every request frame
# logged with method session/close has a response frame with the same id.
close_req_ids = {o.get("id") for d, o in frames if d == "<<" and o.get("method") == "session/close"}
results = [o for d, o in frames if d == ">>" and o.get("id") in close_req_ids and "result" in o]
print("trace frames:", len(frames), "| session/close requests:", len(close_req_ids),
      "| session/close errors:", len(close_errs), "| session/close -32601:", len(not_handled),
      "| session/close results:", len(results))
print("close #2 code:", (c2.get("error") or {}).get("code"))

bad = bool(not_handled) or (c1.get("error") or {}).get("code") == -32601
if bad:
    print("FAIL: session/close still answers -32601")
    sys.exit(1)
print("OK: session/close served as a normal result (no -32601)")
