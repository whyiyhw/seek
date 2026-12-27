#!/usr/bin/env python3
"""c_qi3l36 — RSS under the Paseo session shape: load one transcript, close
it, open the next. Prints the RSS trace for the WITH-close run and the
NO-close control (the latter is the leak the card measured: linear growth).

60 transcripts x 2500 messages (~750KB each) in a throwaway SEEK_HOME; the
fake content is long enough that an unclosed history is visible in RSS.
Usage: python3 docs/evidence/c_qi3l36/scripts/rss-probe.py  (from repo root)
"""
import json, os, subprocess, sys, tempfile, time
root = os.getcwd()
sb = tempfile.mkdtemp(prefix="acp-realism.")
binary = os.path.join(sb, "seek")
subprocess.run(["go","build","-o",binary,"./cmd/seek"], cwd=root, check=True)
home = os.path.join(sb,"home"); sess = os.path.join(home,"sessions"); os.makedirs(sess)
ws = os.path.join(sb,"ws"); os.makedirs(ws)
launch = os.path.join(sb,"launch"); os.makedirs(launch)
N, MSGS = 60, 2500      # ~12.5k messages total, ~750KB transcript each
BIG = "lorem ipsum dolor sit amet " * 12
ids = []
for i in range(N):
    sid = "20260101-%06d-%016x" % (i, i+0x1000); ids.append(sid)
    with open(os.path.join(sess, sid+".jsonl"),"w") as f:
        f.write(json.dumps({"schema_version":3,"id":sid,"created_at":"2026-01-01T00:00:00Z",
                            "updated_at":"2026-01-01T00:00:01Z","model":"deepseek-flash","cwd":ws,"turns":MSGS})+"\n")
        for j in range(MSGS):
            f.write(json.dumps({"role":"user" if j%2==0 else "assistant","content":"%d/%d %s"%(i,j,BIG)})+"\n")
env = {"SEEK_HOME":home,"PATH":os.environ.get("PATH",""),"HOME":home,"DEEPSEEK_API_KEY":"probe-dummy"}
for k in ("ANTHROPIC_API_KEY","OPENAI_API_KEY","GEMINI_API_KEY","GLM_API_KEY","OPENCODE_API_KEY","OPENDESIGN_API_KEY"): env[k]=""
def run(close):
    p = subprocess.Popen([binary,"acp"], cwd=launch, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                         stderr=subprocess.DEVNULL, env=env, text=True)
    def rss():
        o = subprocess.run(["ps","-o","rss=","-p",str(p.pid)],capture_output=True,text=True).stdout.strip()
        return int(o)//1024 if o else 0
    def send(i,m,pr):
        p.stdin.write(json.dumps({"jsonrpc":"2.0","id":i,"method":m,"params":pr})+"\n"); p.stdin.flush()
    def await_id(w):
        while True:
            l = p.stdout.readline()
            try: o=json.loads(l)
            except ValueError: continue
            if o.get("id")==w: return o
    send(1,"initialize",{"protocolVersion":1}); await_id(1)
    send(2,"session/new",{"cwd":ws}); await_id(2)
    seq = 3; samples = []
    for k, sid in enumerate(ids):
        send(seq,"session/load",{"sessionId":sid,"cwd":ws,"mcpServers":[]})
        if "error" in await_id(seq): print("load err", sid); sys.exit(1)
        seq += 1
        if close:
            send(seq,"session/close",{"sessionId":sid})
            if "error" in await_id(seq): print("close err", sid); sys.exit(1)
            seq += 1
        if (k+1) % 10 == 0:
            time.sleep(0.3); samples.append(rss())
    time.sleep(2); samples.append(rss())
    p.stdin.close(); p.wait(timeout=10)
    return samples
no_close = run(False)
close = run(True)
print("transcripts=%d x %d msgs (one at a time, Paseo's shape)" % (N, MSGS))
print("NO close : RSS MB every 10 loads:", no_close)
print("WITH close: RSS MB every 10 loads:", close)
print("growth no-close %d->%d MB, with-close %d->%d MB" % (no_close[0], no_close[-1], close[0], close[-1]))
