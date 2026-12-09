#!/usr/bin/env python3
"""compare.py — before vs after arm for card c_pqagvp.

usage: python3 -I compare.py <repo_root> > compare.md

Both arms come from eval/ablation/2026-12-09-c_pqagvp/{before,after}/,
written by run-arm.sh: same provider lane (opendesign), same
eval/lane-ablation.txt case set, same 3 passes, `-memory rw` in both.
The only variable is the c_pqagvp description/schema slimming.

Cost card: deepseek-v4.1-flash (P_IN 0.30 / P_HIT 0.006 / P_OUT 1.20 per
1M tok) — identical to eval/ablation/2026-12-09-c_fwukll/compare.py. On
a non-deepseek lane read the RATIO, not the absolute $.
"""
import glob
import json
import statistics
import sys

P_IN, P_HIT, P_OUT = 0.30, 0.006, 1.20

wt = sys.argv[1]


def load(arm):
    rows = []
    for f in glob.glob(f"{wt}/eval/ablation/2026-12-09-c_pqagvp/{arm}/*.jsonl"):
        for line in open(f):
            r = json.loads(line)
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
            "hit": statistics.median([r["cache_hit_tokens"] for r in rs]),
            "fails": [(r["ablate_pass"], r["failures"]) for r in rs if not r["pass"]],
            "judges": [(r["ablate_pass"], r.get("judge_verdict", ""))
                       for r in rs if r.get("judge_verdict")],
        }
    return out


before = agg(load("before"))
after = agg(load("after"))

common = sorted(set(before) & set(after))
print("| case | before pass | after pass | before $med | after $med | after/before |")
print("|---|---|---|---|---|---|")
tot_b = tot_a = 0.0
pb = pa = 0
for c in common:
    b, a = before[c], after[c]
    ratio = (a["cost"] / b["cost"] * 100) if b["cost"] else float("nan")
    pb += b["pass"]
    pa += a["pass"]
    tot_b += b["cost"]
    tot_a += a["cost"]
    print(f"| {c} | {b['pass']}/{b['n']} | {a['pass']}/{a['n']} | "
          f"{b['cost']:.4f} | {a['cost']:.4f} | {ratio:.0f}% |")
nb = sum(before[c]["n"] for c in common)
na = sum(after[c]["n"] for c in common)
print(f"| **TOTAL (sum of per-case medians)** | **{pb}/{nb}** | **{pa}/{na}** | "
      f"**{tot_b:.4f}** | **{tot_a:.4f}** | "
      f"**{(tot_a / tot_b * 100) if tot_b else float('nan'):.1f}%** |")
print()

print("Failing rows, side by side (pass index → metric assertion):\n")
print("| case | before failures | after failures |")
print("|---|---|---|")
bad = False
for c in common:
    bf, af = before[c]["fails"], after[c]["fails"]
    if not bf and not af:
        continue
    bad = True
    bs = " — ".join(f"p{p}: {'; '.join(fs)}" for p, fs in bf) or "—"
    as_ = " — ".join(f"p{p}: {'; '.join(fs)}" for p, fs in af) or "—"
    print(f"| {c} | {bs} | {as_} |")
if not bad:
    print("| — | none | none |")
print()

print("Judged rows (verdict per pass):\n")
print("| case | before | after |")
print("|---|---|---|")
for c in common:
    bj, aj = before[c]["judges"], after[c]["judges"]
    if not bj and not aj:
        continue
    bs = ", ".join(f"p{p}:{v}" for p, v in bj) or "—"
    as_ = ", ".join(f"p{p}:{v}" for p, v in aj) or "—"
    print(f"| {c} | {bs} | {as_} |")
print()

for arm, d in (("before", before), ("after", after)):
    rows = load(arm)
    hit = sum(r["cache_hit_tokens"] for r in rows)
    pr = sum(r["prompt_tokens"] for r in rows)
    print(f"- {arm}: rows {len(rows)}, cache hit "
          f"{(hit / pr * 100) if pr else 0:.1f}%")
