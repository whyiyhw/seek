#!/usr/bin/env python3
"""compare.py — before vs after arm for card c_agq2v4.

usage: python3 -I compare.py <repo_root>

Both arms come from eval/ablation/2026-12-10-c_agq2v4/{before,after}/,
written by run-arm.sh (single-pass invocations, interleaved p1 before /
p1 after / p2 before / ..., so provider drift hits both sides equally).
Same provider lane (opendesign, deepseek-v4.1-flash), same case set
(eval/lane-ablation.txt, 20 cases), same 3 passes, same FULL registry —
the only variable is this card's lane-gated mount set (headless lanes drop
ask_user + propose and the instructions that named them).

Acceptance ③ reads this table: passing rows must not drop, and
plan-explore-layout must not regress.

Cost card: deepseek-v4.1-flash (P_IN 0.30 / P_HIT 0.006 / P_OUT 1.20 per
1M tok) — identical to the sibling compare.py files. On a non-deepseek
lane read the RATIO, not the absolute $.
"""
import glob
import json
import statistics
import sys

P_IN, P_HIT, P_OUT = 0.30, 0.006, 1.20

wt = sys.argv[1]


def load(arm):
    rows = []
    pattern = f"{wt}/eval/ablation/2026-12-10-c_agq2v4/{arm}/*.jsonl"
    for f in glob.glob(pattern):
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
    for case, rs in by.items():
        out[case] = {
            "n": len(rs),
            "pass": sum(1 for r in rs if r["pass"]),
            "cost": statistics.median([cost(r) for r in rs]),
            "prompt": statistics.median([r["prompt_tokens"] for r in rs]),
            "hit": statistics.median([r["cache_hit_tokens"] for r in rs]),
            "fails": [(r.get("ablate_pass"), r.get("failures"))
                      for r in rs if not r["pass"]],
            "judges": [(r.get("ablate_pass"), r.get("judge_verdict", ""))
                       for r in rs if r.get("judge_verdict")],
        }
    return out


before = agg(load("before"))
after = agg(load("after"))
cases = sorted(set(before) | set(after))

tb = sum(before[c]["pass"] for c in cases if c in before)
ta = sum(after[c]["pass"] for c in cases if c in after)
cb = sum(before[c]["cost"] for c in cases if c in before)
ca = sum(after[c]["cost"] for c in cases if c in after)

print("| case | before pass | after pass | before $med | after $med | after/before |")
print("|---|---|---|---|---|---|")
for c in cases:
    b = before.get(c, {"pass": 0, "cost": 0, "n": 0})
    a = after.get(c, {"pass": 0, "cost": 0, "n": 0})
    ratio = f"{a['cost'] / b['cost'] * 100:.0f}%" if b["cost"] else "-"
    print(f"| {c} | {b['pass']}/{b['n']} | {a['pass']}/{a['n']} "
          f"| {b['cost']:.4f} | {a['cost']:.4f} | {ratio} |")
print(f"| **TOTAL (sum of per-case medians)** | **{tb}** | **{ta}** "
      f"| **{cb:.4f}** | **{ca:.4f}** "
      f"| **{ca / cb * 100:.1f}%** |")

print()
print("Failing rows, side by side:")
print()
print("| case | before failures | after failures |")
print("|---|---|---|")
for c in cases:
    b = before.get(c)
    a = after.get(c)
    if (b and b["fails"]) or (a and a["fails"]):
        bf = "; ".join(f"p{p}: {x}" for p, xs in (b["fails"] if b else []) for x in xs) or "—"
        af = "; ".join(f"p{p}: {x}" for p, xs in (a["fails"] if a else []) for x in xs) or "—"
        print(f"| {c} | {bf} | {af} |")

print()
print("Judged rows (verdict per pass):")
print()
print("| case | before | after |")
print("|---|---|---|")
for c in cases:
    b = before.get(c)
    a = after.get(c)
    if (b and b["judges"]) or (a and a["judges"]):
        bj = ", ".join(str(p) + ":" + str(v) for p, v in (b["judges"] if b else [])) or "—"
        aj = ", ".join(str(p) + ":" + str(v) for p, v in (a["judges"] if a else [])) or "—"
        print(f"| {c} | {bj} | {aj} |")
