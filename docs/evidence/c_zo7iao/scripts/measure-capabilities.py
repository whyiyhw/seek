#!/usr/bin/env python3
"""Reassemble SEEK_ACP_LOG frames (TraceLog prefixes every write chunk) and
report the capability/terminal/compaction readings for card c_zo7iao."""
import json, re, sys, collections

PREFIX = re.compile(r"^(\d{4}-\d{2}-\d{2}T[0-9:.]+Z) pid=(\d+) (<<|>>) ")
MAX_BUFFER = 256 * 1024

def frames(path):
    buf = {}
    with open(path, 'rb') as f:
        for line in f:
            line = line.decode('utf-8', 'replace').rstrip("\n")
            m = PREFIX.match(line)
            if not m:
                continue
            ts, pid, d, body = m.group(1), m.group(2), m.group(3), line[m.end():]
            k = (pid, d)
            cur = buf.get(k)
            if cur is None:
                cur = buf[k] = [ts, body]
            else:
                cur[1] += body
            if len(cur[1]) > MAX_BUFFER:
                buf.pop(k, None); continue
            t = cur[1].strip()
            if t[:1] not in ('{', '['):
                continue
            try:
                obj = json.loads(t)
            except ValueError:
                continue
            buf.pop(k, None)
            yield ts, pid, d, obj

def main(paths):
    for path in paths:
        init_ok = init_bare = 0
        versions = collections.Counter()
        caps = collections.Counter()
        methods = collections.Counter()
        updates = collections.Counter()
        notice_chunks = 0
        pids = set()
        for ts, pid, d, obj in frames(path):
            pids.add(pid)
            m = obj.get('method')
            if 'result' in obj or 'error' in obj:
                continue
            if m is None:
                continue
            # Trace tag: `<<` inbound (client→seek, e.g. initialize), `>>`
            # outbound (seek→client, e.g. terminal/create, session/update).
            # Reading a lane's own frames on the inbound side silently reports
            # zero even on a fixed client.
            if d == '<<':
                if m == 'initialize':
                    p = obj.get('params') or {}
                    cc = p.get('clientCapabilities')
                    caps[json.dumps(cc, sort_keys=True)] += 1
                    ci = p.get('clientInfo') or {}
                    versions[f"{ci.get('name')}@{ci.get('version')}"] += 1
                    init_ok += 1
                    if cc == {"elicitation": {"form": {}}}:
                        init_bare += 1
            else:
                if m.startswith('terminal/'):
                    methods['>>' + m] += 1
                elif m == 'session/update':
                    u = obj['params']['update']
                    su = u.get('sessionUpdate')
                    if su == 'compaction_update':
                        methods['compaction_update'] += 1
                    if su in ('agent_message_chunk', 'agent_thought_chunk'):
                        c = u.get('content') or {}
                        if isinstance(c, dict) and 'Context compacted' in (c.get('text') or ''):
                            if su == 'agent_message_chunk':
                                notice_chunks += 1
                                methods['fallback:agent_message_chunk(compacted)'] += 1
        print(f"== {path}")
        print(f"   pids={len(pids)} initialize={init_ok} bare-literal={init_bare}")
        print(f"   clientInfo: {dict(versions)}")
        print(f"   capabilities: {dict(caps)}")
        print(f"   terminal/* frames (>> = seek→client): { {k: v for k, v in methods.items() if 'terminal/' in k} }")
        print(f"   compaction_update frames: {methods.get('compaction_update', 0)}")
        print(f"   compaction fallback (agent_message_chunk 'Context compacted'): {notice_chunks}")

if __name__ == '__main__':
    main(sys.argv[1:])
