#!/usr/bin/env bash
# eval/ablate.sh — v8 pillar T: bare-core vs full-toolset dual run.
# (docs/prd/v8.md §4 柱 T · T2, card c_w3vhcm; prerequisite: the -tools
# whitelist flag, v8·T1.)
#
# Runs every eval case through eval/run.sh in two lanes, N passes each:
#   full lane — default tool registry (all tools attached)
#   bare lane — -tools read,edit,write,bash,grep (the v8 kernel five)
#
# and prints (and saves) a per-case comparison table — pass, turns,
# tool_calls, prompt/completion tokens, cost — plus a TOTAL row and a
# dispersion block (c_bf4q4x).
#
# Usage:
#   eval/ablate.sh                              # all cases, ./seek
#   eval/ablate.sh <case-name>                  # one case, ./seek
#   eval/ablate.sh <case-name> <binary-path>    # one case, named binary
#   eval/ablate.sh '' <binary-path>             # all cases, named binary
#
# Env knobs:
#   SEEK_ABLATE_PASSES  N passes per lane (default 3, integer >= 1).
#                       Passes are INTERLEAVED (full p1, bare p1, full
#                       p2, ...) and each pass is a separate run.sh
#                       invocation at --rounds 1 — deliberately NOT
#                       run.sh --rounds N, which repeats one case back
#                       to back so rounds 2..N find that exact prompt's
#                       prefix already in the provider cache and
#                       understate both cost and spread.
#   SEEK_ABLATE_LANE    run the curated list eval/lane-<name>.txt
#                       instead of all cases (forwarded as run.sh
#                       --lane; mutually exclusive with <case-name>).
#                       Cost control: N x 2 x |cases| seek invocations.
#
# Why N passes (c_bf4q4x): the first ablation (2026-11-18, v8 §9.2) was
# one pass per lane; its "bare saves 43%" headline moved to ~27% once
# two rows with a token-accounting bug were dropped (77% / ~23% under
# the TOTAL rule below, which also drops the third lane-invariant
# runner) and per-case trajectory noise (one case alone differed by 22k
# cache-miss tokens — drop it too and the saving is ~14%) dominated the
# rest. One pass cannot tell signal from noise; the table now reports
# per-case MEDIANS plus each pass's own bare/full cost ratio so the
# spread is visible.
#
# What counts in TOTAL — only cases that are comparable:
#   - lane-INVARIANT runner.sh cases are EXCLUDED: run.sh does not
#     inject -tools into a runner's own invocations, so unless the
#     runner forwards SEEK_EVAL_EXTRA_ARGS both lanes run the identical
#     command and any F/B delta is pure noise. "Forwards" is read
#     mechanically: runner.sh, or an eval/tools/*.sh it names (the
#     anchor shims exec eval/tools/anchor-runner.sh), references
#     SEEK_EVAL_EXTRA_ARGS. Runners that do are lane-aware and count.
#   - rows with cache_hit_tokens > prompt_tokens are EXCLUDED and named:
#     a negative cache miss is an accounting bug, not data. run.sh used
#     to read prompt/completion off the FIRST agent_end of a fresh →
#     -resume chain and the hit off the last (agent_end is a
#     session-to-date cumulative, see run.sh billed_tokens); that is
#     fixed, so this rule is now a guard — it should name nothing.
#   - a case missing from either lane is EXCLUDED and named.
# Every case still gets its table row; the last column says whether it
# is in TOTAL and why not.
#
# LANE ISOLATION — the load-bearing rule: BOTH lanes write to
# eval/ablation/{full,bare}/, NEVER to eval/results/. eval/results/ is
# the data source for scripts/eval-trend.sh regression reports;
# ablation rows there would fabricate regressions. run.sh is steered
# via its env knobs (see eval/README.md § Ablation):
#   SEEK_EVAL_RESULTS_DIR  — per-pass scratch sink (a temp dir); rows
#                            are then appended to the lane file tagged
#                            {ablate_run, ablate_pass}
#   SEEK_EVAL_EXTRA_ARGS   — appended seek args (bare lane only)
# The table reads ONLY this invocation's rows (matching ablate_run), so
# earlier same-day runs in the same lane file never leak into it.
#
# PROVIDER LANE: this script sets no SEEK_EVAL_PROVIDER* knobs, so both
# lanes ride run.sh's DEFAULT lane — the OpenCode Go subscription's
# deepseek-v4.1-flash since the 2026-11-20 user call (ablation runs are
# batch by definition; they must not burn the metered key either).
# Export SEEK_EVAL_PROVIDER=opendesign to ride the second subscription
# lane (same default wire model). Falling back to the metered key lane
# means explicitly exporting SEEK_EVAL_PROVIDER=deepseek (a human
# decision — see eval/README.md § "Provider lane").
#
# Cost column: deepseek-v4.1-flash card ($0.30/M cache-miss · $0.006/M
# cache-hit · $1.20/M output — internal/pricing standardRates; same
# formula as pricing.Cost). Result rows do not record the model, so
# both lanes are priced on the same card — on other lanes read the F/B
# ratio, not the absolute $.
#
# Output: the table goes to stdout AND to
# eval/ablation/<date>-<version>-<run>.md (unchecked-in by intent:
# commit the .md manually when a run is meant for docs/prd/v8.md §9).
# The tagged per-lane JSONL rows stay in eval/ablation/{full,bare}/ for
# re-analysis.
#
# Exit codes: 0 = both lanes measured (per-case FAILs are ablation
# DATA, not an ablate failure — run.sh prints its own pass/fail
# summaries); 2 = setup error (missing binary/jq, bad knob, empty lane).
#
# macOS bash 3.2 compatible: no mapfile, no associative arrays; plain
# strings instead of arrays throughout.

set -u  # treat unset vars as errors; do NOT set -e — a failing case
        # inside a lane is data, and run.sh already handles iteration.

repo_root=$(cd "$(dirname "$0")/.." && pwd)
eval_root="$repo_root/eval"
cases_dir="$eval_root/cases"
ablation_root="$eval_root/ablation"
BARE_TOOLS="read,edit,write,bash,grep"

# Default expansions use the :- form throughout (set-but-empty counts as
# unset) — bash 3.2 + set -u discipline, same family as the pitfalls.md
# "bash 3.2 under set -u" entry. `${1-}` would pass an explicitly-empty
# arg through, e.g. `ablate.sh '' ''` → binary="" instead of ./seek.
case_filter=${1:-}
binary=${2:-$repo_root/seek}

if [[ ! -x "$binary" ]]; then
  echo "ablate: binary not found or not executable: $binary" >&2
  echo "        (build it first: go build -o seek ./cmd/seek)" >&2
  exit 2
fi
if ! command -v jq >/dev/null 2>&1; then
  echo "ablate: jq is required but not installed" >&2
  exit 2
fi

passes=${SEEK_ABLATE_PASSES:-3}
case "$passes" in
  ''|*[!0-9]*|0*)
    echo "ablate: SEEK_ABLATE_PASSES needs an integer >= 1 (got: $passes)" >&2
    exit 2
    ;;
esac
ablate_lane=${SEEK_ABLATE_LANE:-}
if [[ -n "$ablate_lane" && -n "$case_filter" ]]; then
  echo "ablate: SEEK_ABLATE_LANE and an explicit case name are mutually exclusive" >&2
  exit 2
fi

mkdir -p "$ablation_root/full" "$ablation_root/bare"

# One id per ablate invocation; every row this run appends carries it,
# and the table reads only rows that do.
run_id="$(date -u +%Y%m%dT%H%M%SZ)-$$"
full_jsonl=""
bare_jsonl=""

# lane LABEL SUBDIR PASS [EXTRA_ARGS] — run eval/run.sh once (rounds 1)
# into a scratch sink, then append its rows to the lane file tagged
# {ablate_run, ablate_pass}. The lane file is fixed on the lane's first
# pass (run.sh's <date>-<version>.jsonl name), so a midnight-crossing
# run still lands in one file per lane.
lane() {
  local label=$1 subdir=$2 pass=$3 extra=${4:-}
  echo
  echo "==================================================================="
  echo "ablate: lane $label  pass $pass/$passes  (results: $ablation_root/$subdir/)"
  echo "==================================================================="
  local sink
  sink=$(mktemp -d "${TMPDIR:-/tmp}/ablate-$subdir-p$pass.XXXXXX") || exit 2
  if [[ -n "$ablate_lane" ]]; then
    SEEK_EVAL_RESULTS_DIR="$sink" \
    SEEK_EVAL_EXTRA_ARGS="$extra" \
    bash "$eval_root/run.sh" --lane "$ablate_lane" '' "$binary"
  else
    SEEK_EVAL_RESULTS_DIR="$sink" \
    SEEK_EVAL_EXTRA_ARGS="$extra" \
    bash "$eval_root/run.sh" "$case_filter" "$binary"
  fi
  local rc=$?
  if [[ $rc -eq 2 ]]; then
    rm -rf "$sink"
    echo "ablate: run.sh exited 2 in lane $label pass $pass (setup error); aborting" >&2
    exit 2
  fi
  local src
  src=$(ls -t "$sink"/*.jsonl 2>/dev/null | head -1)
  if [[ -z "$src" ]]; then
    rm -rf "$sink"
    echo "ablate: lane $label pass $pass wrote no results file" >&2
    exit 2
  fi
  local dest
  case "$subdir" in
    full) [[ -z "$full_jsonl" ]] && full_jsonl="$ablation_root/full/$(basename "$src")"; dest=$full_jsonl ;;
    bare) [[ -z "$bare_jsonl" ]] && bare_jsonl="$ablation_root/bare/$(basename "$src")"; dest=$bare_jsonl ;;
  esac
  jq -c --arg run "$run_id" --argjson pass "$pass" \
    '. + {ablate_run: $run, ablate_pass: $pass}' "$src" >> "$dest"
  rm -rf "$sink"
}

k=1
while (( k <= passes )); do
  lane full full "$k" ""
  lane bare bare "$k" "-tools $BARE_TOOLS"
  k=$(( k + 1 ))
done

table_file="$ablation_root/$(basename "$full_jsonl" .jsonl)-$run_id.md"

# runner_forwards RUNNER_FILE — true when the runner (or an
# eval/tools/*.sh it names) references SEEK_EVAL_EXTRA_ARGS, i.e. the
# bare lane's -tools actually reaches its seek invocations.
runner_forwards() {
  grep -q 'SEEK_EVAL_EXTRA_ARGS' "$1" && return 0
  local t
  for t in $(grep -o 'tools/[A-Za-z0-9_.-]*\.sh' "$1" | sort -u); do
    [[ -f "$eval_root/$t" ]] && grep -q 'SEEK_EVAL_EXTRA_ARGS' "$eval_root/$t" && return 0
  done
  return 1
}

# Lane-invariant runner cases (see header) as a JSON array for the jq
# join (filtering to the cases that actually ran happens there).
runner_json=$(
  for d in "$cases_dir"/*/; do
    [[ -f "$d/runner.sh" ]] || continue
    runner_forwards "$d/runner.sh" && continue
    c=${d%/}
    printf '%s\n' "${c##*/}"
  done | jq -R . | jq -s -c .
)

version_full=$("$binary" -version 2>/dev/null || echo "unknown")
if [[ -n "$ablate_lane" ]]; then
  cases_label="lane $ablate_lane"
else
  cases_label=${case_filter:-all}
fi

# ---- comparison table (jq does the join; bash only frames it) -------
# F = full lane, B = bare lane; cells are "F/B" pairs, "-" = no row in
# that lane. Numeric cells are the MEDIAN over this run's passes; the
# pass cell is "pass"/"FAIL" per lane at one pass, and passing-row
# counts "F/B of N" above that.
# NB the -n: without it jq runs the filter once per stdin line — zero
# lines on stdin means the filter never runs, output is empty, and the
# exit code still says 0.
table=$(jq -n -r --slurpfile fullf "$full_jsonl" --slurpfile baref "$bare_jsonl" \
  --arg run "$run_id" --argjson passes "$passes" --argjson runners "$runner_json" '
  # deepseek-v4.1-flash card — see header comment on absolute-$ caveat.
  0.30 as $miss | 0.006 as $hit | 1.20 as $out |

  def mine: map(select(.ablate_run == $run and (.pass | type) == "boolean"));
  def idx: group_by(.case) | map({key: .[0].case, value: .}) | from_entries;
  ($fullf | mine | idx) as $F |
  ($baref | mine | idx) as $B |
  ([ ($F|keys[]) ] + [ ($B|keys[]) ] | unique) as $cases |

  def median: sort | length as $n |
    if $n == 0 then null
    elif $n % 2 == 1 then .[($n - 1) / 2]
    else (.[$n / 2 - 1] + .[$n / 2]) / 2 end;
  def cost: (((.prompt_tokens // 0) - (.cache_hit_tokens // 0)) * $miss
             + (.cache_hit_tokens // 0) * $hit
             + (.completion_tokens // 0) * $out) / 1000000;
  def anomalous: (.cache_hit_tokens // 0) > (.prompt_tokens // 0);
  def med($rows; f): if $rows == null then null else ($rows | map(f) | median) end;
  def num($v): if $v == null then "-"
    elif ($v | floor) == $v then ($v | tostring)
    else (($v * 10 | round) / 10 | tostring) end;
  def fmt4($v): if $v == null then "-"
    else (($v * 10000 | round) / 10000 | tostring) end;
  def pct($a; $b): if $b > 0 then "\((($a / $b) * 100 | round))%" else "-" end;
  def pct1($a; $b): if $b > 0 then "\((($a / $b) * 1000 | round) / 10)%" else "-" end;
  def pm($rows): if $rows == null then "-"
    elif $rows[0].pass then "pass" else "FAIL" end;
  def npass($rows): if $rows == null then "-" else ([$rows[] | select(.pass)] | length | tostring) end;
  # one pass: the historical "pass/FAIL" pair; N passes: passing-row
  # counts "F/B of N" (N = the larger lane row count for the case)
  def passcell($f; $b):
    ([($f // []), ($b // [])] | map(length) | max) as $n |
    if $n <= 1 then "\(pm($f))/\(pm($b))"
    else "\(npass($f))/\(npass($b)) of \($n)" end;

  # why a case is NOT in TOTAL ("" = it is)
  def why($c):
    if ($runners | index($c)) != null then "no: runner (lane-invariant)"
    elif $F[$c] == null or $B[$c] == null then "no: missing lane"
    elif ([($F[$c] + $B[$c])[] | select(anomalous)] | length) > 0 then "no: hit>prompt"
    else "" end;

  [ $cases[] | select(why(.) == "") ] as $cmp |
  def lanesum($L; f): [ $cmp[] | med($L[.]; f) ] | add // 0;
  ([ $cmp[] | $F[.][] | select(.pass) ] | length) as $passF |
  ([ $cmp[] | $B[.][] | select(.pass) ] | length) as $passB |
  lanesum($F; .metrics.turns // 0) as $turnsF |
  lanesum($B; .metrics.turns // 0) as $turnsB |
  lanesum($F; .metrics.total_tool_calls // 0) as $toolsF |
  lanesum($B; .metrics.total_tool_calls // 0) as $toolsB |
  lanesum($F; .prompt_tokens // 0) as $prF |
  lanesum($B; .prompt_tokens // 0) as $prB |
  lanesum($F; .completion_tokens // 0) as $coF |
  lanesum($B; .completion_tokens // 0) as $coB |
  lanesum($F; cost) as $cF |
  lanesum($B; cost) as $cB |
  ([ $cmp[] | $F[.][] ] ) as $allF |
  ([ $cmp[] | $B[.][] ] ) as $allB |

  # per-pass lane cost over the comparable set (a pass missing a case
  # just sums fewer rows — the case list above already names gaps)
  def passcost($L; $p): [ $cmp[] | $L[.][] | select(.ablate_pass == $p) | cost ] | add // 0;
  [ range(1; $passes + 1) as $p
    | { p: $p, f: passcost($F; $p), b: passcost($B; $p) }
    | select(.f > 0) | . + { r: (.b / .f) } ] as $per |
  ($per | map(.r)) as $ratios |

  def namelist($why): [ $cases[] | select(why(.) == $why) ] | if length == 0 then "none" else join(", ") end;

  "| case | pass F/B | turns F/B | tool_calls F/B | prompt tok F/B | completion tok F/B | cost USD F/B | in TOTAL |",
  "|---|---|---|---|---|---|---|---|",
  ( $cases[] as $c |
    ($F[$c]) as $f | ($B[$c]) as $b |
    "| \($c) | \(passcell($f; $b)) | \(num(med($f; .metrics.turns // 0)))/\(num(med($b; .metrics.turns // 0))) | \(num(med($f; .metrics.total_tool_calls // 0)))/\(num(med($b; .metrics.total_tool_calls // 0))) | \(num(med($f; .prompt_tokens // 0)))/\(num(med($b; .prompt_tokens // 0))) | \(num(med($f; .completion_tokens // 0)))/\(num(med($b; .completion_tokens // 0))) | \(fmt4(med($f; cost)))/\(fmt4(med($b; cost))) | \(why($c) | if . == "" then "yes" else . end) |"
  ),
  "| TOTAL | \($passF)/\($passB) | \(num($turnsF))/\(num($turnsB)) | \(num($toolsF))/\(num($toolsB)) | \(num($prF))/\(num($prB)) | \(num($coF))/\(num($coB)) | \(fmt4($cF))/\(fmt4($cB)) | \($cmp | length) cases |",
  "",
  "- passes: \($passes) per lane, interleaved; numeric cells and TOTAL are sums of per-case MEDIANS; the TOTAL pass cell counts passing rows (\($cmp | length) cases x \($passes) passes)",
  "- full lane: \($cmp | length) comparable cases · \($passF) passing rows · \(num($turnsF)) turns · \(num($prF)) prompt tok · $\(($cF * 100 | round) / 100)",
  "- bare lane: \($cmp | length) comparable cases · \($passB) passing rows · \(num($turnsB)) turns · \(num($prB)) prompt tok · $\(($cB * 100 | round) / 100)",
  "- bare/full cost ratio (median-based): \(pct($cB; $cF)) · pass delta (bare - full, rows): \($passB - $passF)",
  "- per-pass bare/full cost ratio: \(if ($per | length) == 0 then "-" else ($per | map("p\(.p) \(pct(.b; .f))") | join(" · ")) end)\(if ($ratios | length) > 1 then " (range \(pct($ratios | min; 1)) to \(pct($ratios | max; 1)))" else "" end)",
  "- cache hit rate (all comparable rows): full \(pct1([$allF[] | .cache_hit_tokens // 0] | add // 0; [$allF[] | .prompt_tokens // 0] | add // 0)) · bare \(pct1([$allB[] | .cache_hit_tokens // 0] | add // 0; [$allB[] | .prompt_tokens // 0] | add // 0))",
  "- excluded from TOTAL — runner (lane-invariant): \(namelist("no: runner (lane-invariant)")) · hit>prompt: \(namelist("no: hit>prompt")) · missing lane: \(namelist("no: missing lane"))"
')
if [[ -z "$table" ]]; then
  # The silent-empty trap this guards: a jq invocation that never runs
  # (see the -n note above) or dies on malformed rows would otherwise
  # ship a header-only "table" with exit 0.
  echo "ablate: comparison table generation failed (jq produced no output)" >&2
  exit 2
fi

{
  echo "# Ablation: bare-core (-tools $BARE_TOOLS) vs full"
  echo
  echo "- binary: \`$binary\` ($version_full)"
  echo "- ran: $(date -u +%Y-%m-%dT%H:%M:%SZ) · run: $run_id · passes: $passes · cases: $cases_label"
  echo "- full rows: \`$full_jsonl\` (ablate_run=$run_id)"
  echo "- bare rows: \`$bare_jsonl\` (ablate_run=$run_id)"
  echo "- provider lane: ${SEEK_EVAL_PROVIDER:-opencode (run.sh default)}"
  echo "- cost card: deepseek-v4.1-flash (rows carry no model id; on"
  echo "  other lanes read the F/B ratio, not the absolute \$)"
  echo
  echo "$table"
} | tee "$table_file"

echo
echo "ablate: table saved to $table_file"
exit 0
