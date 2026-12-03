#!/usr/bin/env bash
#
# web-gate.sh — the W1.5 zero-build-chain gate (card c_ph2zax,
# feature-web-frontend §4.2/§4.3/§8): two assertions that keep the web
# frontend's asset pipeline free of a node toolchain and inside its
# binary-size budget.
#
#   1. no node build chain  — repo root must carry none of
#      package.json / package-lock.json / yarn.lock / pnpm-lock.yaml /
#      bun.lockb / node_modules. The page is vanilla JS served from
#      go:embed; the day any of these appears, the zero-build-chain
#      premise (§4.2's chosen row) is gone and this gate says so.
#   2. binary size gate     — a linux/amd64 CGO_ENABLED=0 build of
#      ./cmd/seek must not exceed the pin in
#      scripts/web-size-baseline.txt by more than 200KB. Fail =
#      shrink, or ratchet the pin by the card's OWN measured delta
#      (the escape hatch for asset-line growth is the `web` build tag,
#      §4.3 — not this ratchet).
#
# Usage:  scripts/web-gate.sh                     (gate; exit 1 on trip)
#         scripts/web-gate.sh --ratchet <BYTES>   (move the pin BY DELTA:
#                            +N when this change grew the binary by N,
#                            -N when it shrank; comments survive)
#         scripts/web-gate.sh --update-baseline   RETIRED 2026-12-01
#                            (c_scmwbi). It re-measured the ABSOLUTE size
#                            on whatever checkout ran it, baking that
#                            checkout's build-path/toolchain skew into
#                            the pin: same tree, main checkout builds
#                            ~8.5KB heavier than a short /tmp clone, and
#                            the CI line then runs that much looser than
#                            the 200KB this gate claims. It errors out —
#                            use --ratchet.
# Env:    WEB_SIZE_BASELINE  baseline file
#                            (default scripts/web-size-baseline.txt; the
#                            override exists so this gate's own pin
#                            arithmetic can be exercised without touching
#                            the real pin)
#
# Bash 3.2 compatible (no assoc arrays, no mapfile); macOS ships 3.2.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BASELINE_FILE="${WEB_SIZE_BASELINE:-$ROOT/scripts/web-size-baseline.txt}"
BUDGET=$((200 * 1024))

# ---- 1. no node build chain (repo root) ----
cd "$ROOT"
for f in package.json package-lock.json yarn.lock pnpm-lock.yaml bun.lockb node_modules; do
  if [ -e "$f" ]; then
    echo "::error::$f exists at the repo root — the web frontend is zero-build-chain (feature-web-frontend §4.2); vendor single-file libs instead"
    exit 1
  fi
done
echo "no-node: repo root clean (no package.json / lockfiles / node_modules)"

# ---- 2. binary size gate ----
baseline() {
  # first non-comment line of the baseline file ([[:space:]] not \s —
  # the GNU/mawk regex dialects on ubuntu-latest don't take \s)
  grep -vE '^[[:space:]]*(#|$)' "$BASELINE_FILE" | head -1 | tr -d '[:space:]'
}

build_size() {
  local out
  # not `mktemp -t seek-size`: GNU coreutils reads -t's arg as a
  # TEMPLATE and demands X's ("too few X's") — BSD just prefixes.
  # Path-with-template works everywhere; cf. install-serve.sh:68.
  out="$(mktemp "${TMPDIR:-/tmp}/seek-size.XXXXXX")"
  # shellcheck disable=SC2064  # trap needs the expansion now
  trap "rm -f '$out'" EXIT
  GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o "$out" ./cmd/seek
  wc -c < "$out" | tr -d '[:space:]'
}

if [ "${1:-}" = "--update-baseline" ]; then
  echo "::error::--update-baseline is RETIRED (2026-12-01, c_scmwbi): it re-measured the ABSOLUTE build size on whatever checkout invoked it, so the pin absorbed that checkout's build-path/toolchain skew (main checkout vs a short /tmp clone: ~8.5KB apart on the same tree — see the 2026-12-01 entry in scripts/web-size-baseline.txt). Ratchet BY DELTA instead: scripts/web-gate.sh --ratchet <+BYTES>"
  exit 2
fi

if [ "${1:-}" = "--ratchet" ]; then
  if [ "$#" -lt 2 ]; then
    echo "usage: scripts/web-gate.sh --ratchet <BYTES>（+N 涨 / -N 缩，单位字节）" >&2
    exit 2
  fi
  delta="${2#+}"
  # Integer only, and no leading zeros: bash reads `0009` as octal (and
  # rejects `0009` outright), so a zero-padded delta would either abort
  # with a syntax error or silently mean 7 instead of 9. Reject the shape
  # before any arithmetic runs.
  case "${delta}" in
    ''|*[!0-9-]*|-|*--*|0?*|-0?*)
      echo "::error::--ratchet 只接受整数字节数（+N / -N / N，不补前导零），收到 '${2}'" >&2
      exit 2
      ;;
  esac
  # Magnitude sanity: bash arithmetic wraps on overflow, so a fat-fingered
  # delta would silently write a nonsense pin. A single card's delta has
  # never exceeded ~250KB (c_vxh4ro, 62 commits of accumulated drift);
  # 10MB is far past any legitimate use.
  if [ "$(( ${delta#-} ))" -ge $((10 * 1024 * 1024)) ]; then
    echo "::error::--ratchet 的幅度 ${delta}B 超出合理范围（|delta| < 10MB）——单个改动不可能长/缩这么多，检查是否多打了零" >&2
    exit 2
  fi
  if [ ! -f "$BASELINE_FILE" ]; then
    echo "::error::baseline file $BASELINE_FILE missing — --ratchet 只调整已有的 pin，不创建（先在 main 上恢复该文件）" >&2
    exit 1
  fi
  old="$(baseline)"
  case "${old}" in
    ''|*[!0-9]*|0?*)
      # 0?* 同前导零：$(( )) 会把 0xxx 当八进制，读成另一个数
      echo "::error::读不到可用的现有 pin（基线文件首个非注释行 = '${old}'，须为不补前导零的整数），拒绝据此做算术" >&2
      exit 1
      ;;
  esac
  new=$(( old + delta ))
  if [ "$new" -le 0 ]; then
    echo "::error::棘轮后 pin 变成 ${new}B（旧 ${old}B + ${delta}B）——不是合法体积，拒绝写入" >&2
    exit 1
  fi
  # rewrite only the number line: comments survive verbatim
  awk -v n="$new" '
    !done && $0 !~ /^[[:space:]]*(#|$)/ { print n; done=1; next }
    { print }
  ' "$BASELINE_FILE" > "$BASELINE_FILE.tmp" && mv "$BASELINE_FILE.tmp" "$BASELINE_FILE"
  echo "pin ratcheted: ${old}B → ${new}B（delta ${delta}B，$(basename "$BASELINE_FILE")）—— 同一次提交里把这笔增量与理由写进文件注释（只认 delta，不认绝对值重测）"
  exit 0
fi

if [ ! -f "$BASELINE_FILE" ]; then
  echo "::error::baseline file $BASELINE_FILE missing — restore it from main (this gate ratchets an existing pin; it never mints one)"
  exit 1
fi

base="$(baseline)"
size="$(build_size)"
if [ -z "$base" ] || [ -z "$size" ]; then
  echo "::error::could not read sizes (baseline=$base built=$size)"
  exit 1
fi

over=$(( size - base ))
if [ "$over" -gt "$BUDGET" ]; then
  echo "::error::seek binary grew ${over}B over the pin ${base}B (budget ${BUDGET}B, feature-web-frontend §4.3): built ${size}B"
  echo "::error::shrink it, or ratchet the pin by THIS change's own measured delta: scripts/web-gate.sh --ratchet +<delta> + a justification comment in the same commit"
  exit 1
fi
if [ "$over" -lt -$((100 * 1024)) ]; then
  echo "note: binary is $(( -over ))B BELOW the pin — ratchet it down by that delta: scripts/web-gate.sh --ratchet -$(( -over ))"
fi
echo "size-gate: built ${size}B, pin ${base}B, delta ${over}B (budget ${BUDGET}B) — ok"
