#!/usr/bin/env python3
"""Per-line json.loads failure rate on a SEEK_ACP_LOG file (card c_jisow4).

Each payload line is `<ts> pid=<pid> <<|>> <body>`; a body that does not
parse as JSON means the writer split a frame across lines. Usage:
    python3 measure-lines.py /tmp/seek-acp.log [...]
"""
import json, os, re, sys
PREFIX = re.compile(r'^(\d{4}-\d{2}-\d{2}T[0-9:.]+Z) pid=(\d+) (<<|>>) ')

def measure(path):
    pids = set(); tot = bad = 0
    inb = inbad = 0; init = initbad = 0
    with open(path, 'rb') as f:
        for raw in f:
            s = raw.decode('utf-8', 'replace').rstrip('\n')
            m = PREFIX.match(s)
            if not m:
                continue  # banner / unprefixed
            pids.add(m.group(2)); d = m.group(3); body = s[m.end():]
            if not body.strip():
                continue
            tot += 1
            try:
                obj = json.loads(body); ok = True
            except ValueError:
                ok = False; bad += 1
            if d == '<<':
                inb += 1
                if not ok: inbad += 1
                if body.startswith('{') and '"method":"initialize"' in body:
                    init += 1
                    if not ok: initbad += 1
    def pct(a, b): return 100.0 * a / b if b else 0.0
    print(f"{os.path.basename(path)}: bytes={os.path.getsize(path)} pids={len(pids)} "
          f"payload={tot} bad={bad} ({pct(bad, tot):.2f}%) "
          f"inbound={inb} bad={inbad} ({pct(inbad, inb):.2f}%) "
          f"initialize={init} bad={initbad}")

if __name__ == '__main__':
    for p in sys.argv[1:]:
        measure(p)
