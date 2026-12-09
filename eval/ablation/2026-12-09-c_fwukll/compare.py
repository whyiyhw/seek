#!/usr/bin/env python3
"""after(c_fwukll) vs the 1/3 baseline (full lane) — per-case pass + cost.

usage: python3 -I compare.py <repo_root> > compare.md

The 1/3 baseline is the `full` arm of c_bf4q4x's fixed ablation measurement
(`eval/ablate.sh`, run 20261209T155119Z-1396, binary 5c5eb5b) — same
provider lane (opendesign), same lane-ablation case set, same 3 passes.
The after arm is `eval/.../run-after.sh` (run tagged *-after), i.e. the
default registry of the binary with `references` + `schedule_wakeup` deleted.

Cost card: deepseek-v4.1-flash (P_IN 0.30 / P_HIT 0.006 / P_OUT 1.20 per
1M tok) — identical to summarize.py; on a non-deepseek lane read the
RATIO, not the absolute $. Rows carry no model id.
"""
import glob
import json
import statistics
import sys

P_IN, P_HIT, P_OUT = 0.30, 0.006, 1.20
FULL_RUN = "20261209T155119Z-1396"

wt = sys.argv[1]


def load(arm, run=None):
    rows = []
    for f in glob.glob(f"{wt}/eval/ablation/{arm}/*.jsonl"):
        for line in open(f):
            r = json.loads(line)
            if run is None or r.get("ablate_run") == run:
                r["arm"] = arm
                rows.append(r)
    return rows


def cost(r):
    p, h, c = r["prompt_tokens"], r["cache_hit_tokens"], r["completion_tokens"]
    return ((p - h) * P_IN + h * P_HIT + c * P_OUT) / 1e6


def agg(rows):
    by = {}
    for r in rows:
        by.setdefault(r["case"], []).append(r)
    out = {}
    for c, rs in by.items():
        out[c] = {
            "n": len(rs),
            "pass": sum(1 for r in rs if r["pass"]),
            "cost": statistics.median([cost(r) for r in rs]),
            "prompt": statistics.median([r["prompt_tokens"] for r in rs]),
            "completion": statistics.median([r["completion_tokens"] for r in rs]),
            "fails": [(r["ablate_pass"], r["failures"]) for r in rs if not r["pass"]],
        }
    return out


full = agg(load("full", FULL_RUN))
after = agg(load("after-c_fwukll"))
cases = sorted(after)

print("| case | 1/3 pass | after pass | 1/3 $med | after $med | after/1/3 |")
print("|---|---|---|---|---|---|")
tot_f = tot_a = 0.0
pass_f = pass_a = n_f = n_a = 0
for c in cases:
    a, f = after[c], full[c]
    tot_f += f["cost"]
    tot_a += a["cost"]
    pass_f += f["pass"]
    pass_a += a["pass"]
    n_f += f["n"]
    n_a += a["n"]
    print(
        f"| {c} | {f['pass']}/{f['n']} | {a['pass']}/{a['n']} "
        f"| {f['cost']:.4f} | {a['cost']:.4f} | {a['cost'] / f['cost'] * 100:.0f}% |"
    )
print(
    f"| **TOTAL (sum of per-case medians)** | **{pass_f}/{n_f}** | **{pass_a}/{n_a}** "
    f"| **{tot_f:.4f}** | **{tot_a:.4f}** | **{tot_a / tot_f * 100:.1f}%** |"
)

print()
print("Failing rows, side by side (pass index → metric assertion):")
print()
print("| case | 1/3 baseline failures | after failures |")
print("|---|---|---|")
for c in cases:
    f, a = full[c], after[c]
    if not f["fails"] and not a["fails"]:
        continue
    fr = "; ".join(f"p{p}: {', '.join(msg)}" for p, msg in f["fails"]) or "—"
    ar = "; ".join(f"p{p}: {', '.join(msg)}" for p, msg in a["fails"]) or "—"
    print(f"| {c} | {fr} | {ar} |")

for name, rows in (("1/3 baseline (full, 5c5eb5b)", load("full", FULL_RUN)),
                   ("after (c_fwukll, e02fda2+deletions)", load("after-c_fwukll"))):
    p = sum(r["prompt_tokens"] for r in rows)
    h = sum(r["cache_hit_tokens"] for r in rows)
    print()
    print(f"- {name}: rows {len(rows)}, cache hit {100 * h / p:.1f}%")
