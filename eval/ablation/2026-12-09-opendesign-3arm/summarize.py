"""Join full/bare/slim ablation rows into a per-case median table + dataset JSONL.
usage: python3 -I summarize.py <repo_root> <full_run_id> <slim_run_id> <out_dir>"""
import json, sys, glob, statistics, os
wt, frun, srun, out = sys.argv[1:5]
P_IN, P_HIT, P_OUT = 0.30, 0.006, 1.20   # deepseek-v4.1-flash card, same as ablate.sh (ratio-only on other lanes)
def load(arm, run):
    rows = []
    for f in glob.glob(f"{wt}/eval/ablation/{arm}/*.jsonl"):
        for line in open(f):
            r = json.loads(line)
            if r.get("ablate_run") == run: r["arm"] = arm; rows.append(r)
    return rows
rows = load("full", frun) + load("bare", frun) + load("slim", srun)
def cost(r):
    p, h, c = r["prompt_tokens"], r["cache_hit_tokens"], r["completion_tokens"]
    return ((p - h) * P_IN + h * P_HIT + c * P_OUT) / 1e6
by = {}
for r in rows:
    r["norun"] = r["metrics"].get("agent_ends", 0) == 0 and r["prompt_tokens"] == 0
    by.setdefault((r["case"], r["arm"]), []).append(r)
cases = sorted({c for c, _ in by})
arms = ["full", "slim", "bare"]
os.makedirs(out, exist_ok=True)
with open(f"{out}/dataset.jsonl", "w") as fo:
    for r in rows:
        fo.write(json.dumps({"case": r["case"], "arm": r["arm"], "pass_no": r.get("ablate_pass"),
            "pass": r["pass"], "norun": r["norun"], "prompt": r["prompt_tokens"], "hit": r["cache_hit_tokens"],
            "completion": r["completion_tokens"], "cost_usd": round(cost(r), 6), "turns": r["metrics"].get("turns"),
            "tool_calls": r["metrics"].get("total_tool_calls"), "elapsed_s": r.get("elapsed_s"),
            "failures": r.get("failures", []), "metrics": r["metrics"]}, ensure_ascii=False) + "\n")
lines = ["| case | " + " | ".join(f"{a} pass" for a in arms) + " | " + " | ".join(f"{a} $med" for a in arms) + " | slim/full | bare/full |",
         "|---" * (2 * len(arms) + 3) + "|"]
tot = {a: 0.0 for a in arms}; tp = {a: [0, 0] for a in arms}; norun = []
for c in cases:
    med = {}; ps = {}
    for a in arms:
        rs = [r for r in by.get((c, a), []) if not r["norun"]]
        norun += [f"{c}/{a}" for r in by.get((c, a), []) if r["norun"]]
        med[a] = statistics.median([cost(r) for r in rs]) if rs else None
        ps[a] = f"{sum(r['pass'] for r in rs)}/{len(rs)}"
        tp[a][0] += sum(r["pass"] for r in rs); tp[a][1] += len(rs)
    ok = all(med[a] is not None for a in arms)
    if ok:
        for a in arms: tot[a] += med[a]
    f = med["full"]
    rat = lambda a: f"{med[a]/f:.0%}" if ok and f else "—"
    lines.append(f"| {c} | " + " | ".join(ps[a] for a in arms) + " | " +
                 " | ".join(f"{med[a]:.4f}" if med[a] is not None else "—" for a in arms) + f" | {rat('slim')} | {rat('bare')} |")
lines.append(f"| TOTAL | " + " | ".join(f"{tp[a][0]}/{tp[a][1]}" for a in arms) + " | " +
             " | ".join(f"{tot[a]:.4f}" for a in arms) + f" | {tot['slim']/tot['full']:.0%} | {tot['bare']/tot['full']:.0%} |")
lines.append(""); lines.append(f"no-run rows excluded (agent_ends=0, prompt=0): {norun or 'none'}")
open(f"{out}/table.md", "w").write("\n".join(lines) + "\n")
print("\n".join(lines))
