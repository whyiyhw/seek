#!/usr/bin/env bash
#
# acp-paseo-capability-check.sh — the follow-up gate for card c_zo7iao
# (upstream getpaseo/paseo#14774, second symptom class): after installing a
# Paseo build that fixes the handshake, one `seek acp` session that runs a
# bash command and compacts once must show, in SEEK_ACP_LOG:
#
#   ① initialize's clientCapabilities carry `terminal` AND
#      `session.compaction` (not just `elicitation`)
#   ② ≥1 agent→client `terminal/*` frame (the lane is reachable at all)
#   ③ ≥1 `sessionUpdate:"compaction_update"` outbound frame (the typed
#      compaction marker instead of the plain-text fallback)
#
# WHY a script: the reading is not greppable. Logs written by binaries
# before c_jisow4 are the shape this handles: TraceLog then prefixed every
# write(2) chunk, so one JSON frame spanned several lines and a line-wise
# grepper silently dropped the big frames (the very pitfall recorded as
# "SEEK_ACP_LOG lines are not frames"); reassembly is kept for old logs.
# This reassembles per (pid, direction) before judging, and separates
# the two readings that look alike on the wire: `terminal/*` frames the
# AGENT sends (seek→client) vs. the word "terminal" merely appearing
# inside a model's own thought.
#
# DIRECTION: the trace tag is `<<` inbound (client→seek, e.g. `initialize`)
# and `>>` outbound (seek→client, e.g. `terminal/create` and every
# `session/update`). The lane's own frames are therefore `>>`; a check that
# greps inbound for them can never fire, so a FIXED upstream would still
# read NOT-MET. The fixtures pin both sides (a `terminal/*` request that
# only appears inbound must not count).
#
# TWO MODES
#
#   bash scripts/acp-paseo-capability-check.sh            # fixtures (default)
#       Deterministic: writes synthetic logs into a mktemp sandbox and asserts
#       the gate FAILS the unfixed shape, PASSES the fixed one, and still
#       FAILS when the `terminal/create` request is logged inbound (`<<`)
#       instead of outbound (`>>`) — i.e. the assertions bite in both
#       directions, and ② cannot be satisfied by the wrong side of the wire.
#       Plus a frame split across write(2) chunks must be reassembled. This is
#       the form the selftest entry dispatches (auto-discovered via
#       scripts/*.sh, c_aqbdaz), so it is lane-runnable.
#
#   bash scripts/acp-paseo-capability-check.sh <log>      # the real gate
#       Judges an actual SEEK_ACP_LOG from a real Paseo session. Exit 0 =
#       acceptance met, 1 = not met (the honest red while #14774 is open).
#       NOT lane-runnable by design: it needs a real Paseo install and a
#       real session, which live outside the verify sandbox.
#
# Env: none. Needs python3 (frame reassembly + parsed-JSON assertions).
# Bash 3.2 compatible.

set -u

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# judge <log> — print the three criterion lines, exit 0 iff all three hold.
judge() {
  python3 - "$1" <<'PY'
import json, re, sys

PREFIX = re.compile(r"^(\d{4}-\d{2}-\d{2}T[0-9:.]+Z) pid=(\d+) (<<|>>) ")
MAX_BUFFER = 256 * 1024


def frames(path):
    """Reassemble protocol frames. Binaries before c_jisow4 prefix each
    write(2) chunk, so a frame can span lines there; newer logs are one
    frame per line and pass through unchanged. Kept for the older logs."""
    buf = {}
    with open(path, "rb") as f:
        for raw in f:
            line = raw.decode("utf-8", "replace").rstrip("\n")
            m = PREFIX.match(line)
            if not m:
                continue
            ts, pid, d = m.group(1), m.group(2), m.group(3)
            body = line[m.end():]
            cur = buf.get((pid, d))
            if cur is None:
                cur = buf[(pid, d)] = body
            else:
                cur = buf[(pid, d)] = cur + body
            if len(cur) > MAX_BUFFER:
                buf.pop((pid, d), None)
                continue
            t = cur.strip()
            if t[:1] not in ("{", "["):
                continue
            try:
                obj = json.loads(t)
            except ValueError:
                continue
            buf.pop((pid, d), None)
            yield pid, d, obj


path = sys.argv[1]
inits = 0
caps_ok = 0
terminal_frames = 0
compaction_frames = 0
fallback_notices = 0
for pid, d, obj in frames(path):
    m = obj.get("method")
    if not isinstance(m, str):
        continue
    if m == "initialize" and d == "<<":
        inits += 1
        caps = (obj.get("params") or {}).get("clientCapabilities") or {}
        has_term = caps.get("terminal") is True
        sess = caps.get("session")
        has_compact = isinstance(sess, dict) and isinstance(sess.get("compaction"), dict)
        if has_term and has_compact:
            caps_ok += 1
    elif m.startswith("terminal/") and d == ">>" and "result" not in obj and "error" not in obj:
        terminal_frames += 1
    elif m == "session/update" and d == ">>":
        u = (obj.get("params") or {}).get("update") or {}
        su = u.get("sessionUpdate")
        if su == "compaction_update":
            compaction_frames += 1
        elif su == "agent_message_chunk":
            c = u.get("content")
            if isinstance(c, dict) and "Context compacted" in (c.get("text") or ""):
                fallback_notices += 1

c1 = inits > 0 and caps_ok == inits
ok = (
    (c1, "① initialize advertises terminal + session.compaction (%d/%d handshakes)" % (caps_ok, inits)),
    (terminal_frames > 0, "② agent→client terminal/* frames ≥ 1 (got %d)" % terminal_frames),
    (compaction_frames > 0, "③ compaction_update frames ≥ 1 (got %d, plain-text fallbacks %d)" % (compaction_frames, fallback_notices)),
)
for passed, line in ok:
    print("   %s %s" % ("PASS" if passed else "FAIL", line))
print("VERDICT %s" % ("ACCEPTANCE-MET" if all(p for p, _ in ok) else "ACCEPTANCE-NOT-MET"))
sys.exit(0 if all(p for p, _ in ok) else 1)
PY
}

# --- fixtures mode (default; the deterministic, lane-runnable form) ----------
fixtures() {
  local tmp rc=0
  tmp="$(mktemp -d "${TMPDIR:-/tmp}/zo7iao-cap.XXXXXX")" || return 3
  trap 'rm -rf "$tmp"' RETURN

  # Shape A — the unfixed upstream handshake: capabilities carry elicitation
  # only; a bash call runs locally (no terminal/*); the compaction notice
  # degrades to a plain agent_message_chunk. The gate MUST say not-met.
  cat >"$tmp/unfixed.log" <<'EOF'
2026-12-25T00:00:00.000Z pid=1 << {"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"elicitation":{"form":{}}},"clientInfo":{"name":"paseo","version":"0.22.4"}}}
2026-12-25T00:00:01.000Z pid=1 >> {"jsonrpc":"2.0","id":0,"result":{"protocolVersion":1,"agentCapabilities":{}}}
2026-12-25T00:00:02.000Z pid=1 >> {"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"c1","kind":"execute","name":"bash","title":"bash echo hi","status":"in_progress"}}}
2026-12-25T00:00:03.000Z pid=1 >> {"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"Context compacted — continuing the task."}}}}
EOF

  # Shape B — the fixed upstream handshake: capabilities carry terminal and
  # session.compaction; the bash call is delegated, so seek's OWN
  # `terminal/create` request goes out (`>>`) and the client's answer comes
  # back (`<<`); the compaction marker goes out typed. The gate MUST say met.
  cat >"$tmp/fixed.log" <<'EOF'
2026-12-25T00:00:00.000Z pid=2 << {"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":true,"session":{"compaction":{}},"elicitation":{"form":{}}},"clientInfo":{"name":"paseo","version":"0.22.6"}}}
2026-12-25T00:00:01.000Z pid=2 >> {"jsonrpc":"2.0","id":0,"result":{"protocolVersion":1,"agentCapabilities":{}}}
2026-12-25T00:00:02.000Z pid=2 >> {"jsonrpc":"2.0","id":"p1","method":"terminal/create","params":{"sessionId":"s","command":"/usr/bin/env","args":["-i","--","PATH=/usr/bin","/bin/sh","-c","echo hi"]}}
2026-12-25T00:00:02.500Z pid=2 << {"jsonrpc":"2.0","id":"p1","result":{"terminalId":"t1"}}
2026-12-25T00:00:03.000Z pid=2 >> {"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"compaction_update","compactionId":"k1","status":"completed","summary":[{"type":"text","text":"Context compacted — continuing the task."}]}}}
EOF

  # Shape C — the direction guard: capabilities fixed, compaction typed,
  # but the `terminal/create` request logged INBOUND (`<<`, where only the
  # client's own frames belong). A check that reads the request on the wrong
  # side would call this met; it must read not-met.
  sed 's|2026-12-25T00:00:02.000Z pid=2 >> {"jsonrpc":"2.0","id":"p1","method":"terminal/create"|2026-12-25T00:00:02.000Z pid=2 << {"jsonrpc":"2.0","id":"p1","method":"terminal/create"|' \
    "$tmp/fixed.log" >"$tmp/reversed.log"

  if judge "$tmp/unfixed.log" >"$tmp/unfixed.out" 2>&1; then
    echo "FAIL: the gate passed the unfixed-upstream fixture (assertions do not bite)" >&2
    sed 's/^/      /' "$tmp/unfixed.out" >&2
    rc=1
  fi
  if ! judge "$tmp/fixed.log" >"$tmp/fixed.out" 2>&1; then
    echo "FAIL: the gate rejected the fixed-upstream fixture (assertions are wrong)" >&2
    sed 's/^/      /' "$tmp/fixed.out" >&2
    rc=1
  fi
  if judge "$tmp/reversed.log" >"$tmp/reversed.out" 2>&1; then
    echo "FAIL: the gate counted an inbound terminal/create as the agent's request (② ignores direction)" >&2
    sed 's/^/      /' "$tmp/reversed.out" >&2
    rc=1
  fi
  grep -q 'VERDICT ACCEPTANCE-NOT-MET' "$tmp/unfixed.out" || { echo "FAIL: unfixed fixture did not reach a verdict" >&2; rc=1; }
  grep -q 'VERDICT ACCEPTANCE-MET' "$tmp/fixed.out" || { echo "FAIL: fixed fixture did not reach a verdict" >&2; rc=1; }
  grep -q 'FAIL ② ' "$tmp/reversed.out" || { echo "FAIL: the direction guard fixture failed for the wrong reason" >&2; rc=1; }

  # A big frame split across many write(2) chunks must still be judged: one
  # frame per line is exactly the reading the recorded pitfall warns about.
  { printf '2026-12-25T00:00:00.000Z pid=3 << '
    printf '{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":1,'
    printf '"clientCapabilities":{"terminal":true,"session":{"compaction":{}}},'
    printf '"clientInfo":{"name":"paseo","version":"0.22.6"}}}'
    printf '\n'
  } >"$tmp/split.log"
  judge "$tmp/split.log" >"$tmp/split.out" 2>&1
  grep -q 'PASS ① ' "$tmp/split.out" || { echo "FAIL: a frame split across chunks was not reassembled" >&2; rc=1; }

  [ "$rc" -eq 0 ] && echo "acp-paseo-capability-check: fixtures ok (unfixed red / fixed green / inbound terminal/create red / split frames reassembled)"
  return "$rc"
}

case "${1:-}" in
  -h | --help)
    sed -n '2,40p' "$ROOT/scripts/acp-paseo-capability-check.sh" | sed 's/^# \{0,1\}//'
    exit 0
    ;;
  "")
    fixtures
    ;;
  *)
    [ -f "$1" ] || { echo "acp-paseo-capability-check: no such log: $1" >&2; exit 2; }
    judge "$1"
    ;;
esac
